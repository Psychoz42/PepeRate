package points

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	reviewPending   = "pending"
	reviewPublished = "published"
	reviewRejected  = "rejected"
	reviewQueueSize = 50
	reviewLockGroup = 317908747
	guestWindow     = 10 * time.Minute
	guestPerSource  = 5
	guestTotalLimit = 60
)

var (
	ErrInvalidReview          = errors.New("invalid_review")
	ErrReviewRequestConflict  = errors.New("review_request_conflict")
	ErrReviewRevisionConflict = errors.New("review_revision_conflict")
	reviewRequestIDPattern    = regexp.MustCompile(`^[0-9A-Fa-f]{8}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{12}$`)
)

type ReviewRateLimitError struct {
	RetryAfter int
}

func (*ReviewRateLimitError) Error() string { return "guest_review_rate_limited" }

type ReviewInput struct {
	Rating    int    `json:"rating"`
	Body      string `json:"body"`
	RequestID string `json:"requestId"`
}

type ReviewActor struct {
	DiscordID string
	IsPlayer  bool
}

type ReviewContent struct {
	Rating int     `json:"rating"`
	Body   *string `json:"body"`
}

type ManagedReview struct {
	ID         int64   `json:"id"`
	Revision   int     `json:"revision"`
	PointID    string  `json:"pointId"`
	PointName  string  `json:"pointName"`
	World      string  `json:"world"`
	AuthorName *string `json:"authorName"`
	ReviewContent
	Status    string         `json:"status"`
	UpdatedAt time.Time      `json:"updatedAt"`
	Published *ReviewContent `json:"published"`
}

const managedReviewSelect = `SELECT s.id, s.revision, s.point_id, p.name, p.world_id,
	COALESCE(pr.minecraft_username, a.username), s.rating, s.body, s.status, s.updated_at,
	v.rating, v.body
	FROM review_submissions s
	JOIN points p ON p.id = s.point_id AND p.published_at IS NOT NULL
	LEFT JOIN discord_accounts a USING (discord_user_id)
	LEFT JOIN player_profiles pr USING (discord_user_id)
	LEFT JOIN point_reviews v ON v.submission_id = s.id AND v.published_at IS NOT NULL`

func scanManagedReview(row pgx.Row) (ManagedReview, error) {
	var review ManagedReview
	var publishedRating *int
	var publishedBody *string
	err := row.Scan(&review.ID, &review.Revision, &review.PointID, &review.PointName, &review.World,
		&review.AuthorName, &review.Rating, &review.Body, &review.Status, &review.UpdatedAt,
		&publishedRating, &publishedBody)
	if publishedRating != nil {
		review.Published = &ReviewContent{Rating: *publishedRating, Body: publishedBody}
	}
	return review, err
}

