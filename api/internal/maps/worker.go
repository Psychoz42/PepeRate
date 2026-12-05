package maps

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type importTask struct {
	id, worldID      string
	originX, originZ int
}

func (s *Imports) Run(ctx context.Context) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for ctx.Err() == nil {
		if err := s.runNext(ctx); err != nil && ctx.Err() == nil {
			slog.Error("Run map import", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-s.wake:
		case <-ticker.C:
		}
	}
}

func (s *Imports) runNext(ctx context.Context) error {
	claim, cancelClaim := context.WithTimeout(ctx, 5*time.Second)
	defer cancelClaim()
	conn, err := s.db.Acquire(claim)
	if err != nil {
		return err
	}
	defer conn.Release()
	// This lock belongs to the physical connection. Another process can recover
	// an interrupted import only after its worker has released the connection.
	var key int64
	var locked bool
	err = conn.QueryRow(claim, `SELECT key, pg_try_advisory_lock(key)
		FROM (SELECT hashtextextended(current_schema(), 570189) AS key) AS worker_lock`).Scan(&key, &locked)
	if err != nil {
		// A failed response may still have acquired the session lock.
		closeWorkerConnection(conn)
		return err
	}
	if !locked {
		return nil
	}
	defer unlockWorker(conn, key)
	if err := s.recoverInterrupted(claim, conn); err != nil {
		return err
	}
	var job importTask
	err = conn.QueryRow(claim, `UPDATE map_imports SET status='processing' WHERE status='queued'
		RETURNING id, world_id, origin_x, origin_z`).Scan(&job.id, &job.worldID, &job.originX, &job.originZ)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	cancelClaim()
	return s.process(ctx, conn, job)
}

func closeWorkerConnection(conn *pgxpool.Conn) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = conn.Hijack().Close(ctx)
}

func unlockWorker(conn *pgxpool.Conn, key int64) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var unlocked bool
	err := conn.QueryRow(ctx, "SELECT pg_advisory_unlock($1)", key).Scan(&unlocked)
	if err != nil || !unlocked {
		closeWorkerConnection(conn)
	}
}

func (s *Imports) recoverInterrupted(ctx context.Context, conn *pgxpool.Conn) error {
	var job importTask
	err := conn.QueryRow(ctx, `UPDATE map_imports SET status='failed', error_code='map_import_interrupted'
		WHERE status='processing' RETURNING id, world_id`).Scan(&job.id, &job.worldID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	s.cleanFailed(job)
	return nil
}

func (s *Imports) process(ctx context.Context, conn *pgxpool.Conn, job importTask) error {
	work, cancelWork := context.WithTimeout(ctx, 2*time.Minute)
	defer cancelWork()
	meta, err := s.prepareJob(work, job)
	finish, cancelFinish := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancelFinish()
	if err == nil {
		_, err := conn.Exec(finish, "UPDATE map_imports SET status='ready', size=$2 WHERE id=$1 AND status='processing'", job.id, meta.Size)
		return err
	}
	code := "map_import_failed"
	switch {
	case ctx.Err() != nil:
		code = "map_import_interrupted"
	case work.Err() != nil:
		code = "map_import_timed_out"
	case errors.Is(err, errInvalidPNG):
		code = "invalid_map_png"
	case errors.Is(err, errInvalidDimensions):
		code = "invalid_map_dimensions"
	default:
		slog.Error("Prepare map import", "id", job.id, "world", job.worldID, "error", err)
	}
	if _, err := conn.Exec(finish, "UPDATE map_imports SET status='failed', error_code=$2 WHERE id=$1 AND status='processing'", job.id, code); err != nil {
		return err
	}
	s.cleanFailed(job)
	return nil
}

func (s *Imports) prepareJob(ctx context.Context, job importTask) (Metadata, error) {
	if !pathComponent(job.worldID) || !validImportID(job.id) {
		return Metadata{}, fmt.Errorf("invalid map import path")
	}
	stage := s.workTiles(job.id)
	if err := os.MkdirAll(stage, 0755); err != nil {
		return Metadata{}, err
	}
	original := filepath.Join(s.originalDir(job.worldID, job.id), "original.png")
	meta, err := prepare(ctx, original, stage, job.worldID, job.id, job.originX, job.originZ, maxImportSide)
	if err != nil {
		return Metadata{}, err
	}
	if err := ctx.Err(); err != nil {
		return Metadata{}, err
	}
	preview := s.previewTiles(job.worldID, job.id)
	if err := os.MkdirAll(filepath.Dir(preview), 0755); err != nil {
		return Metadata{}, err
	}
	return meta, os.Rename(stage, preview)
}

func (s *Imports) cleanFailed(job importTask) {
	if !pathComponent(job.worldID) || !validImportID(job.id) {
		return
	}
	for _, path := range []string{s.workTiles(job.id), s.previewTiles(job.worldID, job.id), s.originalDir(job.worldID, job.id)} {
		if err := os.RemoveAll(path); err != nil {
			slog.Error("Clean failed map import", "id", job.id, "world", job.worldID, "error", err)
		}
	}
}
