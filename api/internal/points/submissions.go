package points

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	MaxPhotos  = 6
	MaxAuthors = 20
)

var (
	ErrForbidden      = errors.New("point_edit_forbidden")
	ErrInvalid        = errors.New("invalid_point_submission")
	ErrInvalidAuthors = errors.New("invalid_point_authors")
	ErrConsent        = errors.New("author_consent_required")
	ErrPhotos         = errors.New("invalid_point_photos")
	ErrStale          = errors.New("point_revision_changed")
	ErrDecided        = errors.New("point_submission_decided")
	requestKeyPattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{16,64}$`)
)

type SubmissionInput struct {
	RequestID   string   `json:"requestId"`
	PointID     string   `json:"pointId"`
	Revision    int      `json:"revision"`
	WorldID     string   `json:"worldId"`
	X           *int     `json:"x"`
	Z           *int     `json:"z"`
	Kind        string   `json:"kind"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	AuthorIDs   []string `json:"authorIds"`
	KeepPhotos  []int    `json:"keepPhotos"`
	Consent     bool     `json:"consent"`
}

type SubmissionAuthor struct {
	Name            string `json:"name"`
	DiscordID       string `json:"discordId,omitempty"`
	DiscordUsername string `json:"discordUsername,omitempty"`
}

type SubmissionResult struct {
	ID      string  `json:"id"`
	PointID *string `json:"pointId"`
	Status  string  `json:"status"`
}

type PlaceSnapshot struct {
	WorldID     string             `json:"worldId"`
	X           int                `json:"x"`
	Z           int                `json:"z"`
	Kind        string             `json:"kind"`
	Name        string             `json:"name"`
	Description string             `json:"description"`
	Authors     []SubmissionAuthor `json:"authors"`
	Photos      []SnapshotPhoto    `json:"photos"`
}

type SnapshotPhoto struct {
	Photo
	Position int `json:"position"`
}

type EditSnapshot struct {
	PlaceSnapshot
	Revision int `json:"revision"`
}

type Actor struct {
	DiscordID string
	IsAdmin   bool
}

type queryRower interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func ReadForEdit(ctx context.Context, db *pgxpool.Pool, actor Actor, worldID, pointID string) (EditSnapshot, error) {
	edit, allowed, err := readForEdit(ctx, db, actor, pointID)
	if err != nil {
		return EditSnapshot{}, err
	}
	if edit.WorldID != worldID {
		return EditSnapshot{}, pgx.ErrNoRows
	}
	if !allowed {
		return EditSnapshot{}, ErrForbidden
	}
	return edit, nil
}

func readForEdit(ctx context.Context, queryer queryRower, actor Actor, pointID string) (EditSnapshot, bool, error) {
	const query = `
		SELECT p.world_id, p.x, p.z, p.kind, p.name, p.description, p.revision,
			COALESCE((
				SELECT jsonb_agg(jsonb_strip_nulls(jsonb_build_object(
					'name', a.display_name, 'discordId', a.discord_user_id, 'discordUsername', d.username
				)) ORDER BY a.position)
				FROM point_authors a LEFT JOIN discord_accounts d USING (discord_user_id)
				WHERE a.point_id = p.id
			), '[]'::jsonb),
			COALESCE((
				SELECT jsonb_agg(jsonb_build_object('url', f.url, 'alt', f.alt, 'caption', f.caption, 'position', f.position)
					ORDER BY f.position)
				FROM point_photos f WHERE f.point_id = p.id
			), '[]'::jsonb),
			($2 OR EXISTS (SELECT 1 FROM point_authors a WHERE a.point_id = p.id AND a.discord_user_id = $3))
		FROM points p WHERE p.id = $1 AND p.published_at IS NOT NULL
	`
	var edit EditSnapshot
	var allowed bool
	err := queryer.QueryRow(ctx, query, pointID, actor.IsAdmin, actor.DiscordID).Scan(
		&edit.WorldID, &edit.X, &edit.Z, &edit.Kind, &edit.Name, &edit.Description, &edit.Revision,
		&edit.Authors, &edit.Photos, &allowed,
	)
	return edit, allowed, err
}

