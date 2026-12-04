package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"peperate/internal/auth"
	"peperate/internal/points"
)

const (
	adminReviewPath = "/api/v1/admin/reviews"
	reviewTimeout   = 8 * time.Second
)

type reviewResponse struct {
	Review *points.ManagedReview `json:"review"`
}

type reviewQueueResponse struct {
	Reviews   []points.ManagedReview `json:"reviews"`
	NextAfter *int64                 `json:"nextAfter"`
}

func (api api) registerReviews(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/points/{pointId}/my-review", api.withSession(reviewTimeout, api.myReview))
	mux.HandleFunc("POST /api/v1/points/{pointId}/reviews", api.saveReview)
	mux.HandleFunc("GET "+adminReviewPath, api.withSession(reviewTimeout, api.reviewQueue))
	mux.HandleFunc("POST "+adminReviewPath+"/{reviewId}/approve", api.withSession(reviewTimeout, api.reviewDecision(true)))
	mux.HandleFunc("POST "+adminReviewPath+"/{reviewId}/reject", api.withSession(reviewTimeout, api.reviewDecision(false)))
}

func (api api) myReview(w http.ResponseWriter, r *http.Request, user *auth.User) {
	review, err := points.ReadOwnReview(r.Context(), api.db, r.PathValue("pointId"), user.DiscordID)
	if err != nil {
		reviewError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, reviewResponse{Review: review})
}

func (api api) saveReview(w http.ResponseWriter, r *http.Request) {
	if !api.auth.SameOrigin(r) {
		writeJSON(w, http.StatusForbidden, errorResponse{Error: "invalid_origin"})
		return
	}
	var input points.ReviewInput
	if err := readReviewJSON(w, r, &input); err != nil {
		reviewError(w, err)
		return
	}
	user, err := api.auth.Current(r)
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, errorResponse{Error: "session_unavailable"})
		return
	}
	if user == nil && r.Header.Get("X-PepeRate-Require-Session") == "true" {
		writeJSON(w, http.StatusUnauthorized, errorResponse{Error: "login_required"})
		return
	}
	var actor points.ReviewActor
	var source netip.Prefix
	if user != nil {
		actor = points.ReviewActor{DiscordID: user.DiscordID, IsPlayer: user.IsPlayer}
	} else {
		source = guestReviewSource(r)
	}
	ctx, cancel := context.WithTimeout(r.Context(), reviewTimeout)
	defer cancel()
	review, err := points.SaveReview(ctx, api.db, r.PathValue("pointId"), actor, source, input)
	if err != nil {
		reviewError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, reviewResponse{Review: &review})
}

func guestReviewSource(r *http.Request) netip.Prefix {
	// The API is private to Compose. Caddy overwrites this header on every proxied request.
	addr, err := netip.ParseAddr(r.Header.Get("X-PepeRate-Client-IP"))
	if err != nil {
		host, _, _ := net.SplitHostPort(r.RemoteAddr)
		addr, _ = netip.ParseAddr(host)
	}
	if !addr.IsValid() {
		addr = netip.IPv4Unspecified()
	}
	addr = addr.Unmap().WithZone("")
	if addr.Is6() {
		return netip.PrefixFrom(addr, 64).Masked()
	}
	return netip.PrefixFrom(addr, 32)
}

func (api api) reviewQueue(w http.ResponseWriter, r *http.Request, user *auth.User) {
	if !user.IsAdmin {
		writeJSON(w, http.StatusForbidden, errorResponse{Error: "admin_required"})
		return
	}
	var after int64
	if query := r.URL.Query(); query.Has("after") {
		var err error
		after, err = strconv.ParseInt(query.Get("after"), 10, 64)
		if err != nil || after <= 0 {
			reviewError(w, points.ErrInvalidReview)
			return
		}
	}
	reviews, nextAfter, err := points.ListReviewQueue(r.Context(), api.db, after)
	if err != nil {
		reviewError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, reviewQueueResponse{Reviews: reviews, NextAfter: nextAfter})
}

func (api api) reviewDecision(approve bool) func(http.ResponseWriter, *http.Request, *auth.User) {
	return func(w http.ResponseWriter, r *http.Request, user *auth.User) {
		if !user.IsAdmin {
			writeJSON(w, http.StatusForbidden, errorResponse{Error: "admin_required"})
			return
		}
		id, err := strconv.ParseInt(r.PathValue("reviewId"), 10, 64)
		if err != nil || id <= 0 {
			reviewError(w, pgx.ErrNoRows)
			return
		}
		var input struct {
			Revision int `json:"revision"`
		}
		if err := readReviewJSON(w, r, &input); err != nil {
			reviewError(w, err)
			return
		}
		if input.Revision < 1 {
			reviewError(w, points.ErrInvalidReview)
			return
		}
		review, err := points.DecideReview(r.Context(), api.db, id, input.Revision, approve)
		if err != nil {
			reviewError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, reviewResponse{Review: &review})
	}
}

func readReviewJSON(w http.ResponseWriter, r *http.Request, value any) error {
	const maxReviewJSON = 32 << 10
	controller := http.NewResponseController(w)
	if controller.SetReadDeadline(time.Now().Add(reviewTimeout)) == nil {
		defer controller.SetReadDeadline(time.Time{})
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxReviewJSON))
	decoder.DisallowUnknownFields()
	err := decoder.Decode(value)
	if err == nil {
		err = decoder.Decode(new(any))
		if errors.Is(err, io.EOF) {
			return nil
		}
	}
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return err
	}
	return points.ErrInvalidReview
}

func reviewError(w http.ResponseWriter, err error) {
	var limited *points.ReviewRateLimitError
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &limited):
		w.Header().Set("Retry-After", strconv.Itoa(limited.RetryAfter))
		writeJSON(w, http.StatusTooManyRequests, errorResponse{Error: limited.Error()})
	case errors.As(err, &tooLarge):
		writeJSON(w, http.StatusRequestEntityTooLarge, errorResponse{Error: "review_too_large"})
	case errors.Is(err, points.ErrInvalidReview):
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
	case errors.Is(err, pgx.ErrNoRows):
		writeJSON(w, http.StatusNotFound, errorResponse{Error: "review_resource_not_found"})
	case errors.Is(err, points.ErrReviewRequestConflict), errors.Is(err, points.ErrReviewRevisionConflict):
		writeJSON(w, http.StatusConflict, errorResponse{Error: err.Error()})
	default:
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) {
			slog.Error("Point review", "sql_state", pgErr.Code)
		} else {
			slog.Error("Point review", "error", err)
		}
		writeJSON(w, http.StatusServiceUnavailable, errorResponse{Error: "reviews_unavailable"})
	}
}
