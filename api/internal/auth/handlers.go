package auth

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

func (s *Service) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/auth/session", s.session)
	mux.HandleFunc("GET "+loginPath, s.login)
	mux.HandleFunc("GET "+callbackPath, s.callback)
	mux.HandleFunc("POST /api/v1/auth/logout", s.logout)
	mux.HandleFunc("POST /api/v1/auth/role/recheck", s.recheck)
}

func headers(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
}

func redirectTo(w http.ResponseWriter, target string) {
	headers(w)
	w.Header().Set("Location", target)
	w.WriteHeader(http.StatusSeeOther)
}

func (s *Service) redirectAuthError(w http.ResponseWriter, code string) {
	redirectTo(w, s.pathPrefix+"/?auth="+code)
}

func writeResult(w http.ResponseWriter, status int, v any) {
	headers(w)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, status int, code string) {
	writeResult(w, status, map[string]string{"error": code})
}

func (s *Service) session(w http.ResponseWriter, r *http.Request) {
	user, err := s.Current(r)
	if err != nil {
		fail(w, 503, "session_unavailable")
		return
	}
	writeResult(w, 200, map[string]any{"loginAvailable": s.enabled, "user": user})
}

func (s *Service) login(w http.ResponseWriter, r *http.Request) {
	if !s.enabled {
		s.redirectAuthError(w, "unavailable")
		return
	}
	u, _ := url.Parse(s.origin)
	if !strings.EqualFold(r.Host, u.Host) {
		redirectTo(w, s.origin+s.pathPrefix+loginPath)
		return
	}
	state, browser := randomToken(), randomToken()
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	// Expired rows are unusable even before the next login removes them.
	_, err := s.db.Exec(ctx, `WITH states AS (DELETE FROM discord_login_states WHERE expires_at<=now()),
        sessions AS (DELETE FROM auth_sessions WHERE expires_at<=now())
        INSERT INTO discord_login_states(state_hash,browser_hash,expires_at) VALUES($1,$2,now()+interval '10 minutes')`,
		digest(state), digest(browser))
	if err != nil {
		s.redirectAuthError(w, "unavailable")
		return
	}
	http.SetCookie(w, s.cookie(stateCookie, browser, 600))
	params := url.Values{"client_id": {s.clientID}, "response_type": {"code"}, "redirect_uri": {s.redirect}, "scope": {"identify guilds.members.read"}, "state": {state}}
	redirectTo(w, s.authorizeURL+"?"+params.Encode())
}

func (s *Service) callback(w http.ResponseWriter, r *http.Request) {
	browser, state := cookieValue(r, stateCookie), r.URL.Query().Get("state")
	http.SetCookie(w, s.cookie(stateCookie, "", -1))
	if !s.enabled || browser == "" || len(state) != 43 {
		s.redirectAuthError(w, "invalid")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 18*time.Second)
	defer cancel()
	used, err := s.db.Exec(ctx, `DELETE FROM discord_login_states WHERE state_hash=$1 AND browser_hash=$2 AND expires_at>now()`, digest(state), digest(browser))
	if err != nil {
		s.redirectAuthError(w, "unavailable")
		return
	}
	if used.RowsAffected() != 1 {
		s.redirectAuthError(w, "invalid")
		return
	}
	if r.URL.Query().Get("error") == "access_denied" {
		s.redirectAuthError(w, "denied")
		return
	}
	code := r.URL.Query().Get("code")
	if code == "" || r.URL.Query().Get("error") != "" {
		s.redirectAuthError(w, "invalid")
		return
	}
	c, err := s.exchange(ctx, url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {s.redirect}})
	if err != nil {
		s.redirectAuthError(w, "unavailable")
		return
	}
	id, err := s.identify(ctx, c.Access)
	if err != nil {
		s.redirectAuthError(w, "unavailable")
		return
	}
	session, err := s.createSession(ctx, id, c, cookieValue(r, sessionCookie))
	if err != nil {
		s.redirectAuthError(w, "unavailable")
		return
	}
	http.SetCookie(w, s.cookie(sessionCookie, session, int(sessionTTL.Seconds())))
	redirectTo(w, s.pathPrefix+"/")
}