// CreateSubmission returns keepFiles when the uploaded files may be referenced by a committed row.
func CreateSubmission(ctx context.Context, db *pgxpool.Pool, actor Actor, input SubmissionInput, uploads []Upload, direct bool) (result SubmissionResult, keepFiles bool, err error) {
	input.Name = strings.TrimSpace(input.Name)
	input.Description = strings.TrimSpace(input.Description)
	if err := input.validate(len(uploads), direct); err != nil {
		return result, false, err
	}
	if input.RequestID == "" {
		input.RequestID = rand.Text()
	}

	tx, err := db.Begin(ctx)
	if err != nil {
		return result, false, err
	}
	defer tx.Rollback(context.Background())
	result, err = findRequest(ctx, tx, actor, input.RequestID)
	if !errors.Is(err, pgx.ErrNoRows) {
		return result, false, err
	}

	var current EditSnapshot
	var pointID, revision any
	if input.PointID != "" {
		var allowed bool
		var lockedID string
		err = tx.QueryRow(ctx, "SELECT id FROM points WHERE id = $1 AND published_at IS NOT NULL FOR UPDATE", input.PointID).Scan(&lockedID)
		if err != nil {
			return result, false, err
		}
		result, err = findRequest(ctx, tx, actor, input.RequestID)
		if !errors.Is(err, pgx.ErrNoRows) {
			return result, false, err
		}
		current, allowed, err = readForEdit(ctx, tx, actor, input.PointID)
		if err != nil {
			return result, false, err
		}
		if !allowed {
			return result, false, ErrForbidden
		}
		if input.Revision != current.Revision {
			return result, false, ErrStale
		}
		pointID, revision = input.PointID, input.Revision
	}

	var worldExists bool
	err = tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM worlds WHERE id = $1)", input.WorldID).Scan(&worldExists)
	if err != nil {
		return result, false, err
	}
	if !worldExists {
		return result, false, ErrInvalid
	}

	if input.PointID == "" && !direct && !slices.Contains(input.AuthorIDs, actor.DiscordID) {
		input.AuthorIDs = append([]string{actor.DiscordID}, input.AuthorIDs...)
	}
	authors, err := submissionAuthors(ctx, tx, input, current.Authors)
	if err != nil {
		return result, false, err
	}
	id := rand.Text()
	err = tx.QueryRow(ctx, `
		INSERT INTO point_submissions (id, point_id, base_revision, world_id, x, z, kind, name, description,
			authors, submitted_by, request_key)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
		ON CONFLICT (submitted_by, request_key) DO NOTHING
		RETURNING id, point_id, status
	`, id, pointID, revision, input.WorldID, *input.X, *input.Z, input.Kind, input.Name, input.Description,
		authors, actor.DiscordID, input.RequestID).Scan(&result.ID, &result.PointID, &result.Status)
	if errors.Is(err, pgx.ErrNoRows) {
		result, err = findRequest(ctx, tx, actor, input.RequestID)
		return result, false, err
	}
	if err != nil {
		return result, false, err
	}
	if err := insertSubmissionPhotos(ctx, tx, id, input, uploads); err != nil {
		return result, false, err
	}
	if direct {
		if err := publishSubmission(ctx, tx, &result, actor.DiscordID); err != nil {
			return result, false, err
		}
	}
	// A failed commit can be ambiguous if the connection closed after sending it.
	return result, true, tx.Commit(ctx)
}

func findRequest(ctx context.Context, tx pgx.Tx, actor Actor, requestKey string) (SubmissionResult, error) {
	var result SubmissionResult
	err := tx.QueryRow(ctx, `
		SELECT id, point_id, status FROM point_submissions WHERE submitted_by = $1 AND request_key = $2
	`, actor.DiscordID, requestKey).Scan(&result.ID, &result.PointID, &result.Status)
	return result, err
}

