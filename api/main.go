package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"peperate/internal/database"
	"peperate/internal/httpapi"
)

func main() {
	if err := run(); err != nil {
		slog.Error("PepeRate stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
	command := "serve"
	if len(os.Args) == 2 {
		command = os.Args[1]
	}
	if len(os.Args) > 2 || (command != "serve" && command != "migrate") {
		return fmt.Errorf("usage: peperate [serve|migrate]")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	connectCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	db, err := pgxpool.New(connectCtx, "")
	if err != nil {
		return fmt.Errorf("configure database: %w", err)
	}
	defer db.Close()
	if err := db.Ping(connectCtx); err != nil {
		return fmt.Errorf("connect to database: %w", err)
	}

	if command == "migrate" {
		if err := database.Migrate(ctx, db); err != nil {
			return err
		}
		slog.Info("Database migrations are up to date")
		return nil
	}

	addr := os.Getenv("PEPERATE_HTTP_ADDR")
	if addr == "" {
		addr = ":8080"
	}
	server := &http.Server{
		Addr:              addr,
		Handler:           httpapi.New(db),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	serverErrors := make(chan error, 1)
	go func() { serverErrors <- server.ListenAndServe() }()

	slog.Info("API starting", "address", addr)
	select {
	case err := <-serverErrors:
		return err
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return server.Shutdown(shutdownCtx)
	}
}
