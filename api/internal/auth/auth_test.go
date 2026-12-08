package auth

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"peperate/internal/database"
)

type fakeDiscord struct {
	id, username, redirect                               string
	roleResponse                                         int
	roles                                                []string
	pending, rejectAccess, rejectRefresh, rejectIdentity bool
	refreshes, checks                                    atomic.Int32
}

func (d *fakeDiscord) serve(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/oauth2/token":
		user, pass, ok := r.BasicAuth()
		if !ok || user != "100" || pass != "local-test-client-secret" || r.Method != "POST" {
			w.WriteHeader(403)
			return
		}
		token, refresh := "fake-access-original", "fake-refresh-original"
		switch r.PostFormValue("grant_type") {
		case "authorization_code":
			if r.PostFormValue("code") != "fixture-code" || r.PostFormValue("redirect_uri") != d.redirect {
				w.WriteHeader(400)
				return
			}
		case "refresh_token":
			d.refreshes.Add(1)
			if d.rejectRefresh || r.PostFormValue("refresh_token") != "fake-refresh-original" {
				w.WriteHeader(400)
				w.Write([]byte(`{"error":"invalid_grant"}`))
				return
			}
			token = "fake-access-refreshed"
			refresh = "fake-refresh-rotated"
		default:
			w.WriteHeader(400)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"access_token": token, "refresh_token": refresh, "expires_in": 3600, "scope": "identify guilds.members.read", "token_type": "Bearer"})
	case "/users/@me":
		if r.Header.Get("Authorization") != "Bearer fake-access-original" || d.rejectIdentity {
			w.WriteHeader(503)
			return
		}
		json.NewEncoder(w).Encode(map[string]string{"id": d.id, "username": d.username})
	case "/users/@me/guilds/110/member":
		d.checks.Add(1)
		token := r.Header.Get("Authorization")
		if token != "Bearer fake-access-refreshed" && (d.rejectAccess || token != "Bearer fake-access-original") {
			w.WriteHeader(401)
			return
		}
		if d.roleResponse != 200 {
			w.WriteHeader(d.roleResponse)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"roles": d.roles, "pending": d.pending})
	default:
		http.NotFound(w, r)
	}
}

func testDB(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("PEPERATE_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set PEPERATE_TEST_DATABASE_URL for PostgreSQL integration tests")
	}
	ctx := context.Background()
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal("invalid test database connection configuration")
	}
	admin, err := pgxpool.NewWithConfig(ctx, cfg.Copy())
	if err != nil {
		t.Fatal("test database unavailable")
	}
	t.Cleanup(admin.Close)
	prefix := digest(randomToken())
	schema := "peperate_auth_test_" + hex.EncodeToString(prefix[:8])
	name := pgx.Identifier{schema}.Sanitize()
	if _, err = admin.Exec(ctx, "CREATE SCHEMA "+name); err != nil {
		t.Fatal("cannot create test schema")
	}
	t.Cleanup(func() {
		if _, err := admin.Exec(ctx, "DROP SCHEMA "+name+" CASCADE"); err != nil {
			t.Error("could not clean up test schema")
		}
	})
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	db, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal("cannot use test schema")
	}
	t.Cleanup(db.Close)
	if err = database.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	return db
}

type fixture struct {
	t   *testing.T
	s   *Service
	d   *fakeDiscord
	mux *http.ServeMux
}

func newFixture(t *testing.T) fixture {
	return newFixtureAt(t, "http://localhost:8080", "")
}

func newFixtureAt(t *testing.T, origin, prefix string) fixture {
	t.Helper()
	db := testDB(t)
	redirect := origin + prefix + callbackPath
	for k, v := range map[string]string{"CLIENT_ID": "100", "CLIENT_SECRET": "local-test-client-secret", "GUILD_ID": "110", "PLAYER_ROLE_ID": "120", "ADMIN_USER_IDS": "130, 131", "REDIRECT_URI": redirect} {
		t.Setenv("DISCORD_"+k, v)
	}
	d := &fakeDiscord{id: "130", username: "same.name", redirect: redirect, roleResponse: 200, roles: []string{"120"}}
	provider := httptest.NewServer(http.HandlerFunc(d.serve))
	t.Cleanup(provider.Close)
	s := New(db)
	s.apiURL = provider.URL
	mux := http.NewServeMux()
	s.Register(mux)
	return fixture{t, s, d, mux}
}