func ReadOwnReview(ctx context.Context, db *pgxpool.Pool, pointID, discordID string) (*ManagedReview, error) {
	if strings.ContainsRune(pointID, 0) {
		return nil, pgx.ErrNoRows
	}
	review, err := scanManagedReview(db.QueryRow(ctx, managedReviewSelect+` WHERE s.point_id=$1 AND s.discord_user_id=$2`, pointID, discordID))
	if errors.Is(err, pgx.ErrNoRows) {
		var exists bool
		err := db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM points WHERE id=$1 AND published_at IS NOT NULL)`, pointID).Scan(&exists)
		if err == nil && !exists {
			err = pgx.ErrNoRows
		}
		return nil, err
	}
	return &review, err
}

func ListReviewQueue(ctx context.Context, db *pgxpool.Pool, after int64) ([]ManagedReview, *int64, error) {
	rows, err := db.Query(ctx, managedReviewSelect+` WHERE s.status='pending' AND s.id>$1 ORDER BY s.id LIMIT $2`,
		after, reviewQueueSize+1)
	if err != nil {
		return nil, nil, err
	}
	reviews, err := pgx.AppendRows(make([]ManagedReview, 0, reviewQueueSize), rows, func(row pgx.CollectableRow) (ManagedReview, error) {
		return scanManagedReview(row)
	})
	if len(reviews) > reviewQueueSize {
		nextAfter := reviews[reviewQueueSize-1].ID
		return reviews[:reviewQueueSize], &nextAfter, err
	}
	return reviews, nil, err
}

func SaveReview(ctx context.Context, db *pgxpool.Pool, pointID string, actor ReviewActor, source netip.Prefix, input ReviewInput) (ManagedReview, error) {
	var review ManagedReview
	input.Body = strings.TrimSpace(input.Body)
	var requestID pgtype.UUID
	if input.Rating < 1 || input.Rating > 5 || utf8.RuneCountInString(input.Body) > 2000 ||
		strings.ContainsRune(input.Body, 0) || !reviewRequestIDPattern.MatchString(input.RequestID) || requestID.Scan(input.RequestID) != nil {
		return review, ErrInvalidReview
	}
	if strings.ContainsRune(pointID, 0) {
		return review, pgx.ErrNoRows
	}
	// Rating is one ASCII digit, so each point, rating and text combination has a distinct input to the hash.
	fingerprint := sha256.Sum256([]byte(pointID + "\x00" + strconv.Itoa(input.Rating) + input.Body))
	actorKey := actor.DiscordID
	if actorKey == "" {
		actorKey = "guest"
	}
	status := reviewPending
	if actor.DiscordID != "" && actor.IsPlayer {
		status = reviewPublished
	}
	tx, err := db.Begin(ctx)
	if err != nil {
		return review, err
	}
	defer tx.Rollback(context.Background())

	// Keep saves by the same actor in order. All guests share a lock so the site-wide limit is atomic.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1, hashtext($2))`, reviewLockGroup, actorKey); err != nil {
		return review, err
	}
	var id int64
	var savedHash []byte
	err = tx.QueryRow(ctx, `SELECT submission_id, payload_hash FROM review_save_requests WHERE actor_key=$1 AND request_id=$2`,
		actorKey, requestID).Scan(&id, &savedHash)
	switch {
	case err == nil:
		if !bytes.Equal(savedHash, fingerprint[:]) {
			return review, ErrReviewRequestConflict
		}
		return scanManagedReview(tx.QueryRow(ctx, managedReviewSelect+` WHERE s.id=$1`, id))
	case !errors.Is(err, pgx.ErrNoRows):
		return review, err
	}

	if err := tx.QueryRow(ctx, `SELECT id FROM points WHERE id=$1 AND published_at IS NOT NULL FOR SHARE`, pointID).Scan(&pointID); err != nil {
		return review, err
	}
	if actor.DiscordID == "" {
		if err := reserveGuestReview(ctx, tx, source); err != nil {
			return review, err
		}
	}
	err = tx.QueryRow(ctx, `INSERT INTO review_submissions (point_id, discord_user_id, rating, body, status)
		VALUES ($1, NULLIF($2, ''), $3, NULLIF($4, ''), $5)
		ON CONFLICT (point_id, discord_user_id) DO UPDATE SET
			rating=excluded.rating, body=excluded.body, status=excluded.status,
			revision=review_submissions.revision+1, updated_at=clock_timestamp()
		RETURNING id`, pointID, actor.DiscordID, input.Rating, input.Body, status).Scan(&id)
	if err != nil {
		return review, err
	}
	if status == reviewPublished {
		if err := publishReview(ctx, tx, id); err != nil {
			return review, err
		}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO review_save_requests (actor_key, request_id, payload_hash, submission_id)
		VALUES ($1, $2, $3, $4)`, actorKey, requestID, fingerprint[:], id); err != nil {
		return review, err
	}
	return finishReview(ctx, tx, id)
}

func reserveGuestReview(ctx context.Context, tx pgx.Tx, source netip.Prefix) error {
	const expiry = `now() - $1 * interval '1 second'`
	if _, err := tx.Exec(ctx, `DELETE FROM guest_review_rate WHERE created_at <= `+expiry, guestWindow.Seconds()); err != nil {
		return err
	}
	var total, fromSource int
	var totalWait, sourceWait *int
	const retrySeconds = `EXTRACT(EPOCH FROM (created_at - (` + expiry + `)))`
	err := tx.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE source=$2),
		ceil(min(`+retrySeconds+`))::int, ceil(min(`+retrySeconds+`) FILTER (WHERE source=$2))::int
		FROM guest_review_rate`, guestWindow.Seconds(), source).Scan(&total, &fromSource, &totalWait, &sourceWait)
	if err != nil {
		return err
	}
	wait := 0
	if total >= guestTotalLimit {
		wait = *totalWait
	}
	if fromSource >= guestPerSource {
		wait = max(wait, *sourceWait)
	}
	if wait > 0 {
		return &ReviewRateLimitError{RetryAfter: wait}
	}
	_, err = tx.Exec(ctx, `INSERT INTO guest_review_rate (source) VALUES ($1)`, source)
	return err
}

func DecideReview(ctx context.Context, db *pgxpool.Pool, id int64, revision int, approve bool) (ManagedReview, error) {
	var review ManagedReview
	tx, err := db.Begin(ctx)
	if err != nil {
		return review, err
	}
	defer tx.Rollback(context.Background())
	var currentStatus string
	var currentRevision int
	err = tx.QueryRow(ctx, `SELECT s.status, s.revision FROM review_submissions s
		JOIN points p ON p.id=s.point_id AND p.published_at IS NOT NULL WHERE s.id=$1 FOR UPDATE OF s`, id).Scan(&currentStatus, &currentRevision)
	if err != nil {
		return review, err
	}
	status := reviewRejected
	if approve {
		status = reviewPublished
	}
	if revision != currentRevision || (currentStatus != reviewPending && currentStatus != status) {
		return review, ErrReviewRevisionConflict
	}
	if currentStatus == status {
		return scanManagedReview(tx.QueryRow(ctx, managedReviewSelect+` WHERE s.id=$1`, id))
	}
	if _, err := tx.Exec(ctx, `UPDATE review_submissions SET status=$2, updated_at=clock_timestamp() WHERE id=$1`, id, status); err != nil {
		return review, err
	}
	if approve {
		if err := publishReview(ctx, tx, id); err != nil {
			return review, err
		}
	}
	return finishReview(ctx, tx, id)
}

func publishReview(ctx context.Context, tx pgx.Tx, id int64) error {
	_, err := tx.Exec(ctx, `INSERT INTO point_reviews (id, point_id, rating, author_label, body, published_at, submission_id)
		SELECT gen_random_uuid()::text, s.point_id, s.rating, COALESCE(pr.minecraft_username, a.username), s.body, clock_timestamp(), s.id
		FROM review_submissions s
		LEFT JOIN discord_accounts a USING (discord_user_id)
		LEFT JOIN player_profiles pr USING (discord_user_id)
		WHERE s.id=$1
		ON CONFLICT (submission_id) DO UPDATE SET rating=excluded.rating, author_label=excluded.author_label,
			body=excluded.body, published_at=excluded.published_at`, id)
	return err
}

func finishReview(ctx context.Context, tx pgx.Tx, id int64) (ManagedReview, error) {
	review, err := scanManagedReview(tx.QueryRow(ctx, managedReviewSelect+` WHERE s.id=$1`, id))
	if err != nil {
		return review, err
	}
	return review, tx.Commit(ctx)
}
