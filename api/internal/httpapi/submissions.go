package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"peperate/internal/auth"
	"peperate/internal/points"
)

const (
	submissionPath = "/api/v1/point-submissions"
	adminPointPath = "/api/v1/admin"
	uploadTimeout  = 2 * time.Minute
)

func (api api) registerSubmissions(mux *http.ServeMux) {
	const timeout = 8 * time.Second
	mux.HandleFunc("GET "+submissionPath, api.withSession(timeout, api.listSubmissions))
	mux.HandleFunc("POST "+submissionPath, api.withSession(uploadTimeout, api.createSubmission))
	mux.HandleFunc("GET "+submissionPath+"/{submissionId}", api.withSession(timeout, api.readSubmission))
	mux.HandleFunc("GET "+submissionPath+"/{submissionId}/photos/{position}", api.withSession(timeout, api.submissionPhoto))
	mux.HandleFunc("GET /api/v1/worlds/{id}/points/{pointId}/edit", api.withSession(timeout, api.pointForEdit))
	mux.HandleFunc("GET "+adminPointPath+"/point-submissions", api.withSession(timeout, api.listQueue))
	mux.HandleFunc("POST "+adminPointPath+"/point-submissions/{submissionId}/decision", api.withSession(timeout, api.decideSubmission))
	mux.HandleFunc("POST "+adminPointPath+"/points", api.withSession(uploadTimeout, api.createPoint))
	mux.HandleFunc("GET "+points.PhotoURLPrefix+"{assetId}", api.publicPointPhoto)
}

func pointActor(user *auth.User) points.Actor {
	return points.Actor{DiscordID: user.DiscordID, IsAdmin: user.IsAdmin}
}

func (api api) pointForEdit(w http.ResponseWriter, r *http.Request, user *auth.User) {
	if !user.IsAdmin && !user.IsPlayer {
		writeJSON(w, http.StatusForbidden, errorResponse{Error: "player_role_required"})
		return
	}
	edit, err := points.ReadForEdit(r.Context(), api.db, pointActor(user), r.PathValue("id"), r.PathValue("pointId"))
	if err != nil {
		pointWriteError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, edit)
}

func (api api) listSubmissions(w http.ResponseWriter, r *http.Request, user *auth.User) {
	api.submissionList(w, r, user, false)
}

func (api api) listQueue(w http.ResponseWriter, r *http.Request, user *auth.User) {
	if !user.IsAdmin {
		writeJSON(w, http.StatusForbidden, errorResponse{Error: "admin_required"})
		return
	}
	api.submissionList(w, r, user, true)
}

func (api api) submissionList(w http.ResponseWriter, r *http.Request, user *auth.User, queue bool) {
	submissions, err := points.ListSubmissions(r.Context(), api.db, pointActor(user), queue)
	if err != nil {
		pointWriteError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Submissions []points.SubmissionSummary `json:"submissions"`
	}{Submissions: submissions})
}

func (api api) readSubmission(w http.ResponseWriter, r *http.Request, user *auth.User) {
	submission, err := points.ReadSubmission(r.Context(), api.db, pointActor(user), r.PathValue("submissionId"))
	if err != nil {
		pointWriteError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, submission)
}

func (api api) createSubmission(w http.ResponseWriter, r *http.Request, user *auth.User) {
	if !user.IsPlayer && !user.IsAdmin {
		writeJSON(w, http.StatusForbidden, errorResponse{Error: "player_role_required"})
		return
	}
	api.writeSubmission(w, r, user, false)
}

func (api api) createPoint(w http.ResponseWriter, r *http.Request, user *auth.User) {
	if !user.IsAdmin {
		writeJSON(w, http.StatusForbidden, errorResponse{Error: "admin_required"})
		return
	}
	api.writeSubmission(w, r, user, true)
}

func (api api) writeSubmission(w http.ResponseWriter, r *http.Request, user *auth.User, direct bool) {
	deadline, _ := r.Context().Deadline()
	controller := http.NewResponseController(w)
	if controller.SetReadDeadline(deadline) == nil {
		defer controller.SetReadDeadline(time.Time{})
	}
	input, photos, err := api.readSubmissionForm(w, r)
	keepFiles := false
	defer func() {
		if !keepFiles {
			points.RemovePhotos(api.photoDirectory, photos)
		}
	}()
	if err != nil {
		pointWriteError(w, err)
		return
	}
	if !direct && input.PointID == "" && !user.IsPlayer {
		writeJSON(w, http.StatusForbidden, errorResponse{Error: "player_role_required"})
		return
	}
	result, keepFiles, err := points.CreateSubmission(r.Context(), api.db, pointActor(user), input, photos, direct)
	if err != nil {
		pointWriteError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, result)
}

