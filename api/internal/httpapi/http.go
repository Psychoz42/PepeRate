package httpapi

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type api struct {
	db *pgxpool.Pool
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

func New(db *pgxpool.Pool) http.Handler {
	api := api{db: db}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/health", api.health)
	mux.HandleFunc("GET /api/v1/worlds", api.worlds)
	return mux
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
