package httpapi

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"peperate/internal/database"
	"peperate/internal/maps"
	"peperate/internal/profiles"
)

const (
	profileTestOrigin = "http://localhost:8080"
	profileTestPath   = "/api/v1/profiles"
)

func TestProfileAccessAndSearch(t *testing.T) {
	test := newProfileTest(t)
	test.account("301", "first.player", "confirmed")
	test.account("302", "second.player", "absent")
	test.account("303", "third.player", "unavailable")
	first := test.session("301")
	second := test.session("302")
	third := test.session("303")

	for _, path := range []string{"/me", "?q=a", "/301", "/avatar?username=abc"} {
		response := test.request(http.MethodGet, profileTestPath+path, "", "", nil)
		assertStatus(t, response, http.StatusUnauthorized)
	}

	save := func(cookie *http.Cookie, origin, body string) *httptest.ResponseRecorder {
		return test.request(http.MethodPut, profileTestPath+"/me", origin, body, cookie)
	}
	assertStatus(t, save(nil, profileTestOrigin, `{"minecraftUsername":"Builder_9"}`), http.StatusUnauthorized)
	assertStatus(t, save(first, "https://example.test", `{"minecraftUsername":"Builder_9"}`), http.StatusForbidden)
	assertStatus(t, save(second, profileTestOrigin, `{"minecraftUsername":"Builder_9","discordId":"301"}`), http.StatusBadRequest)
	assertStatus(t, save(first, profileTestOrigin, `{"minecraftUsername":"a/b"}`), http.StatusBadRequest)
	assertStatus(t, save(first, profileTestOrigin, `{"minecraftUsername":"Builder_9"}{}`), http.StatusBadRequest)

	get := func(cookie *http.Cookie, path string) *httptest.ResponseRecorder {
		return test.request(http.MethodGet, profileTestPath+path, "", "", cookie)
	}
	if result := readTestJSON[profileResponse](t, get(second, "/me")); result.Profile != nil {
		t.Fatal("account without profile received a configured profile")
	}
	for _, fixture := range []struct {
		cookie *http.Cookie
		body   string
		want   profiles.Profile
	}{
		{first, `{"minecraftUsername":" Builder_9 "}`, profiles.Profile{DiscordID: "301", DiscordUsername: "first.player", MinecraftUsername: "Builder_9"}},
		{second, `{"minecraftUsername":"builder_9"}`, profiles.Profile{DiscordID: "302", DiscordUsername: "second.player", MinecraftUsername: "builder_9"}},
		{third, `{"minecraftUsername":"BuilderX9"}`, profiles.Profile{DiscordID: "303", DiscordUsername: "third.player", MinecraftUsername: "BuilderX9"}},
	} {
		result := readTestJSON[profileResponse](t, save(fixture.cookie, profileTestOrigin, fixture.body))
		if result.Profile == nil || *result.Profile != fixture.want {
			t.Fatal("save did not use the authenticated Discord account or preserve the submitted nickname")
		}
	}

	type searchResponse struct {
		Profiles []profiles.Profile `json:"profiles"`
	}
	matches := readTestJSON[searchResponse](t, get(first, "?q=BuIlDeR_")).Profiles
	if len(matches) != 2 || matches[0].DiscordID != "301" || matches[1].DiscordID != "302" {
		t.Fatal("Minecraft search did not return both matching accounts or treated underscore as a wildcard")
	}
	byDiscord := readTestJSON[searchResponse](t, get(first, "?q=%40SeCoNd.")).Profiles
	if len(byDiscord) != 1 || byDiscord[0] != matches[1] {
		t.Fatal("search by Discord username did not identify the intended profile")
	}
	noMatches := readTestJSON[searchResponse](t, get(first, "?q=%40builder_")).Profiles
	if noMatches == nil || len(noMatches) > 0 {
		t.Fatal("Discord-only search matched a Minecraft nickname or returned a null list")
	}
	byID := readTestJSON[profileResponse](t, get(first, "/302")).Profile
	if byID == nil || *byID != matches[1] {
		t.Fatal("read by Discord ID did not return the selected account")
	}
	assertStatus(t, get(first, "/999"), http.StatusNotFound)
	assertStatus(t, get(first, "?q=%25"), http.StatusBadRequest)
	assertStatus(t, get(first, "/avatar?username=bad%2Fname"), http.StatusBadRequest)
}

