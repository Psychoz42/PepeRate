package maps

import (
	"context"
	"crypto/rand"
	"fmt"
	"image/png"
	"io"
	"os"
	"path/filepath"

	"github.com/jackc/pgx/v5/pgxpool"
)

const privateRoot = "/var/lib/peperate/private/maps"
const publicRoot = "/var/lib/peperate/public"

func Import(ctx context.Context, db *pgxpool.Pool, world, source string, originX, originZ int) (Metadata, error) {
	var exists bool
	if err := db.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM worlds WHERE id=$1)", world).Scan(&exists); err != nil {
		return Metadata{}, err
	}
	if !exists || !filepath.IsLocal(world) || filepath.Base(world) != world {
		return Metadata{}, fmt.Errorf("unknown world %q", world)
	}
	version := rand.Text()
	private := filepath.Join(privateRoot, world, version)
	if err := os.MkdirAll(private, 0700); err != nil {
		return Metadata{}, err
	}
	published := false
	defer func() {
		if !published {
			os.RemoveAll(private)
		}
	}()
	original := filepath.Join(private, "original.png")
	if err := copyOriginal(source, original); err != nil {
		return Metadata{}, err
	}
	// Keep the unfinished tree on the publication volume for an atomic rename.
	stage := filepath.Join(publicRoot, ".staging", version)
	if err := os.MkdirAll(stage, 0755); err != nil {
		return Metadata{}, err
	}
	defer os.RemoveAll(stage)
	metadata, err := prepare(ctx, original, stage, world, version, originX, originZ)
	if err != nil {
		return Metadata{}, err
	}
	if err := ctx.Err(); err != nil {
		return Metadata{}, err
	}
	finalRoot := filepath.Join(publicRoot, "maps", world)
	if err := os.MkdirAll(finalRoot, 0755); err != nil {
		return Metadata{}, err
	}
	if err := os.Rename(stage, filepath.Join(finalRoot, version)); err != nil {
		return Metadata{}, err
	}
	// Keep complete files even if the DB connection fails while confirming COMMIT.
	// Existing readers continue to use their immutable version URLs.
	published = true
	tx, err := db.Begin(ctx)
	if err != nil {
		return Metadata{}, err
	}
	defer tx.Rollback(context.Background())
	if _, err := tx.Exec(ctx, `INSERT INTO map_versions (world_id, version, size, origin_x, origin_z)
		VALUES ($1,$2,$3,$4,$5)`, world, version, metadata.Size, originX, originZ); err != nil {
		return Metadata{}, err
	}
	if _, err := tx.Exec(ctx, "UPDATE worlds SET active_map_version=$2 WHERE id=$1", world, version); err != nil {
		return Metadata{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Metadata{}, err
	}
	return metadata, nil
}

func copyOriginal(source, dest string) error {
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func prepare(ctx context.Context, original, stage, world, version string, originX, originZ int) (Metadata, error) {
	in, err := os.Open(original)
	if err != nil {
		return Metadata{}, err
	}
	defer in.Close()
	cfg, err := png.DecodeConfig(in)
	if err != nil {
		return Metadata{}, fmt.Errorf("read PNG header: %w", err)
	}
	if cfg.Width != cfg.Height {
		return Metadata{}, fmt.Errorf("expected square PNG, got %dx%d", cfg.Width, cfg.Height)
	}
	if _, err := in.Seek(0, io.SeekStart); err != nil {
		return Metadata{}, err
	}
	src, err := png.Decode(in)
	if err != nil {
		return Metadata{}, fmt.Errorf("decode PNG: %w", err)
	}
	meta := NewMetadata(world, version, cfg.Width, originX, originZ)
	return meta, writePyramid(ctx, stage, src, meta.MaxZoom)
}
