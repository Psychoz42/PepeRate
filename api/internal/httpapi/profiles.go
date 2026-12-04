package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"peperate/internal/auth"
	"peperate/internal/profiles"
	"peperate/internal/skins"
)

type profileResponse struct {
	Profile *profiles.Profile `json:"profile"`
}

func (api api) registerProfiles(mux *http.ServeMux, skinService *skins.Service) {
	mux.HandleFunc("GET /api/v1/profiles/me", api.withProfileSession(api.myProfile))
	mux.HandleFunc("PUT /api/v1/profiles/me", api.withProfileSession(api.saveProfile))
	mux.HandleFunc("GET /api/v1/profiles", api.withProfileSession(api.searchProfiles))
	mux.HandleFunc("GET /api/v1/profiles/{discordId}", api.withProfileSession(api.readProfile))
	mux.HandleFunc("GET /api/v1/profiles/avatar", api.withProfileSession(func(w http.ResponseWriter, r *http.Request, _ *auth.User) {
		profileAvatar(w, r, skinService)
	}))
}

func (api api) withProfileSession(handler func(http.ResponseWriter, *http.Request, *auth.User)) http.HandlerFunc {
	return api.withSession(5*time.Second, handler)
}

func (api api) withSession(timeout time.Duration, handler func(http.ResponseWriter, *http.Request, *auth.User)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead && !api.auth.SameOrigin(r) {
			writeJSON(w, http.StatusForbidden, errorResponse{Error: "invalid_origin"})
			return
		}
		user, err := api.auth.Current(r)
		if err != nil {
			writeJSON(w, http.StatusServiceUnavailable, errorResponse{Error: "session_unavailable"})
			return
		}
		if user == nil {
			writeJSON(w, http.StatusUnauthorized, errorResponse{Error: "login_required"})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), timeout)
		defer cancel()
		handler(w, r.WithContext(ctx), user)
	}
}

func (api api) myProfile(w http.ResponseWriter, r *http.Request, user *auth.User) {
	profile, err := profiles.Read(r.Context(), api.db, user.DiscordID)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		writeJSON(w, http.StatusOK, profileResponse{})
	case err != nil:
		profileUnavailable(w, "Read own profile", err)
	default:
		writeJSON(w, http.StatusOK, profileResponse{Profile: &profile})
	}
}

func (api api) saveProfile(w http.ResponseWriter, r *http.Request, user *auth.User) {
	var body struct {
		MinecraftUsername string `json:"minecraftUsername"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&body); err != nil || decoder.Decode(new(any)) != io.EOF {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid_profile"})
		return
	}
	profile, err := profiles.Create(r.Context(), api.db, user.DiscordID, body.MinecraftUsername)
	switch {
	case errors.Is(err, skins.ErrInvalidUsername):
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid_minecraft_username"})
	case err != nil:
		profileUnavailable(w, "Save player profile", err)
	default:
		writeJSON(w, http.StatusOK, profileResponse{Profile: &profile})
	}
}

func (api api) readProfile(w http.ResponseWriter, r *http.Request, _ *auth.User) {
	profile, err := profiles.Read(r.Context(), api.db, r.PathValue("discordId"))
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		writeJSON(w, http.StatusNotFound, errorResponse{Error: "profile_not_found"})
	case err != nil:
		profileUnavailable(w, "Read player profile", err)
	default:
		writeJSON(w, http.StatusOK, profileResponse{Profile: &profile})
	}
}

func (api api) searchProfiles(w http.ResponseWriter, r *http.Request, _ *auth.User) {
	found, err := profiles.Search(r.Context(), api.db, r.URL.Query().Get("q"))
	switch {
	case errors.Is(err, profiles.ErrInvalidSearch):
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid_search"})
	case err != nil:
		profileUnavailable(w, "Search player profiles", err)
	default:
		writeJSON(w, http.StatusOK, struct {
			Profiles []profiles.Profile `json:"profiles"`
		}{Profiles: found})
	}
}

func profileAvatar(w http.ResponseWriter, r *http.Request, service *skins.Service) {
	avatar, err := service.Avatar(r.Context(), r.URL.Query().Get("username"))
	switch {
	case errors.Is(err, skins.ErrInvalidUsername):
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid_minecraft_username"})
	case err != nil:
		writeJSON(w, http.StatusServiceUnavailable, errorResponse{Error: "avatar_unavailable"})
	default:
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Avatar-Fallback", strconv.FormatBool(avatar.Fallback))
		if r.Method != http.MethodHead {
			_, _ = w.Write(avatar.PNG)
		}
	}
}

func profileUnavailable(w http.ResponseWriter, operation string, err error) {
	// Postgres error detail can contain account identifiers.
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		slog.Error(operation, "sql_state", pgErr.Code)
	} else {
		slog.Error(operation, "error", err)
	}
	writeJSON(w, http.StatusServiceUnavailable, errorResponse{Error: "profiles_unavailable"})
}
