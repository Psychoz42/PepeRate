package points

import (
	"context"
	_ "embed"
	"fmt"
	"os"
	"path/filepath"

	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed demo.sql
var demoSQL string

//go:embed assets/fountain.webp
var fountainImage []byte

func SeedDemo(ctx context.Context, db *pgxpool.Pool) error {
	if err := publishDemoImage(); err != nil {
		return fmt.Errorf("publish demo image: %w", err)
	}
	tx, err := db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(context.Background())
	if _, err := tx.Exec(ctx, demoSQL); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func publishDemoImage() error {
	const root = "/var/lib/peperate/public"
	stage := filepath.Join(root, ".staging")
	album := filepath.Join(root, "demo")
	for _, directory := range []string{stage, album} {
		if err := os.MkdirAll(directory, 0755); err != nil {
			return err
		}
	}
	file, err := os.CreateTemp(stage, "fountain-*.webp")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(fountainImage)
	modeErr := file.Chmod(0644)
	closeErr := file.Close()
	for _, err := range []error{writeErr, modeErr, closeErr} {
		if err != nil {
			return err
		}
	}
	return os.Rename(file.Name(), filepath.Join(album, "fountain-v1.webp"))
}