func (s *Service) createSession(ctx context.Context, id identity, c credentials, old string) (string, error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	// Serialize role checks across all of this player's browsers and sessions.
	_, err = tx.Exec(ctx, `INSERT INTO discord_accounts(discord_user_id,username) VALUES($1,$2)
        ON CONFLICT(discord_user_id) DO UPDATE SET username=EXCLUDED.username`, id.ID, id.Username)
	if err != nil {
		return "", err
	}
	status, roleErr := s.member(ctx, c.Access)
	if errors.Is(roleErr, errUnauthorized) {
		return "", roleErr
	}
	if err = s.saveRole(ctx, tx, id.ID, status); err != nil {
		return "", err
	}
	encrypted, err := s.seal(id.ID, c)
	if err != nil {
		return "", err
	}
	token := randomToken()
	if old != "" {
		if _, err = tx.Exec(ctx, `DELETE FROM auth_sessions WHERE session_hash=$1`, digest(old)); err != nil {
			return "", err
		}
	}
	_, err = tx.Exec(ctx, `INSERT INTO auth_sessions(session_hash,discord_user_id,credentials,expires_at)
        VALUES($1,$2,$3,now()+$4 * interval '1 second')`, digest(token), id.ID, encrypted, sessionTTL.Seconds())
	if err != nil {
		return "", err
	}
	return token, tx.Commit(ctx)
}

func (s *Service) saveRole(ctx context.Context, tx pgx.Tx, id, status string) error {
	_, err := tx.Exec(ctx, `UPDATE discord_accounts SET role_status=$2,role_checked_at=clock_timestamp(),
        role_guild_id=$3,role_id=$4 WHERE discord_user_id=$1`, id, status, s.guildID, s.roleID)
	return err
}

func (s *Service) logout(w http.ResponseWriter, r *http.Request) {
	if !s.SameOrigin(r) {
		fail(w, 403, "invalid_origin")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	token := cookieValue(r, sessionCookie)
	if token != "" {
		if _, err := s.db.Exec(ctx, `DELETE FROM auth_sessions WHERE session_hash=$1`, digest(token)); err != nil {
			fail(w, 503, "session_unavailable")
			return
		}
	}
	http.SetCookie(w, s.cookie(sessionCookie, "", -1))
	headers(w)
	w.WriteHeader(204)
}

var errCooldown = errors.New("role check on cooldown")

func (s *Service) recheck(w http.ResponseWriter, r *http.Request) {
	if !s.SameOrigin(r) {
		fail(w, 403, "invalid_origin")
		return
	}
	token := cookieValue(r, sessionCookie)
	if !s.enabled || token == "" {
		fail(w, 401, "login_required")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	wait, err := s.recheckSession(ctx, digest(token), false)
	switch {
	case errors.Is(err, errCooldown):
		w.Header().Set("Retry-After", strconv.Itoa(max(1, int(math.Ceil(wait.Seconds())))))
		fail(w, 429, "role_check_cooldown")
	case errors.Is(err, pgx.ErrNoRows), errors.Is(err, errUnauthorized):
		http.SetCookie(w, s.cookie(sessionCookie, "", -1))
		fail(w, 401, "login_required")
	case err != nil:
		fail(w, 503, "role_check_unavailable")
	default:
		s.session(w, r)
	}
}

func (s *Service) recheckSession(ctx context.Context, hash []byte, automatic bool) (time.Duration, error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	user, err := s.lookupUser(ctx, tx, hash, true)
	if err != nil {
		return 0, err
	}
	// A concurrent session may already have verified this account while the
	// transaction waited for its row lock, including recording an outage.
	if automatic && user.RoleStatus != "stale" {
		return 0, nil
	}
	if wait := time.Until(user.NextRoleCheckAt); !automatic && wait > 0 {
		return wait, errCooldown
	}
	var encrypted []byte
	err = tx.QueryRow(ctx, `SELECT credentials FROM auth_sessions WHERE session_hash=$1 AND expires_at>clock_timestamp() FOR UPDATE`, hash).Scan(&encrypted)
	if err != nil {
		return 0, err
	}
	// After taking both locks, finish any Discord token rotation even if the
	// browser disconnects. All provider calls and the commit remain bounded.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
	defer cancel()
	id := user.DiscordID
	c, openErr := s.open(id, encrypted)
	status, roleErr := "unavailable", errUnauthorized
	if openErr == nil {
		status, roleErr = s.checkWithRefresh(ctx, &c)
	}
	if err = s.saveRole(ctx, tx, id, status); err != nil {
		return 0, err
	}
	if errors.Is(roleErr, errUnauthorized) {
		_, err = tx.Exec(ctx, `DELETE FROM auth_sessions WHERE session_hash=$1`, hash)
	} else {
		encrypted, err = s.seal(id, c)
		if err == nil {
			_, err = tx.Exec(ctx, `UPDATE auth_sessions SET credentials=$2 WHERE session_hash=$1`, hash, encrypted)
		}
	}
	if err != nil {
		return 0, err
	}
	if err = tx.Commit(ctx); err != nil {
		return 0, err
	}
	return 0, roleErr
}
