package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"peperate/internal/auth"
	"peperate/internal/maps"
	"peperate/internal/skins"
)

type api struct {
	db             *pgxpool.Pool
	auth           *auth.Service
	photoDirectory string
	mapImports     *maps.Imports
}

type world struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type worldList struct {
	Worlds []world `json:"worlds"`
}

type healthStatus struct {
	Status string `json:"status"`
}

type errorResponse struct {
	Error string `json:"error"`
}

func New(db *pgxpool.Pool, mapImports *maps.Imports) http.Handler {
	return newHandler(db, "/var/lib/peperate/private/point-photos", mapImports)
}

func newHandler(db *pgxpool.Pool, photoDirectory string, mapImports *maps.Imports) http.Handler {
	api := api{db: db, auth: auth.New(db), photoDirectory: photoDirectory, mapImports: mapImports}
	mux := http.NewServeMux()
	api.auth.Register(mux)
	api.registerProfiles(mux, skins.NewService())
	api.registerSubmissions(mux)
	api.registerReviews(mux)
	api.registerMapImports(mux)
	mux.HandleFunc("GET /api/v1/health", api.health)
	mux.HandleFunc("GET /api/v1/worlds", api.worlds)
	mux.HandleFunc("GET /api/v1/worlds/{id}/map", api.worldMap)
	mux.HandleFunc("GET /api/v1/worlds/{id}/points", api.worldPoints)
	mux.HandleFunc("GET /api/v1/worlds/{id}/points/{pointId}", api.pointDetails)
	return mux
}

func (api api) worldMap(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	world := r.PathValue("id")
	var version *string
	var size, originX, originZ int
	err := api.db.QueryRow(ctx, `SELECT w.active_map_version, COALESCE(v.size,0),
		COALESCE(v.origin_x,0), COALESCE(v.origin_z,0)
		FROM worlds w LEFT JOIN map_versions v ON (v.world_id,v.version)=(w.id,w.active_map_version)
		WHERE w.id=$1`, world).Scan(&version, &size, &originX, &originZ)
	if errors.Is(err, pgx.ErrNoRows) {
		writeJSON(w, http.StatusNotFound, errorResponse{Error: "world_not_found"})
		return
	}
	if err != nil {
		slog.Error("Read world map", "error", err)
		writeJSON(w, http.StatusServiceUnavailable, errorResponse{Error: "map_unavailable"})
		return
	}
	var response struct {
		Map *maps.Metadata `json:"map"`
	}
	if version != nil {
		meta := maps.NewMetadata(world, *version, size, originX, originZ)
		response.Map = &meta
	}
	writeJSON(w, http.StatusOK, response)
}

func (api api) health(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := api.db.Ping(ctx); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, healthStatus{Status: "unavailable"})
		return
	}
	writeJSON(w, http.StatusOK, healthStatus{Status: "ok"})
}

func (api api) worlds(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	rows, err := api.db.Query(ctx, "SELECT id, name FROM worlds ORDER BY sort_order")
	if err != nil {
		slog.Error("Query worlds", "error", err)
		writeJSON(w, http.StatusServiceUnavailable, errorResponse{Error: "worlds_unavailable"})
		return
	}
	worlds, err := pgx.AppendRows([]world{}, rows, pgx.RowToStructByName[world])
	if err != nil {
		slog.Error("Read worlds", "error", err)
		writeJSON(w, http.StatusServiceUnavailable, errorResponse{Error: "worlds_unavailable"})
		return
	}
	writeJSON(w, http.StatusOK, worldList{Worlds: worlds})
}

func writeJSON(w http.ResponseWriter, status int, response any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(response); err != nil {
		slog.Debug("Write JSON response", "error", err)
	}
}
