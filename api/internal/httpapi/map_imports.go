package httpapi

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"peperate/internal/auth"
	"peperate/internal/maps"
)

const mapImportsPath = "/api/v1/admin/worlds/{worldId}/map-imports"
const maxMapRequestBytes = maps.MaxUploadBytes + (1 << 20)

var (
	errInvalidMapUpload = errors.New("invalid map upload")
	errInvalidMapOrigin = errors.New("invalid map origin")
	errMapFileTooLarge  = errors.New("map file too large")
)

type mapImportResponse struct {
	Import maps.ImportJob `json:"import"`
}

func (api api) registerMapImports(mux *http.ServeMux) {
	mux.HandleFunc("GET "+mapImportsPath, api.mapAdmin(5*time.Second, api.listMapImports))
	mux.HandleFunc("POST "+mapImportsPath, api.mapAdmin(uploadTimeout, api.queueMapImport))
	mux.HandleFunc("POST "+mapImportsPath+"/{importId}/activate", api.mapAdmin(10*time.Second, api.activateMapImport))
	mux.HandleFunc("GET "+mapImportsPath+"/{importId}/tiles/{z}/{x}/{file}", api.mapAdmin(5*time.Second, api.previewMapTile))
}

func (api api) mapAdmin(timeout time.Duration, handler http.HandlerFunc) http.HandlerFunc {
	return api.withSession(timeout, func(w http.ResponseWriter, r *http.Request, user *auth.User) {
		if !user.IsAdmin {
			writeJSON(w, http.StatusForbidden, errorResponse{Error: "admin_required"})
			return
		}
		handler(w, r)
	})
}

func (api api) listMapImports(w http.ResponseWriter, r *http.Request) {
	list, err := api.mapImports.List(r.Context(), r.PathValue("worldId"))
	if err != nil {
		mapImportError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (api api) queueMapImport(w http.ResponseWriter, r *http.Request) {
	if r.ContentLength > maxMapRequestBytes {
		mapImportError(w, errMapFileTooLarge)
		return
	}
	deadline, _ := r.Context().Deadline()
	controller := http.NewResponseController(w)
	if controller.SetReadDeadline(deadline) == nil {
		defer controller.SetReadDeadline(time.Time{})
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxMapRequestBytes)
	job, err := api.mapImports.Queue(r.Context(), r.PathValue("worldId"), func(dest io.Writer) (int, int, error) {
		return readMapUpload(r, dest)
	})
	if err != nil {
		mapImportError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, mapImportResponse{Import: job})
}

func readMapUpload(r *http.Request, dest io.Writer) (int, int, error) {
	form, err := r.MultipartReader()
	if err != nil {
		return 0, 0, errInvalidMapUpload
	}
	var originX, originZ int32
	seen := make(map[string]bool, 3)
	for {
		part, err := form.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return 0, 0, mapUploadReadError(err)
		}
		name := part.FormName()
		if seen[name] {
			return 0, 0, errInvalidMapUpload
		}
		seen[name] = true
		switch name {
		case "file":
			if part.FileName() == "" {
				return 0, 0, errInvalidMapUpload
			}
			count, err := io.Copy(dest, io.LimitReader(part, maps.MaxUploadBytes+1))
			if err != nil {
				return 0, 0, mapUploadReadError(err)
			}
			if count > maps.MaxUploadBytes {
				return 0, 0, errMapFileTooLarge
			}
			if count == 0 {
				return 0, 0, errInvalidMapUpload
			}
		case "originX", "originZ":
			if part.FileName() != "" {
				return 0, 0, errInvalidMapOrigin
			}
			value, err := io.ReadAll(io.LimitReader(part, 17))
			if err != nil {
				return 0, 0, mapUploadReadError(err)
			}
			origin, err := strconv.ParseInt(string(value), 10, 32)
			if len(value) == 17 || err != nil {
				return 0, 0, errInvalidMapOrigin
			}
			if name == "originX" {
				originX = int32(origin)
			} else {
				originZ = int32(origin)
			}
		default:
			return 0, 0, errInvalidMapUpload
		}
	}
	if !seen["file"] {
		return 0, 0, errInvalidMapUpload
	}
	if !seen["originX"] || !seen["originZ"] {
		return 0, 0, errInvalidMapOrigin
	}
	return int(originX), int(originZ), nil
}

func mapUploadReadError(err error) error {
	var sizeErr *http.MaxBytesError
	if errors.As(err, &sizeErr) {
		return errMapFileTooLarge
	}
	var diskErr *os.PathError
	if errors.As(err, &diskErr) {
		return err
	}
	return errInvalidMapUpload
}

func (api api) activateMapImport(w http.ResponseWriter, r *http.Request) {
	mapMetadata, err := api.mapImports.Activate(r.Context(), r.PathValue("worldId"), r.PathValue("importId"))
	if err != nil {
		mapImportError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Map maps.Metadata `json:"map"`
	}{Map: mapMetadata})
}

func (api api) previewMapTile(w http.ResponseWriter, r *http.Request) {
	z, zErr := strconv.Atoi(r.PathValue("z"))
	x, xErr := strconv.Atoi(r.PathValue("x"))
	yPart, png := strings.CutSuffix(r.PathValue("file"), ".png")
	y, yErr := strconv.Atoi(yPart)
	if !png || zErr != nil || xErr != nil || yErr != nil {
		writeJSON(w, http.StatusNotFound, errorResponse{Error: "map_tile_not_found"})
		return
	}
	tile, err := api.mapImports.OpenPreviewTile(r.Context(), r.PathValue("worldId"), r.PathValue("importId"), z, x, y)
	if errors.Is(err, os.ErrNotExist) {
		writeJSON(w, http.StatusNotFound, errorResponse{Error: "map_tile_not_found"})
		return
	}
	if err != nil {
		mapImportError(w, err)
		return
	}
	defer tile.Close()
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "private, no-store")
	http.ServeContent(w, r, r.PathValue("file"), time.Time{}, tile)
}

func mapImportError(w http.ResponseWriter, err error) {
	var status int
	var code string
	switch {
	case errors.Is(err, maps.ErrUnknownWorld):
		status, code = http.StatusNotFound, "world_not_found"
	case errors.Is(err, maps.ErrImportNotFound):
		status, code = http.StatusNotFound, "map_import_not_found"
	case errors.Is(err, maps.ErrImportNotReady):
		status, code = http.StatusConflict, "map_import_not_ready"
	case errors.Is(err, maps.ErrImportBusy):
		status, code = http.StatusConflict, "map_import_busy"
	case errors.Is(err, errInvalidMapUpload):
		status, code = http.StatusBadRequest, "invalid_map_upload"
	case errors.Is(err, errInvalidMapOrigin):
		status, code = http.StatusBadRequest, "invalid_map_origin"
	case errors.Is(err, errMapFileTooLarge):
		status, code = http.StatusRequestEntityTooLarge, "map_file_too_large"
	default:
		slog.Error("Handle map import", "error", err)
		status, code = http.StatusServiceUnavailable, "map_import_unavailable"
	}
	writeJSON(w, status, errorResponse{Error: code})
}