func (api api) readSubmissionForm(w http.ResponseWriter, r *http.Request) (points.SubmissionInput, []points.Upload, error) {
	const maxDataSize = 40 << 10
	var input points.SubmissionInput
	var photos []points.Upload
	r.Body = http.MaxBytesReader(w, r.Body, points.MaxPhotoBytes*points.MaxPhotos+2*maxDataSize)
	reader, err := r.MultipartReader()
	if err != nil {
		return input, photos, points.ErrInvalid
	}
	hasData := false
	for {
		part, err := reader.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return input, photos, multipartError(err)
		}
		switch part.FormName() {
		case "data":
			if hasData {
				return input, photos, points.ErrInvalid
			}
			data, err := io.ReadAll(io.LimitReader(part, maxDataSize+1))
			if err != nil {
				return input, photos, multipartError(err)
			}
			if len(data) > maxDataSize {
				return input, photos, points.ErrInvalid
			}
			decoder := json.NewDecoder(bytes.NewReader(data))
			decoder.DisallowUnknownFields()
			if err := decoder.Decode(&input); err != nil || decoder.Decode(new(any)) != io.EOF {
				return input, photos, points.ErrInvalid
			}
			hasData = true
		case "photos":
			if len(photos) == points.MaxPhotos || part.FileName() == "" {
				return input, photos, points.ErrPhotos
			}
			upload, err := points.SavePhoto(api.photoDirectory, part)
			if err != nil {
				return input, photos, err
			}
			photos = append(photos, upload)
		default:
			return input, photos, points.ErrInvalid
		}
	}
	if !hasData {
		return input, photos, points.ErrInvalid
	}
	return input, photos, nil
}

func multipartError(err error) error {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return err
	}
	return points.ErrInvalid
}

func (api api) decideSubmission(w http.ResponseWriter, r *http.Request, user *auth.User) {
	if !user.IsAdmin {
		writeJSON(w, http.StatusForbidden, errorResponse{Error: "admin_required"})
		return
	}
	var body struct {
		Decision string `json:"decision"`
		Reason   string `json:"reason"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&body); err != nil || decoder.Decode(new(any)) != io.EOF {
		pointWriteError(w, points.ErrInvalid)
		return
	}
	result, err := points.DecideSubmission(r.Context(), api.db, r.PathValue("submissionId"), user.DiscordID, body.Decision, body.Reason)
	if err != nil {
		pointWriteError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (api api) submissionPhoto(w http.ResponseWriter, r *http.Request, user *auth.User) {
	position, err := strconv.ParseInt(r.PathValue("position"), 10, 32)
	if err != nil || position < 0 {
		pointWriteError(w, pgx.ErrNoRows)
		return
	}
	photo, err := points.ReadSubmissionPhoto(r.Context(), api.db, pointActor(user), r.PathValue("submissionId"), int32(position))
	api.servePointPhoto(w, r, photo, err)
}

func (api api) publicPointPhoto(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	photo, err := points.ReadPublicPhoto(ctx, api.db, r.PathValue("assetId"))
	api.servePointPhoto(w, r, photo, err)
}

func (api api) servePointPhoto(w http.ResponseWriter, r *http.Request, photo points.Upload, err error) {
	if err != nil {
		pointWriteError(w, err)
		return
	}
	file, err := os.Open(filepath.Join(api.photoDirectory, photo.ID))
	if err != nil {
		pointWriteError(w, err)
		return
	}
	defer file.Close()
	w.Header().Set("Content-Type", photo.MIME)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, photo.ID, time.Time{}, file)
}

func pointWriteError(w http.ResponseWriter, err error) {
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &tooLarge):
		writeJSON(w, http.StatusRequestEntityTooLarge, errorResponse{Error: "point_upload_too_large"})
	case errors.Is(err, pgx.ErrNoRows):
		writeJSON(w, http.StatusNotFound, errorResponse{Error: "point_resource_not_found"})
	case errors.Is(err, points.ErrForbidden):
		writeJSON(w, http.StatusForbidden, errorResponse{Error: "point_author_required"})
	case errors.Is(err, points.ErrStale), errors.Is(err, points.ErrDecided):
		writeJSON(w, http.StatusConflict, errorResponse{Error: err.Error()})
	case errors.Is(err, points.ErrInvalid), errors.Is(err, points.ErrInvalidAuthors),
		errors.Is(err, points.ErrConsent), errors.Is(err, points.ErrPhotos):
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
	default:
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) {
			slog.Error("Point submission", "sql_state", pgErr.Code)
		} else {
			slog.Error("Point submission", "error", err)
		}
		writeJSON(w, http.StatusServiceUnavailable, errorResponse{Error: "point_submission_unavailable"})
	}
}