func TestProfileConcurrentSetupAndNewSession(t *testing.T) {
	test := newProfileTest(t)
	test.account("401", "original.name", "unavailable")
	first := test.session("401")
	second := test.session("401")
	responses := make(chan *httptest.ResponseRecorder, 2)
	var start = make(chan struct{})
	for _, fixture := range []struct {
		cookie *http.Cookie
		nick   string
	}{{first, "First_Nick"}, {second, "Second_Nick"}} {
		go func() {
			<-start
			responses <- test.request(http.MethodPut, profileTestPath+"/me", profileTestOrigin,
				`{"minecraftUsername":"`+fixture.nick+`"}`, fixture.cookie)
		}()
	}
	close(start)

	winner := readTestJSON[profileResponse](t, <-responses).Profile
	other := readTestJSON[profileResponse](t, <-responses).Profile
	if winner == nil || other == nil || *winner != *other || winner.DiscordID != "401" ||
		(winner.MinecraftUsername != "First_Nick" && winner.MinecraftUsername != "Second_Nick") {
		t.Fatal("concurrent saves did not return the same profile")
	}

	logout := test.request(http.MethodPost, "/api/v1/auth/logout", profileTestOrigin, "", first)
	assertStatus(t, logout, http.StatusNoContent)
	assertStatus(t, test.request(http.MethodGet, profileTestPath+"/me", "", "", first), http.StatusUnauthorized)

	// A later sign-in may supply a changed Discord username for the same ID.
	test.account("401", "renamed.account", "confirmed")
	newSession := test.session("401")
	profile := readTestJSON[profileResponse](t, test.request(http.MethodGet, profileTestPath+"/me", "", "", newSession)).Profile
	if profile == nil || profile.DiscordID != winner.DiscordID ||
		profile.MinecraftUsername != winner.MinecraftUsername || profile.DiscordUsername != "renamed.account" {
		t.Fatal("new session did not retain the profile under the same Discord ID")
	}
}

type profileTest struct {
	t       *testing.T
	db      *pgxpool.Pool
	handler http.Handler
}

func newProfileTest(t *testing.T) profileTest {
	t.Helper()
	return newProfileTestWithSetup(t, nil)
}

func newProfileTestWithSetup(t *testing.T, beforeMigrations func(*pgxpool.Pool)) profileTest {
	t.Helper()
	dsn := os.Getenv("PEPERATE_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set PEPERATE_TEST_DATABASE_URL for PostgreSQL integration tests")
	}
	ctx := t.Context()
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal("invalid test database connection configuration")
	}
	admin, err := pgxpool.NewWithConfig(ctx, cfg.Copy())
	if err != nil {
		t.Fatal("test database unavailable")
	}
	t.Cleanup(admin.Close)
	schema := "peperate_profile_test_" + strings.ToLower(rand.Text())
	schemaSQL := pgx.Identifier{schema}.Sanitize()
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schemaSQL); err != nil {
		t.Fatal("cannot create test schema")
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := admin.Exec(ctx, "DROP SCHEMA "+schemaSQL+" CASCADE"); err != nil {
			t.Error("could not clean up test schema")
		}
	})
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	db, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal("cannot use test schema")
	}
	t.Cleanup(db.Close)
	if beforeMigrations != nil {
		beforeMigrations(db)
	}
	if err := database.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DISCORD_CLIENT_ID", "100")
	t.Setenv("DISCORD_CLIENT_SECRET", "test-profile-fixture")
	t.Setenv("DISCORD_GUILD_ID", "110")
	t.Setenv("DISCORD_PLAYER_ROLE_ID", "120")
	t.Setenv("DISCORD_ADMIN_USER_IDS", "")
	t.Setenv("DISCORD_REDIRECT_URI", profileTestOrigin+"/api/v1/auth/discord/callback")
	return profileTest{t: t, db: db, handler: New(db, maps.NewImports(db))}
}

func (test profileTest) account(id, username, role string) {
	test.t.Helper()
	_, err := test.db.Exec(test.t.Context(), `INSERT INTO discord_accounts
		(discord_user_id, username, role_status, role_guild_id, role_id) VALUES ($1, $2, $3, '110', '120')
		ON CONFLICT (discord_user_id) DO UPDATE SET username=EXCLUDED.username, role_status=EXCLUDED.role_status`,
		id, username, role)
	if err != nil {
		test.t.Fatal("cannot create test Discord account")
	}
}

func (test profileTest) session(id string) *http.Cookie {
	test.t.Helper()
	var rawToken [32]byte
	rand.Read(rawToken[:])
	token := base64.RawURLEncoding.EncodeToString(rawToken[:])
	digest := sha256.Sum256([]byte(token))
	_, err := test.db.Exec(test.t.Context(), `INSERT INTO auth_sessions (session_hash, discord_user_id, credentials, expires_at)
		VALUES ($1, $2, ''::bytea, now() + interval '1 minute')`, digest[:], id)
	if err != nil {
		test.t.Fatal("cannot create test session")
	}
	return &http.Cookie{Name: "peperate_session", Value: token}
}

func (test profileTest) request(method, path, origin, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, profileTestOrigin+path, strings.NewReader(body))
	if origin != "" {
		request.Header.Set("Origin", origin)
	}
	if cookie != nil {
		request.AddCookie(cookie)
	}
	response := httptest.NewRecorder()
	test.handler.ServeHTTP(response, request)
	return response
}

func assertStatus(t *testing.T, response *httptest.ResponseRecorder, want int) {
	t.Helper()
	if response.Code != want {
		t.Fatalf("HTTP status = %d, want %d", response.Code, want)
	}
}

func readTestJSON[T any](t *testing.T, response *httptest.ResponseRecorder) T {
	t.Helper()
	assertStatus(t, response, http.StatusOK)
	var decoded T
	if err := json.NewDecoder(response.Body).Decode(&decoded); err != nil {
		t.Fatal("invalid profile JSON response")
	}
	return decoded
}
