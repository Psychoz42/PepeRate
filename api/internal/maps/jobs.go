package maps

import (
	"context"
	"crypto/rand"
	"encoding/base32"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

const MaxUploadBytes = 64 << 20
const maxImportSide = 8192

var (
	ErrUnknownWorld   = errors.New("unknown map world")
	ErrImportBusy     = errors.New("a map import is pending")
	ErrImportNotFound = errors.New("map import not found")
	ErrImportNotReady = errors.New("map import not ready")
)

type ImportJob struct {
	ID        string    `json:"id"`
	Status    string    `json:"status"`
	Error     *string   `json:"error"`
	Map       *Metadata `json:"map"`
	CreatedAt time.Time `json:"createdAt"`
}

type ImportList struct {
	ActiveVersion *string     `json:"activeVersion"`
	Imports       []ImportJob `json:"imports"`
}

type Imports struct {
	db         *pgxpool.Pool
	privateDir string
	publicDir  string
	upload     chan struct{}
	wake       chan struct{}
}

func NewImports(db *pgxpool.Pool) *Imports {
	return NewImportsAt(db, privateRoot, publicRoot)
}

func NewImportsAt(db *pgxpool.Pool, privateDir, publicDir string) *Imports {
	return &Imports{db: db, privateDir: privateDir, publicDir: publicDir, upload: make(chan struct{}, 1), wake: make(chan struct{}, 1)}
}

func (s *Imports) List(ctx context.Context, worldID string) (ImportList, error) {
	result := ImportList{Imports: []ImportJob{}}
	err := s.db.QueryRow(ctx, "SELECT active_map_version FROM worlds WHERE id=$1", worldID).Scan(&result.ActiveVersion)
	if errors.Is(err, pgx.ErrNoRows) {
		return ImportList{}, ErrUnknownWorld
	}
	if err != nil {
		return ImportList{}, err
	}
	rows, err := s.db.Query(ctx, `SELECT id, status, error_code, created_at, size, origin_x, origin_z FROM (
		(SELECT * FROM map_imports WHERE world_id=$1 ORDER BY created_at DESC, id DESC LIMIT 50)
		UNION SELECT * FROM map_imports WHERE world_id=$1 AND id=$2
	) AS recent ORDER BY created_at DESC, id DESC`, worldID, result.ActiveVersion)
	if err != nil {
		return ImportList{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var job ImportJob
		var size *int
		var originX, originZ int
		if err := rows.Scan(&job.ID, &job.Status, &job.Error, &job.CreatedAt, &size, &originX, &originZ); err != nil {
			return ImportList{}, err
		}
		if size != nil {
			preview := NewMetadata(worldID, job.ID, *size, originX, originZ)
			preview.TileURL = fmt.Sprintf("/api/v1/admin/worlds/%s/map-imports/%s/tiles/{z}/{x}/{y}.png", worldID, job.ID)
			job.Map = &preview
		}
		result.Imports = append(result.Imports, job)
	}
	return result, rows.Err()
}

func (s *Imports) Queue(ctx context.Context, worldID string, receive func(io.Writer) (int, int, error)) (ImportJob, error) {
	if !pathComponent(worldID) {
		return ImportJob{}, ErrUnknownWorld
	}
	select {
	case s.upload <- struct{}{}:
		defer func() { <-s.upload }()
	default:
		return ImportJob{}, ErrImportBusy
	}
	var known, pending bool
	if err := s.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM worlds WHERE id=$1),
		EXISTS (SELECT 1 FROM map_imports WHERE status IN ('queued', 'processing'))`, worldID).Scan(&known, &pending); err != nil {
		return ImportJob{}, err
	}
	if !known {
		return ImportJob{}, ErrUnknownWorld
	}
	if pending {
		return ImportJob{}, ErrImportBusy
	}
	var key [16]byte
	rand.Read(key[:])
	id := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(key[:])
	job := ImportJob{ID: id, Status: "queued"}
	dir := s.originalDir(worldID, job.ID)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return ImportJob{}, err
	}
	keepOriginal := false
	defer func() {
		if !keepOriginal {
			_ = os.RemoveAll(dir)
		}
	}()
	file, err := os.OpenFile(filepath.Join(dir, "original.png"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return ImportJob{}, err
	}
	originX, originZ, receiveErr := receive(file)
	closeErr := file.Close()
	if receiveErr != nil {
		return ImportJob{}, receiveErr
	}
	if closeErr != nil {
		return ImportJob{}, closeErr
	}
	if err := ctx.Err(); err != nil {
		return ImportJob{}, err
	}
	err = s.db.QueryRow(ctx, `INSERT INTO map_imports (id, world_id, origin_x, origin_z, status)
		VALUES ($1, $2, $3, $4, 'queued') RETURNING created_at`, job.ID, worldID, originX, originZ).Scan(&job.CreatedAt)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		if pgErr.ConstraintName == "map_imports_single_pending" {
			return ImportJob{}, ErrImportBusy
		}
		return ImportJob{}, err
	}
	// The queue entry may have committed even if the response from PostgreSQL was lost.
	keepOriginal = true
	select {
	case s.wake <- struct{}{}:
	default:
	}
	return job, err
}

func (s *Imports) Activate(ctx context.Context, worldID, id string) (Metadata, error) {
	if !pathComponent(worldID) || !validImportID(id) {
		return Metadata{}, ErrImportNotFound
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return Metadata{}, err
	}
	defer tx.Rollback(context.Background())
	var exists int
	err = tx.QueryRow(ctx, "SELECT 1 FROM worlds WHERE id=$1 FOR NO KEY UPDATE", worldID).Scan(&exists)
	if errors.Is(err, pgx.ErrNoRows) {
		return Metadata{}, ErrUnknownWorld
	}
	if err != nil {
		return Metadata{}, err
	}
	var status string
	var size *int
	var originX, originZ int
	err = tx.QueryRow(ctx, `SELECT status, size, origin_x, origin_z FROM map_imports
		WHERE world_id=$1 AND id=$2`, worldID, id).Scan(&status, &size, &originX, &originZ)
	if errors.Is(err, pgx.ErrNoRows) {
		return Metadata{}, ErrImportNotFound
	}
	if err != nil {
		return Metadata{}, err
	}
	if status != "ready" {
		return Metadata{}, ErrImportNotReady
	}
	if _, err := tx.Exec(ctx, `INSERT INTO map_versions (world_id, version, size, origin_x, origin_z)
		VALUES ($1, $2, $3, $4, $5) ON CONFLICT (world_id, version) DO NOTHING`, worldID, id, *size, originX, originZ); err != nil {
		return Metadata{}, err
	}
	if _, err := tx.Exec(ctx, "UPDATE worlds SET active_map_version=$2 WHERE id=$1", worldID, id); err != nil {
		return Metadata{}, err
	}
	if err := s.publishFiles(worldID, id); err != nil {
		return Metadata{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Metadata{}, err
	}
	return NewMetadata(worldID, id, *size, originX, originZ), nil
}

func (s *Imports) publishFiles(worldID, id string) error {
	target := s.publicTiles(worldID, id)
	if _, err := os.Stat(target); err == nil {
		// A repeated activation can reuse a tree published by an earlier attempt.
		return checkMapTileTree(target)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	preview := s.previewTiles(worldID, id)
	if err := checkMapTileTree(preview); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
		return err
	}
	return os.Rename(preview, target)
}

func checkMapTileTree(root string) error {
	tile := filepath.Join(root, "0", "0", "0.png")
	info, err := os.Stat(tile)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() == 0 {
		return fmt.Errorf("invalid overview tile at %s", tile)
	}
	return nil
}

func (s *Imports) OpenPreviewTile(ctx context.Context, worldID, id string, z, x, y int) (*os.File, error) {
	maxZoom := NewMetadata(worldID, id, maxImportSide, 0, 0).MaxZoom
	if !pathComponent(worldID) || !validImportID(id) || z < 0 || z > maxZoom || x < 0 || x >= 1<<z || y < 0 || y >= 1<<z {
		return nil, os.ErrNotExist
	}
	var size int
	err := s.db.QueryRow(ctx, "SELECT size FROM map_imports WHERE world_id=$1 AND id=$2 AND status='ready'", worldID, id).Scan(&size)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, os.ErrNotExist
	}
	if err != nil {
		return nil, err
	}
	if z > NewMetadata(worldID, id, size, 0, 0).MaxZoom {
		return nil, os.ErrNotExist
	}
	tile := filepath.Join(strconv.Itoa(z), strconv.Itoa(x), strconv.Itoa(y)+".png")
	file, err := os.Open(filepath.Join(s.previewTiles(worldID, id), tile))
	if errors.Is(err, os.ErrNotExist) {
		// Activation moves the complete tree atomically from the preview path to the public path.
		return os.Open(filepath.Join(s.publicTiles(worldID, id), tile))
	}
	return file, err
}

func (s *Imports) originalDir(worldID, id string) string {
	return filepath.Join(s.privateDir, worldID, id)
}

func (s *Imports) workTiles(id string) string {
	return filepath.Join(s.publicDir, ".staging", "map-import-work", id)
}

func (s *Imports) previewTiles(worldID, id string) string {
	return filepath.Join(s.publicDir, ".staging", "map-imports", worldID, id)
}

func (s *Imports) publicTiles(worldID, id string) string {
	return filepath.Join(s.publicDir, "maps", worldID, id)
}

func pathComponent(value string) bool {
	return filepath.IsLocal(value) && filepath.Base(value) == value && value != "."
}

func validImportID(id string) bool {
	if len(id) != 26 {
		return false
	}
	for _, char := range id {
		if (char < 'A' || char > 'Z') && (char < '2' || char > '7') {
			return false
		}
	}
	return true
}
