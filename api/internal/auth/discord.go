package auth

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

var (
	errUnavailable  = errors.New("discord unavailable")
	errUnauthorized = errors.New("authorization expired")
)

type credentials struct {
	Access  string
	Refresh string
	Expires time.Time
}

func (s *Service) exchange(ctx context.Context, form url.Values) (credentials, error) {
	var c credentials
	req, err := http.NewRequestWithContext(ctx, "POST", s.apiURL+"/oauth2/token", strings.NewReader(form.Encode()))
	if err != nil {
		return c, errUnavailable
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetBasicAuth(s.clientID, s.secret)
	res, err := s.http.Do(req)
	if err != nil {
		return c, errUnavailable
	}
	defer res.Body.Close()
	var t struct {
		Access  string `json:"access_token"`
		Refresh string `json:"refresh_token"`
		Expires int64  `json:"expires_in"`
		Type    string `json:"token_type"`
		Scope   string `json:"scope"`
		Error   string `json:"error"`
	}
	if json.NewDecoder(io.LimitReader(res.Body, 65536)).Decode(&t) != nil {
		return c, errUnavailable
	}
	if t.Error == "invalid_grant" {
		return c, errUnauthorized
	}
	if res.StatusCode != 200 || !strings.EqualFold(t.Type, "Bearer") || t.Access == "" || t.Expires <= 0 || t.Expires > 31536000 {
		return c, errUnavailable
	}
	if t.Scope != "" {
		scopes := strings.Fields(t.Scope)
		if !slices.Contains(scopes, "identify") || !slices.Contains(scopes, "guilds.members.read") {
			return c, errUnauthorized
		}
	}
	if t.Refresh == "" {
		t.Refresh = form.Get("refresh_token")
	}
	return credentials{Access: t.Access, Refresh: t.Refresh, Expires: time.Now().Add(time.Duration(t.Expires) * time.Second)}, nil
}

type identity struct {
	ID       string
	Username string
}

func (s *Service) get(ctx context.Context, path, access string, out any) (int, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", s.apiURL+path, nil)
	if err != nil {
		return 0, errUnavailable
	}
	req.Header.Set("Authorization", "Bearer "+access)
	res, err := s.http.Do(req)
	if err != nil {
		return 0, errUnavailable
	}
	defer res.Body.Close()
	if res.StatusCode == 401 {
		return 401, errUnauthorized
	}
	if res.StatusCode != 200 {
		return res.StatusCode, errUnavailable
	}
	if json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(out) != nil {
		return 200, errUnavailable
	}
	return 200, nil
}

func (s *Service) identify(ctx context.Context, access string) (identity, error) {
	var user identity
	_, err := s.get(ctx, "/users/@me", access, &user)
	if err != nil || !snowflake(user.ID) || strings.TrimSpace(user.Username) == "" {
		return identity{}, errUnavailable
	}
	return user, nil
}

func (s *Service) member(ctx context.Context, access string) (string, error) {
	var m struct {
		Roles   []string
		Pending bool
	}
	status, err := s.get(ctx, "/users/@me/guilds/"+s.guildID+"/member", access, &m)
	if status == 404 {
		return "absent", nil
	}
	if err != nil {
		return "unavailable", err
	}
	if m.Roles == nil {
		return "unavailable", errUnavailable
	}
	if !m.Pending && slices.Contains(m.Roles, s.roleID) {
		return "confirmed", nil
	}
	return "absent", nil
}

func (s *Service) checkWithRefresh(ctx context.Context, c *credentials) (string, error) {
	if time.Until(c.Expires) > 30*time.Second {
		status, err := s.member(ctx, c.Access)
		if !errors.Is(err, errUnauthorized) {
			return status, err
		}
	}
	if c.Refresh == "" {
		return "unavailable", errUnauthorized
	}
	fresh, err := s.exchange(ctx, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {c.Refresh}})
	if err != nil {
		return "unavailable", err
	}
	*c = fresh
	return s.member(ctx, c.Access)
}
