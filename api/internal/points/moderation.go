package points

import (
	"context"
	"crypto/rand"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type SubmissionSummary struct {
	SubmissionResult
	WorldID     string    `json:"worldId"`
	Name        string    `json:"name"`
	SubmittedBy string    `json:"submittedBy"`
	SubmittedAt time.Time `json:"submittedAt"`
	IsEdit      bool      `json:"isEdit"`
}

type SubmissionDetail struct {
	SubmissionResult
	PlaceSnapshot
	SubmittedBy     string    `json:"submittedBy"`
	SubmittedAt     time.Time `json:"submittedAt"`
	IsEdit          bool      `json:"isEdit"`
	RejectionReason string    `json:"rejectionReason"`
}

func ListSubmissions(ctx context.Context, db *pgxpool.Pool, actor Actor, queue bool) ([]SubmissionSummary, error) {
	query := `SELECT s.id, s.point_id, s.status, s.world_id, s.name, a.username, s.submitted_at, s.base_revision IS NOT NULL
		FROM point_submissions s JOIN discord_accounts a ON a.discord_user_id = s.submitted_by`
	var args []any
	if queue {
		query += " WHERE s.status = 'pending' ORDER BY s.submitted_at, s.id LIMIT 50"
	} else {
		query += " WHERE s.submitted_by = $1 ORDER BY s.submitted_at DESC, s.id LIMIT 50"
		args = append(args, actor.DiscordID)
	}
	rows, err := db.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	return pgx.AppendRows([]SubmissionSummary{}, rows, func(row pgx.CollectableRow) (SubmissionSummary, error) {
		var s SubmissionSummary
		err := row.Scan(&s.ID, &s.PointID, &s.Status, &s.WorldID, &s.Name, &s.SubmittedBy, &s.SubmittedAt, &s.IsEdit)
		return s, err
	})
}

func ReadSubmission(ctx context.Context, db *pgxpool.Pool, actor Actor, id string) (SubmissionDetail, error) {
	var s SubmissionDetail
	err := db.QueryRow(ctx, `
		SELECT s.id, s.point_id, s.status, s.world_id, s.x, s.z, s.kind, s.name, s.description, s.authors,
			a.username, s.submitted_at, s.base_revision IS NOT NULL, s.rejection_reason,
			COALESCE((
				SELECT jsonb_agg(jsonb_build_object(
					'url', CASE WHEN f.asset_id IS NULL THEN f.url ELSE
						'/api/v1/point-submissions/' || s.id || '/photos/' || f.position END,
					'alt', f.alt, 'caption', f.caption, 'position', f.position
				) ORDER BY f.position)
				FROM point_submission_photos f WHERE f.submission_id = s.id
			), '[]'::jsonb)
		FROM point_submissions s JOIN discord_accounts a ON a.discord_user_id = s.submitted_by
		WHERE s.id = $1 AND ($2 OR s.submitted_by = $3)
	`, id, actor.IsAdmin, actor.DiscordID).Scan(
		&s.ID, &s.PointID, &s.Status, &s.WorldID, &s.X, &s.Z, &s.Kind, &s.Name, &s.Description, &s.Authors,
		&s.SubmittedBy, &s.SubmittedAt, &s.IsEdit, &s.RejectionReason, &s.Photos,
	)
	return s, err
}

func DecideSubmission(ctx context.Context, db *pgxpool.Pool, id, moderatorID, decision, reason string) (result SubmissionResult, err error) {
	reason = strings.TrimSpace(reason)
	if (decision != "approve" && decision != "reject") ||
		(decision == "approve" && reason != "") || utf8.RuneCountInString(reason) > 500 ||
		strings.ContainsRune(reason, 0) {
		return result, ErrInvalid
	}
	tx, err := db.Begin(ctx)
	if err != nil {
		return result, err
	}
	defer tx.Rollback(context.Background())
	err = tx.QueryRow(ctx, "SELECT id, point_id, status FROM point_submissions WHERE id = $1 FOR UPDATE", id).
		Scan(&result.ID, &result.PointID, &result.Status)
	if err != nil {
		return result, err
	}
	if result.Status != "pending" {
		if (decision == "approve" && result.Status == "approved") ||
			(decision == "reject" && result.Status == "rejected") {
			return result, nil
		}
		return result, ErrDecided
	}
	if decision == "approve" {
		err = publishSubmission(ctx, tx, &result, moderatorID)
	} else {
		result.Status = "rejected"
		_, err = tx.Exec(ctx, `
			UPDATE point_submissions SET status = 'rejected', reviewed_by = $2, reviewed_at = now(), rejection_reason = $3
			WHERE id = $1
		`, id, moderatorID, reason)
	}
	if err != nil {
		return result, err
	}
	return result, tx.Commit(ctx)
}

func publishSubmission(ctx context.Context, tx pgx.Tx, result *SubmissionResult, moderatorID string) error {
	if result.PointID == nil {
		id := strings.ToLower(rand.Text())
		_, err := tx.Exec(ctx, `
			INSERT INTO points (id, world_id, x, z, kind, name, description, published_at)
			SELECT $2, s.world_id, s.x, s.z, s.kind, s.name, s.description, now()
			FROM point_submissions s WHERE s.id = $1
		`, result.ID, id)
		if err != nil {
			return err
		}
		result.PointID = &id
	} else {
		tag, err := tx.Exec(ctx, `
			UPDATE points p SET world_id = s.world_id, x = s.x, z = s.z, kind = s.kind, name = s.name,
				description = s.description, revision = p.revision + 1
			FROM point_submissions s WHERE s.id = $1 AND s.point_id = p.id AND s.base_revision = p.revision
				AND p.published_at IS NOT NULL
		`, result.ID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrStale
		}
	}

	if _, err := tx.Exec(ctx, "DELETE FROM point_authors WHERE point_id = $1", *result.PointID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO point_authors (point_id, position, display_name, discord_user_id)
		SELECT $2, a.position - 1, a.author->>'name', a.author->>'discordId'
		FROM point_submissions s CROSS JOIN LATERAL jsonb_array_elements(s.authors) WITH ORDINALITY AS a(author, position)
		WHERE s.id = $1
	`, result.ID, *result.PointID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "DELETE FROM point_photos WHERE point_id = $1", *result.PointID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO point_photos (point_id, position, url, alt, caption, asset_id)
		SELECT $2, position, url, alt, caption, asset_id FROM point_submission_photos WHERE submission_id = $1
	`, result.ID, *result.PointID); err != nil {
		return err
	}

	result.Status = "approved"
	_, err := tx.Exec(ctx, `
		UPDATE point_submissions SET point_id = $2, status = 'approved', reviewed_by = $3, reviewed_at = now()
		WHERE id = $1
	`, result.ID, *result.PointID, moderatorID)
	return err
}