func (f fixture) request(method, path, origin string, cookies ...*http.Cookie) *http.Response {
	f.t.Helper()
	r := httptest.NewRequest(method, f.s.origin+path, nil)
	if origin != "" {
		r.Header.Set("Origin", origin)
	}
	for _, c := range cookies {
		if c != nil {
			r.AddCookie(c)
		}
	}
	w := httptest.NewRecorder()
	f.mux.ServeHTTP(w, r)
	return w.Result()
}

func cookieByName(res *http.Response, name string) *http.Cookie {
	for _, c := range res.Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

func (f fixture) start() (*http.Cookie, string) {
	f.t.Helper()
	res := f.request("GET", "/api/v1/auth/discord/login", "")
	u, err := res.Location()
	if err != nil || u.Host != "discord.com" || u.Query().Get("scope") != "identify guilds.members.read" || u.Query().Get("response_type") != "code" || u.Query().Get("redirect_uri") != f.s.redirect {
		f.t.Fatal("incorrect Discord authorization redirect")
	}
	c := cookieByName(res, stateCookie)
	if res.StatusCode != 303 || c == nil || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Path != f.s.pathPrefix+callbackPath {
		f.t.Fatal("missing browser-bound login state")
	}
	return c, u.Query().Get("state")
}

func (f fixture) login() *http.Cookie {
	f.t.Helper()
	browser, state := f.start()
	res := f.request("GET", callbackPath+"?code=fixture-code&state="+state, "", browser)
	c := cookieByName(res, sessionCookie)
	if c == nil || c.MaxAge <= 0 || !c.HttpOnly || c.Path != f.s.pathPrefix+"/" || res.Header.Get("Location") != f.s.pathPrefix+"/" {
		f.t.Fatal("login did not establish a session")
	}
	return c
}

func (f fixture) user(c *http.Cookie) *User {
	f.t.Helper()
	res := f.request("GET", "/api/v1/auth/session", "", c)
	var body struct {
		User           *User
		LoginAvailable bool
	}
	if res.StatusCode != 200 || json.NewDecoder(res.Body).Decode(&body) != nil || !body.LoginAvailable {
		f.t.Fatal("session lookup failed")
	}
	return body.User
}

func (f fixture) advance(age string) {
	f.t.Helper()
	_, err := f.s.db.Exec(context.Background(), `UPDATE discord_accounts SET role_checked_at=now()-$1::interval`, age)
	if err != nil {
		f.t.Fatal(err)
	}
}

func TestLoginStateAndAvailability(t *testing.T) {
	f := newFixture(t)
	if f.user(nil) != nil {
		t.Fatal("guest unexpectedly authenticated")
	}
	c, state := f.start()
	path := callbackPath + "?state=" + state + "&code=fixture-code"
	for _, bad := range []*http.Cookie{nil, {Name: stateCookie, Value: randomToken()}} {
		res := f.request("GET", path, "", bad)
		if res.Header.Get("Location") != "/?auth=invalid" || cookieByName(res, sessionCookie) != nil {
			t.Fatal("callback accepted missing/mismatched browser binding")
		}
	}
	res := f.request("GET", callbackPath+"?state="+state+"&error=access_denied", "", c)
	if res.Header.Get("Location") != "/?auth=denied" {
		t.Fatal("cancellation not handled")
	}
	if f.request("GET", path, "", c).Header.Get("Location") != "/?auth=invalid" {
		t.Fatal("state was reusable")
	}
	f.d.rejectIdentity = true
	c, state = f.start()
	res = f.request("GET", callbackPath+"?state="+state+"&code=fixture-code", "", c)
	if res.Header.Get("Location") != "/?auth=unavailable" || cookieByName(res, sessionCookie) != nil {
		t.Fatal("session without confirmed identity")
	}
	f.s.enabled = false
	res = f.request("GET", "/api/v1/auth/session", "")
	var body struct {
		LoginAvailable bool
		User           *User
	}
	if res.StatusCode != 200 || json.NewDecoder(res.Body).Decode(&body) != nil || body.LoginAvailable || body.User != nil {
		t.Fatal("disabled OAuth guest session")
	}
}

func TestRoleAndSessionLifecycle(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	c := f.login()
	u := f.user(c)
	if u == nil || !u.IsPlayer || !u.IsAdmin || u.DiscordID != "130" {
		t.Fatal("verified permissions missing")
	}
	var stored, key []byte
	if err := f.s.db.QueryRow(ctx, `SELECT credentials, session_hash FROM auth_sessions`).Scan(&stored, &key); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(stored, []byte("fake-")) || bytes.Contains(key, []byte(c.Value)) {
		t.Fatal("plaintext persisted")
	}
	// Same display name, different identity and no role.
	f.d.id = "140"
	f.d.roles = []string{"130"}
	other := f.login()
	if u := f.user(other); u == nil || u.IsPlayer || u.IsAdmin || u.RoleStatus != "absent" {
		t.Fatal("permissions granted by name or wrong role")
	}
	f.d.id = "130"
	f.d.roles = []string{"120"}
	f.d.username = "renamed"
	c2 := f.login()
	if u := f.user(c); u.Username != "renamed" || !u.IsAdmin {
		t.Fatal("account identity did not survive rename")
	}
	post := func(path string, c *http.Cookie) *http.Response {
		return f.request("POST", "/api/v1/auth/"+path, f.s.origin, c)
	}
	for _, path := range []string{"logout", "role/recheck"} {
		for _, origin := range []string{"", "https://elsewhere.example"} {
			if f.request("POST", "/api/v1/auth/"+path, origin, c).StatusCode != 403 {
				t.Fatal("accepted cross-site write")
			}
		}
	}
	if post("role/recheck", nil).StatusCode != 401 {
		t.Fatal("guest authorized")
	}
	res := post("role/recheck", c)
	if res.StatusCode != 429 || res.Header.Get("Retry-After") == "" {
		t.Fatal("missing cooldown")
	}
	f.advance("2 minutes")
	f.d.roles = []string{}
	before := f.d.checks.Load()
	results := make(chan int, 2)
	for _, cookie := range []*http.Cookie{c, c2} {
		go func() { results <- post("role/recheck", cookie).StatusCode }()
	}
	a, b := <-results, <-results
	if !((a == 200 && b == 429) || (a == 429 && b == 200)) || f.d.checks.Load() != before+1 {
		t.Fatal("concurrent cooldown not enforced")
	}
	if f.user(c).IsPlayer || f.user(c2).IsPlayer {
		t.Fatal("role removal did not affect both sessions")
	}
	f.advance("2 minutes")
	f.d.roles = []string{"120"}
	if post("role/recheck", c).StatusCode != 200 || !f.user(c2).IsPlayer {
		t.Fatal("role not restored")
	}
	f.advance("2 minutes")
	f.d.roleResponse = 503
	if post("role/recheck", c).StatusCode != 503 || f.user(c2).IsPlayer || f.user(c).RoleStatus != "unavailable" {
		t.Fatal("Discord outage retained role")
	}
	if post("role/recheck", c2).StatusCode != 429 {
		t.Fatal("Discord outage bypassed cooldown")
	}
	f.advance("2 minutes")
	f.d.roleResponse = 404
	if post("role/recheck", c).StatusCode != 200 || f.user(c).RoleStatus != "absent" {
		t.Fatal("nonmember outcome")
	}
	f.advance("2 minutes")
	f.d.roleResponse = 200
	f.d.rejectAccess = true
	if post("role/recheck", c).StatusCode != 200 || f.d.refreshes.Load() != 1 || !f.user(c).IsPlayer {
		t.Fatal("token refresh failed")
	}
	f.advance("2 minutes")
	if post("role/recheck", c).StatusCode != 200 || f.d.refreshes.Load() != 1 {
		t.Fatal("rotated credentials not saved")
	}
	f.advance("2 minutes")
	f.d.rejectRefresh = true
	if post("role/recheck", c2).StatusCode != 401 || f.user(c2) != nil {
		t.Fatal("revoked authorization retained session")
	}
	if post("logout", c).StatusCode != 204 || f.user(c) != nil || f.user(other) == nil {
		t.Fatal("logout did not invalidate just the current session")
	}
	if _, err := f.s.db.Exec(ctx, "UPDATE auth_sessions SET expires_at=now()-interval '1 second'"); err != nil {
		t.Fatal(err)
	}
	if f.user(other) != nil {
		t.Fatal("expired session accepted")
	}
}

func TestAutomaticRoleCheck(t *testing.T) {
	f := newFixture(t)
	first, second := f.login(), f.login()
	before := f.d.checks.Load()
	if u := f.user(first); !u.IsPlayer || f.d.checks.Load() != before {
		t.Fatal("fresh confirmation triggered a Discord check")
	}

	f.advance("16 minutes")
	// Hold the account row to make both sessions encounter the stale result
	// before either of their renewal transactions can check the role.
	ctx := context.Background()
	tx, err := f.s.db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, "SELECT 1 FROM discord_accounts FOR UPDATE"); err != nil {
		t.Fatal(err)
	}
	results := make(chan *http.Response, 2)
	for _, cookie := range []*http.Cookie{first, second} {
		go func() { results <- f.request("GET", "/api/v1/auth/session", "", cookie) }()
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		var waiting int
		err = tx.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity WHERE
			wait_event_type='Lock' AND query LIKE '%FOR UPDATE OF a'`).Scan(&waiting)
		if err != nil || time.Now().After(deadline) {
			t.Fatalf("concurrent role checks did not acquire the expected locks: %d, %v", waiting, err)
		}
		if waiting >= 2 {
			break
		}
		// PostgreSQL retains the activity snapshot until the transaction ends.
		if _, err = tx.Exec(ctx, "SELECT pg_stat_clear_snapshot()"); err != nil {
			t.Fatal(err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err = tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		res := <-results
		var body struct{ User *User }
		if res.StatusCode != 200 || json.NewDecoder(res.Body).Decode(&body) != nil || body.User == nil || !body.User.IsPlayer {
			t.Fatal("concurrent renewal did not return the verified player")
		}
	}
	if f.d.checks.Load() != before+1 {
		t.Fatal("concurrent sessions repeated the membership check")
	}

	f.advance("16 minutes")
	f.d.rejectAccess = true
	f.d.roleResponse = 503
	if u := f.user(first); u == nil || u.IsPlayer || u.RoleStatus != "unavailable" {
		t.Fatal("provider outage during automatic refresh retained permissions")
	}
	var encrypted []byte
	err = f.s.db.QueryRow(ctx, "SELECT credentials FROM auth_sessions WHERE session_hash=$1", digest(first.Value)).Scan(&encrypted)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := f.s.open("130", encrypted)
	if err != nil || saved.Refresh != "fake-refresh-rotated" || f.d.refreshes.Load() != 1 {
		t.Fatal("rotated token was not retained after the membership check failed")
	}
	before = f.d.checks.Load()
	if u := f.user(second); u.IsPlayer || u.RoleStatus != "unavailable" || f.d.checks.Load() != before {
		t.Fatal("another session retained permissions or retried the outage")
	}
	if res := f.request("POST", "/api/v1/auth/role/recheck", f.s.origin, second); res.StatusCode != 429 {
		t.Fatal("automatic checks did not share the manual cooldown")
	}
	f.d.roleResponse = 200
	f.advance("2 minutes")
	if res := f.request("POST", "/api/v1/auth/role/recheck", f.s.origin, first); res.StatusCode != 200 || !f.user(first).IsPlayer {
		t.Fatal("manual recovery failed")
	}
	f.d.roles = []string{}
	f.advance("16 minutes")
	if u := f.user(first); u.IsPlayer || u.RoleStatus != "absent" || f.user(second).IsPlayer {
		t.Fatal("automatic check missed role removal")
	}
	before = f.d.checks.Load()
	f.advance("16 minutes")
	if u := f.user(first); u.RoleStatus != "absent" || f.d.checks.Load() != before {
		t.Fatal("an absent role triggered an automatic check")
	}
	f.d.roles = []string{"120"}
	if res := f.request("POST", "/api/v1/auth/role/recheck", f.s.origin, first); res.StatusCode != 200 {
		t.Fatal("could not restore role")
	}
	f.d.rejectRefresh = true
	f.advance("16 minutes")
	if u := f.user(second); u != nil || f.user(first).IsPlayer {
		t.Fatal("automatic check accepted revoked credentials")
	}
}

func TestRoleFailureAtLogin(t *testing.T) {
	f := newFixture(t)
	f.d.id = "150"
	f.d.roleResponse = 503
	u := f.user(f.login())
	if u == nil || u.IsPlayer || u.IsAdmin || u.RoleStatus != "unavailable" {
		t.Fatal("incorrect identity or role on membership outage")
	}
	f.d.roleResponse = 200
	f.d.pending = true
	if u := f.user(f.login()); u.IsPlayer {
		t.Fatal("unconfirmed membership granted role")
	}
}

func TestHTTPSCookieAndOrigin(t *testing.T) {
	t.Setenv("DISCORD_REDIRECT_URI", "https://peperate.example"+callbackPath)
	s := New(nil)
	c := s.cookie(sessionCookie, strings.Repeat("x", 43), int(time.Hour.Seconds()))
	if !c.Secure || !c.HttpOnly || s.origin != "https://peperate.example" {
		t.Fatal("unsafe production cookie")
	}
}

func TestPrefixedOAuthRoutes(t *testing.T) {
	const origin = "https://peperate.example"
	const prefix = "/pilot-a123"
	f := newFixtureAt(t, origin, prefix)
	if f.s.pathPrefix != prefix {
		t.Fatalf("got prefix %q, want %q", f.s.pathPrefix, prefix)
	}
	c := f.login()
	if !c.Secure || !f.user(c).IsPlayer {
		t.Fatal("prefixed login failed to establish a secure player session")
	}
	if r := f.request("POST", "/api/v1/auth/logout", origin+prefix, c); r.StatusCode != 403 {
		t.Fatalf("logout origin check accepted path, got %d", r.StatusCode)
	}
	r := f.request("POST", "/api/v1/auth/logout", origin, c)
	cleared := cookieByName(r, sessionCookie)
	if r.StatusCode != 204 || cleared == nil || cleared.Path != prefix+"/" || cleared.MaxAge != -1 {
		t.Fatal("logout failed to clear the prefixed session")
	}
}

func TestPrefixedAuthErrorRedirects(t *testing.T) {
	const prefix = "/pilot-a123"
	t.Setenv("DISCORD_REDIRECT_URI", "https://peperate.example"+prefix+callbackPath)
	t.Setenv("DISCORD_CLIENT_ID", "")
	s := New(nil)
	mux := http.NewServeMux()
	s.Register(mux)
	for route, want := range map[string]string{loginPath: "unavailable", callbackPath: "invalid"} {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", route, nil))
		if got := w.Header().Get("Location"); w.Code != 303 || got != prefix+"/?auth="+want {
			t.Errorf("%s returned %d and Location %q", route, w.Code, got)
		}
	}
	for key, value := range map[string]string{"CLIENT_ID": "100", "CLIENT_SECRET": "test-secret", "GUILD_ID": "110", "PLAYER_ROLE_ID": "120"} {
		t.Setenv("DISCORD_"+key, value)
	}
	w := httptest.NewRecorder()
	New(nil).login(w, httptest.NewRequest("GET", "http://localhost:8080"+loginPath, nil))
	if got := w.Header().Get("Location"); w.Code != 303 || got != "https://peperate.example"+prefix+loginPath {
		t.Errorf("wrong host login returned %d and Location %q", w.Code, got)
	}
}
