package auth

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	callbackPath  = "/api/v1/auth/discord/callback"
	loginPath     = "/api/v1/auth/discord/login"
	sessionCookie = "peperate_session"
	stateCookie   = "peperate_login"
	sessionTTL    = 7 * 24 * time.Hour
	roleTTL       = 15 * time.Minute
	cooldown      = time.Minute
)

type Service struct {
	db                                     *pgxpool.Pool
	clientID, secret, guildID, roleID      string
	redirect, origin, authorizeURL, apiURL string
	pathPrefix                             string
	admins                                 map[string]bool
	http                                   *http.Client
	box                                    cipher.AEAD
	enabled, secure                        bool
}

func New(db *pgxpool.Pool) *Service {
	s := &Service{
		db: db, clientID: os.Getenv("DISCORD_CLIENT_ID"), secret: os.Getenv("DISCORD_CLIENT_SECRET"),
		guildID: os.Getenv("DISCORD_GUILD_ID"), roleID: os.Getenv("DISCORD_PLAYER_ROLE_ID"),
		redirect: os.Getenv("DISCORD_REDIRECT_URI"), admins: map[string]bool{},
		authorizeURL: "https://discord.com/oauth2/authorize", apiURL: "https://discord.com/api/v10",
		http: &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}
	for _, id := range strings.FieldsFunc(os.Getenv("DISCORD_ADMIN_USER_IDS"), func(r rune) bool { return r == ',' || r == ';' || unicode.IsSpace(r) }) {
		if snowflake(id) {
			s.admins[id] = true
		}
	}
	if s.redirect == "" {
		s.redirect = "http://localhost:8080" + callbackPath
	}
	u, err := url.Parse(s.redirect)
	if err != nil || u.Host == "" || u.User != nil || u.ForceQuery || u.RawQuery != "" || u.Fragment != "" {
		return s
	}
	prefix, ok := strings.CutSuffix(u.EscapedPath(), callbackPath)
	if !ok || (prefix != "" && (path.Clean(prefix) != prefix || strings.ContainsAny(prefix, "%;"))) {
		return s
	}
	s.secure = u.Scheme == "https"
	loopback := u.Hostname() == "localhost" || net.ParseIP(u.Hostname()).IsLoopback()
	if !s.secure && !(u.Scheme == "http" && loopback) {
		return s
	}
	s.origin = u.Scheme + "://" + u.Host
	s.pathPrefix = prefix
	if !snowflake(s.clientID) || !snowflake(s.guildID) || !snowflake(s.roleID) || s.secret == "" {
		return s
	}
	mac := hmac.New(sha256.New, []byte(s.secret))
	mac.Write([]byte("PepeRate OAuth credentials v1"))
	block, _ := aes.NewCipher(mac.Sum(nil))
	s.box, _ = cipher.NewGCMWithRandomNonce(block)
	s.enabled = true
	return s
}

func snowflake(id string) bool {
	n, err := strconv.ParseUint(id, 10, 64)
	return err == nil && n > 0 && strconv.FormatUint(n, 10) == id
}

func randomToken() string {
	var b [32]byte
	rand.Read(b[:])
	return base64.RawURLEncoding.EncodeToString(b[:])
}

func digest(value string) []byte {
	b := sha256.Sum256([]byte(value))
	return b[:]
}

func (s *Service) cookie(name, value string, seconds int) *http.Cookie {
	path := s.pathPrefix + "/"
	if name == stateCookie {
		path = s.pathPrefix + callbackPath
	}
	return &http.Cookie{Name: name, Value: value, Path: path, HttpOnly: true, Secure: s.secure, SameSite: http.SameSiteLaxMode, MaxAge: seconds}
}

func cookieValue(r *http.Request, name string) string {
	c, err := r.Cookie(name)
	if err != nil || len(c.Value) != 43 {
		return ""
	}
	return c.Value
}

func (s *Service) SameOrigin(r *http.Request) bool {
	return s.origin != "" && r.Header.Get("Origin") == s.origin
}

type User struct {
	DiscordID       string    `json:"discordId"`
	Username        string    `json:"username"`
	IsPlayer        bool      `json:"isPlayer"`
	IsAdmin         bool      `json:"isAdmin"`
	RoleStatus      string    `json:"roleStatus"`
	NextRoleCheckAt time.Time `json:"nextRoleCheckAt"`
}

// Current resolves the session and current account permissions for every protected operation.
// A missing or expired session resolves to a guest. Database errors must fail closed.
func (s *Service) Current(r *http.Request) (*User, error) {
	token := cookieValue(r, sessionCookie)
	if !s.enabled || token == "" {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	hash := digest(token)
	u, err := s.lookupUser(ctx, s.db, hash, false)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil || u.RoleStatus != "stale" {
		return u, err
	}
	_, err = s.recheckSession(ctx, hash, true)
	if errors.Is(err, pgx.ErrNoRows) || errors.Is(err, errUnauthorized) {
		return nil, nil
	}
	if err != nil && !errors.Is(err, errUnavailable) {
		return nil, err
	}
	// A temporary Discord failure is persisted as unavailable. Resolve this
	// particular session again after the check or a wait for another browser.
	u, err = s.lookupUser(ctx, s.db, hash, false)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return u, err
}

type rowQuerier interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func (s *Service) lookupUser(ctx context.Context, db rowQuerier, hash []byte, lockAccount bool) (*User, error) {
	var u User
	var checked time.Time
	var sameConfig, fresh bool
	query := `SELECT a.discord_user_id, a.username, a.role_status, a.role_checked_at,
        a.role_guild_id=$2 AND a.role_id=$3, a.role_checked_at > clock_timestamp() - $4 * interval '1 second'
        FROM auth_sessions s JOIN discord_accounts a USING(discord_user_id)
        WHERE s.session_hash=$1 AND s.expires_at>clock_timestamp()`
	if lockAccount {
		query += " FOR UPDATE OF a"
	}
	err := db.QueryRow(ctx, query, hash, s.guildID, s.roleID, roleTTL.Seconds()).Scan(&u.DiscordID, &u.Username, &u.RoleStatus, &checked, &sameConfig, &fresh)
	if err != nil {
		return nil, err
	}
	if u.RoleStatus == "confirmed" && (!sameConfig || !fresh) {
		u.RoleStatus = "stale"
	} else if !sameConfig {
		u.RoleStatus = "unavailable"
	}
	u.NextRoleCheckAt = checked.Add(cooldown)
	u.IsPlayer = u.RoleStatus == "confirmed"
	u.IsAdmin = s.admins[u.DiscordID]
	return &u, nil
}

func (s *Service) seal(id string, c credentials) ([]byte, error) {
	b, err := json.Marshal(c)
	if err != nil {
		return nil, err
	}
	return s.box.Seal(nil, nil, b, []byte(id)), nil
}

func (s *Service) open(id string, b []byte) (credentials, error) {
	var c credentials
	if len(b) < s.box.Overhead() {
		return c, errUnavailable
	}
	plain, err := s.box.Open(nil, nil, b, []byte(id))
	if err != nil {
		return c, err
	}
	err = json.Unmarshal(plain, &c)
	return c, err
}
