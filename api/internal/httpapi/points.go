package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"

	"peperate/internal/points"
)

func (api api) worldPoints(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	list, err := points.List(ctx, api.db, r.PathValue("id"))
	if errors.Is(err, pgx.ErrNoRows) {
		writeJSON(w, http.StatusNotFound, errorResponse{Error: "world_not_found"})
		return
	}
	if err != nil {
		slog.Error("Read world points", "error", err)
		writeJSON(w, http.StatusServiceUnavailable, errorResponse{Error: "points_unavailable"})
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Points []points.Summary `json:"points"`
	}{Points: list})
}

func (api api) pointDetails(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	point, err := points.Read(ctx, api.db, r.PathValue("id"), r.PathValue("pointId"))
	if errors.Is(err, pgx.ErrNoRows) {
		writeJSON(w, http.StatusNotFound, errorResponse{Error: "point_not_found"})
		return
	}
	if err != nil {
		slog.Error("Read point details", "error", err)
		writeJSON(w, http.StatusServiceUnavailable, errorResponse{Error: "point_unavailable"})
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Point points.Detail `json:"point"`
	}{Point: point})
}
