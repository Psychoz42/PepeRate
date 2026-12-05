package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"peperate/internal/database"
	"peperate/internal/httpapi"
	"peperate/internal/maps"
	"peperate/internal/points"
)

func main() {
	if err := run(); err != nil {
		slog.Error("PepeRate stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
	command := "serve"
	if len(os.Args) >= 2 {
		command = os.Args[1]
	}
	if command != "import-map" && (len(os.Args) > 2 || (command != "serve" && command != "migrate" && command != "seed-demo")) {
		return fmt.Errorf("usage: peperate [serve|migrate|import-map|seed-demo]")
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

	switch command {
	case "import-map":
		return importMap(ctx, db, os.Args[2:])
	case "migrate":
		if err := database.Migrate(ctx, db); err != nil {
			return err
		}
		slog.Info("Database migrations are up to date")
		return nil
	case "seed-demo":
		if err := points.SeedDemo(ctx, db); err != nil {
			return fmt.Errorf("seed demo points: %w", err)
		}
		slog.Info("Demo points are available in mp1")
		return nil
	}

	addr := os.Getenv("PEPERATE_HTTP_ADDR")
	if addr == "" {
		addr = ":8080"
	}
	mapImports := maps.NewImports(db)
	workerCtx, stopMapWorker := context.WithCancel(ctx)
	defer stopMapWorker()
	go mapImports.Run(workerCtx)
	server := &http.Server{
		Addr:              addr,
		Handler:           httpapi.New(db, mapImports),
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

func importMap(ctx context.Context, db *pgxpool.Pool, args []string) error {
	flags := flag.NewFlagSet("import-map", flag.ContinueOnError)
	world := flags.String("world", "", "world ID")
	source := flags.String("file", "", "square PNG file")
	x := flags.String("origin-x", "", "pixel grid column at game X=0")
	z := flags.String("origin-z", "", "pixel grid row at game Z=0")
	if err := flags.Parse(args); err != nil {
		return err
	}
	originX, xErr := strconv.ParseInt(*x, 10, 32)
	originZ, zErr := strconv.ParseInt(*z, 10, 32)
	if flags.NArg() != 0 || *world == "" || *source == "" || xErr != nil || zErr != nil {
		return fmt.Errorf("usage: peperate import-map -world ID -file FILE -origin-x INTEGER -origin-z INTEGER")
	}
	metadata, err := maps.NewImports(db).Import(ctx, *world, *source, int(originX), int(originZ))
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(metadata)
}