func (input SubmissionInput) validate(uploadCount int, direct bool) error {
	if input.RequestID != "" && !requestKeyPattern.MatchString(input.RequestID) ||
		input.PointID == "" && (input.Revision != 0 || len(input.KeepPhotos) != 0) ||
		input.PointID != "" && (direct || input.Revision <= 0) ||
		input.WorldID == "" || len(input.WorldID) > 30 || strings.ContainsRune(input.WorldID, 0) ||
		len(input.PointID) > 100 || strings.ContainsRune(input.PointID, 0) ||
		!validCoordinate(input.X) || !validCoordinate(input.Z) ||
		(input.Kind != "build" && input.Kind != "public_space") ||
		input.Name == "" || utf8.RuneCountInString(input.Name) > 100 ||
		utf8.RuneCountInString(input.Description) > 2000 ||
		strings.ContainsRune(input.Name, 0) || strings.ContainsRune(input.Description, 0) {
		return ErrInvalid
	}
	if uploadCount+len(input.KeepPhotos) > MaxPhotos {
		return ErrPhotos
	}
	return nil
}

func validCoordinate(coordinate *int) bool {
	return coordinate != nil && *coordinate >= math.MinInt32 && *coordinate <= math.MaxInt32
}

func submissionAuthors(ctx context.Context, tx pgx.Tx, input SubmissionInput, previous []SubmissionAuthor) ([]SubmissionAuthor, error) {
	if len(input.AuthorIDs) > MaxAuthors {
		return nil, ErrInvalidAuthors
	}
	ids := make(map[string]bool, len(input.AuthorIDs))
	for _, id := range input.AuthorIDs {
		if id == "" || len(id) > 20 || strings.Trim(id, "0123456789") != "" || ids[id] {
			return nil, ErrInvalidAuthors
		}
		ids[id] = true
	}
	authors := make([]SubmissionAuthor, 0, len(input.AuthorIDs))
	for _, author := range previous {
		if author.DiscordID == "" {
			authors = append(authors, author)
		} else {
			delete(ids, author.DiscordID)
		}
	}
	if len(ids) != 0 && !input.Consent {
		return nil, ErrConsent
	}
	rows, err := tx.Query(ctx, `
		SELECT COALESCE(p.minecraft_username, '@' || a.username), a.discord_user_id, a.username
		FROM unnest($1::text[]) WITH ORDINALITY AS picked(discord_user_id, position)
		JOIN discord_accounts a USING (discord_user_id)
		LEFT JOIN player_profiles p USING (discord_user_id)
		ORDER BY picked.position
	`, input.AuthorIDs)
	if err != nil {
		return nil, err
	}
	authorRows, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (SubmissionAuthor, error) {
		var author SubmissionAuthor
		err := row.Scan(&author.Name, &author.DiscordID, &author.DiscordUsername)
		return author, err
	})
	if err != nil {
		return nil, err
	}
	authors = append(authors, authorRows...)
	if len(authorRows) != len(input.AuthorIDs) || (input.Kind == "build" && len(authors) == 0) {
		return nil, ErrInvalidAuthors
	}
	return authors, nil
}

func insertSubmissionPhotos(ctx context.Context, tx pgx.Tx, id string, input SubmissionInput, uploads []Upload) error {
	if len(input.KeepPhotos) != 0 {
		kept := make(map[int]bool, len(input.KeepPhotos))
		positions := make([]int32, len(input.KeepPhotos))
		for i, position := range input.KeepPhotos {
			if position < 0 || position > math.MaxInt32 || kept[position] {
				return ErrPhotos
			}
			kept[position] = true
			positions[i] = int32(position)
		}
		tag, err := tx.Exec(ctx, `
			INSERT INTO point_submission_photos (submission_id, position, url, alt, caption, asset_id)
			SELECT $1, picked.number - 1, f.url, f.alt, f.caption, f.asset_id
			FROM unnest($3::integer[]) WITH ORDINALITY AS picked(position, number)
			JOIN point_photos f ON f.point_id = $2 AND f.position = picked.position
		`, id, input.PointID, positions)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != int64(len(positions)) {
			return ErrPhotos
		}
	}
	for i, photo := range uploads {
		position := len(input.KeepPhotos) + i
		if _, err := tx.Exec(ctx, "INSERT INTO point_photo_assets (id, mime_type) VALUES ($1, $2)", photo.ID, photo.MIME); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `
			INSERT INTO point_submission_photos (submission_id, position, url, alt, caption, asset_id)
			VALUES ($1, $2, $3, $4, '', $5)
		`, id, position, PhotoURLPrefix+photo.ID, fmt.Sprintf("%s, фото %d", input.Name, position+1), photo.ID)
		if err != nil {
			return err
		}
	}
	return nil
}
