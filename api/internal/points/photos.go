package points

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	PhotoURLPrefix = "/public/point-photos/"
	PhotoDirectory = "/var/lib/peperate/private/point-photos"
	MaxPhotoBytes  = 8 << 20
	maxPhotoPixels = 16_000_000
)

type Upload struct {
	ID   string
	MIME string
}

func SavePhoto(directory string, source io.Reader) (Upload, error) {
	raw, err := io.ReadAll(io.LimitReader(source, MaxPhotoBytes+1))
	if err != nil {
		return Upload{}, err
	}
	if len(raw) > MaxPhotoBytes {
		return Upload{}, ErrPhotos
	}
	config, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || (format != "png" && format != "jpeg") ||
		config.Width <= 0 || config.Height <= 0 || config.Width > maxPhotoPixels/config.Height {
		return Upload{}, ErrPhotos
	}
	picture, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return Upload{}, ErrPhotos
	}
	if err := os.MkdirAll(directory, 0750); err != nil {
		return Upload{}, err
	}
	upload := Upload{ID: strings.ToLower(rand.Text()), MIME: "image/" + format}
	path := filepath.Join(directory, upload.ID)
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0640)
	if err != nil {
		return Upload{}, err
	}
	if format == "png" {
		err = png.Encode(file, picture)
	} else {
		err = jpeg.Encode(file, picture, &jpeg.Options{Quality: 90})
	}
	if err = errors.Join(err, file.Sync(), file.Close()); err != nil {
		_ = os.Remove(path)
		return Upload{}, err
	}
	return upload, nil
}

func RemovePhotos(directory string, uploads []Upload) {
	for _, photo := range uploads {
		_ = os.Remove(filepath.Join(directory, photo.ID))
	}
}

func ReadPublicPhoto(ctx context.Context, db *pgxpool.Pool, id string) (Upload, error) {
	var photo Upload
	err := db.QueryRow(ctx, `
		SELECT a.id, a.mime_type FROM point_photo_assets a
		WHERE a.id = $1 AND EXISTS (
			SELECT 1 FROM point_photos f JOIN points p ON p.id = f.point_id
			WHERE f.asset_id = a.id AND p.published_at IS NOT NULL
		)
	`, id).Scan(&photo.ID, &photo.MIME)
	return photo, err
}

func ReadSubmissionPhoto(ctx context.Context, db *pgxpool.Pool, actor Actor, id string, position int32) (Upload, error) {
	var photo Upload
	err := db.QueryRow(ctx, `
		SELECT a.id, a.mime_type
		FROM point_submissions s
		JOIN point_submission_photos f ON f.submission_id = s.id
		JOIN point_photo_assets a ON a.id = f.asset_id
		WHERE s.id = $1 AND f.position = $2 AND ($3 OR s.submitted_by = $4)
	`, id, position, actor.IsAdmin, actor.DiscordID).Scan(&photo.ID, &photo.MIME)
	return photo, err
}
