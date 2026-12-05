package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"peperate/internal/maps"
	"peperate/internal/points"
)

const (
	reviewPointID = "demo-mp1-workshop"
	reviewCard    = pointListPath + "/" + reviewPointID
	reviewPoint   = "/api/v1/points/" + reviewPointID
	reviewSave    = reviewPoint + "/reviews"
	reviewOwn     = reviewPoint + "/my-review"
)

type reviewTest struct {
	profileTest
	admin, player, noRole *http.Cookie
}

func newReviewTest(t *testing.T, beforeMigrations func(*pgxpool.Pool)) reviewTest {
	t.Helper()
	fixture := newProfileTestWithSetup(t, beforeMigrations)
	if beforeMigrations == nil {
		seedReviewPoints(t, fixture.db)
	}
	t.Setenv("DISCORD_ADMIN_USER_IDS", "501")
	fixture.handler = New(fixture.db, maps.NewImports(fixture.db))
	fixture.account("501", "review.moderator", "absent")
	fixture.account("502", "original.author", "confirmed")
	fixture.account("503", "new.reader", "absent")
	_, err := fixture.db.Exec(t.Context(), `INSERT INTO player_profiles(discord_user_id, minecraft_username) VALUES ('502', 'First_Builder')`)
	if err != nil {
		t.Fatal(err)
	}
	return reviewTest{fixture, fixture.session("501"), fixture.session("502"), fixture.session("503")}
}

func seedReviewPoints(t *testing.T, db *pgxpool.Pool) {
	t.Helper()
	sql, err := os.ReadFile(filepath.Join("..", "points", "demo.sql"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(t.Context(), string(sql)); err != nil {
		t.Fatal(err)
	}
}

func reviewPayload(key int, rating int, body string) string {
	encoded, _ := json.Marshal(points.ReviewInput{RequestID: fmt.Sprintf("35443e89-a0a5-4afe-a575-%012x", key), Rating: rating, Body: body})
	return string(encoded)
}

func (test reviewTest) post(payload string, cookie *http.Cookie) *httptest.ResponseRecorder {
	return test.request(http.MethodPost, reviewSave, profileTestOrigin, payload, cookie)
}

func (test reviewTest) action(review *points.ManagedReview, action string, revision int, cookie *http.Cookie) *httptest.ResponseRecorder {
	path := fmt.Sprintf("%s/%d/%s", adminReviewPath, review.ID, action)
	return test.request(http.MethodPost, path, profileTestOrigin, fmt.Sprintf(`{"revision":%d}`, revision), cookie)
}

func readReview(t *testing.T, response *httptest.ResponseRecorder) *points.ManagedReview {
	t.Helper()
	review := readTestJSON[reviewResponse](t, response).Review
	if review == nil {
		t.Fatal("nil managed review")
	}
	return review
}

func readPublicReviews(t *testing.T, response *httptest.ResponseRecorder, count int, average float64) []points.Review {
	t.Helper()
	point := readTestJSON[struct{ Point points.Detail }](t, response).Point
	if point.Rating.Count != count || len(point.Reviews) != count ||
		(count == 0 && point.Rating.Average != nil) ||
		(count > 0 && (point.Rating.Average == nil || *point.Rating.Average != average)) {
		t.Fatalf("unexpected public rating/reviews: %+v / %+v", point.Rating, point.Reviews)
	}
	return point.Reviews
}

func TestReviewRolesAndModeration(t *testing.T) {
	test := newReviewTest(t, nil)
	get := func(path string, cookie *http.Cookie) *httptest.ResponseRecorder {
		return test.request(http.MethodGet, path, "", "", cookie)
	}
	assertStatus(t, get(reviewOwn, nil), http.StatusUnauthorized)
	if mine := readTestJSON[reviewResponse](t, get(reviewOwn, test.noRole)); mine.Review != nil {
		t.Fatalf("unexpected review for account: %+v", mine.Review)
	}
	assertStatus(t, get("/api/v1/points/missing/my-review", test.noRole), http.StatusNotFound)
	assertStatus(t, get(adminReviewPath, nil), http.StatusUnauthorized)
	assertStatus(t, get(adminReviewPath, test.player), http.StatusForbidden)
	assertStatus(t, test.request(http.MethodPost, reviewSave, "https://elsewhere.test", reviewPayload(1, 2, ""), nil), http.StatusForbidden)
	assertStatus(t, test.request(http.MethodPost, "/api/v1/points/missing/reviews", profileTestOrigin, reviewPayload(1, 2, ""), nil), http.StatusNotFound)
	for _, invalid := range []string{
		reviewPayload(1, 0, ""), reviewPayload(1, 6, ""), reviewPayload(1, 2, strings.Repeat("🍃", 2001)),
		reviewPayload(1, 2, "before\x00after"), strings.Replace(reviewPayload(1, 2, ""), `"rating":2`, `"rating":2.5`, 1),
		`{"rating":4,"requestId":"not-a-uuid"}`, reviewPayload(1, 2, "") + `{}`,
		`{"rating":4,"requestId":"35443e89-a0a5-4afe-a575-000000000001","status":"published"}`,
	} {
		assertStatus(t, test.post(invalid, nil), http.StatusBadRequest)
	}
	assertStatus(t, test.post(reviewPayload(1, 2, strings.Repeat("x", 33<<10)), nil), http.StatusRequestEntityTooLarge)

	guestStars := readReview(t, test.post(reviewPayload(1, 2, ""), nil))
	guestText := readReview(t, test.post(reviewPayload(2, 5, "  Тихое место  "), nil))
	memberStars := readReview(t, test.post(reviewPayload(3, 3, ""), test.noRole))
	readPublicReviews(t, get(reviewCard, nil), 0, 0)
	if guestStars.Body != nil || guestStars.AuthorName != nil || guestText.Body == nil || *guestText.Body != "Тихое место" ||
		memberStars.AuthorName == nil || *memberStars.AuthorName != "new.reader" {
		t.Fatalf("unexpected queued reviews: %+v / %+v / %+v", guestStars, guestText, memberStars)
	}
	queue := readTestJSON[reviewQueueResponse](t, get(adminReviewPath, test.admin))
	if len(queue.Reviews) != 3 || queue.NextAfter != nil {
		t.Fatalf("unexpected queue: %+v", queue)
	}
	for _, review := range queue.Reviews {
		if review.Status != "pending" || review.Revision != 1 || review.Published != nil || review.PointID != reviewPointID ||
			review.World != "mp1" || review.PointName == "" || review.UpdatedAt.IsZero() {
			t.Fatalf("unexpected pending item: %+v", review)
		}
	}
	assertStatus(t, test.action(guestStars, "approve", 1, nil), http.StatusUnauthorized)
	assertStatus(t, test.action(guestStars, "approve", 1, test.player), http.StatusForbidden)

	// The same approval can arrive in two independent requests without adding an extra public vote.
	responses := make(chan *httptest.ResponseRecorder, 2)
	start := make(chan struct{})
	for range 2 {
		go func() {
			<-start
			responses <- test.action(guestStars, "approve", 1, test.admin)
		}()
	}
	close(start)
	for range 2 {
		approved := readReview(t, <-responses)
		if approved.ID != guestStars.ID || approved.Status != "published" || approved.Published == nil ||
			approved.Published.Rating != 2 || approved.Published.Body != nil || approved.Revision != 1 {
			t.Fatalf("unexpected approval: %+v", approved)
		}
	}
	assertStatus(t, test.action(guestStars, "reject", 1, test.admin), http.StatusConflict)
	for range 2 {
		rejected := readReview(t, test.action(guestText, "reject", 1, test.admin))
		if rejected.Status != "rejected" || rejected.Published != nil {
			t.Fatalf("unexpected rejection: %+v", rejected)
		}
	}
	assertStatus(t, test.action(guestText, "approve", 1, test.admin), http.StatusConflict)
	readPublicReviews(t, get(reviewCard, nil), 1, 2)
	guestReplay := readReview(t, test.post(reviewPayload(1, 2, ""), nil))
	if guestReplay.ID != guestStars.ID || guestReplay.Status != "published" {
		t.Fatalf("unexpected guest replay: %+v", guestReplay)
	}

	memberText := readReview(t, test.post(reviewPayload(4, 4, "Очень уютно"), test.noRole))
	if memberText.ID != memberStars.ID || memberText.Status != "pending" || memberText.Revision != 2 || memberText.Published != nil {
		t.Fatalf("updated moderation candidate: %+v", memberText)
	}
	assertStatus(t, test.action(memberText, "approve", 1, test.admin), http.StatusConflict)
	assertStatus(t, test.post(reviewPayload(4, 4, "Иной текст"), test.noRole), http.StatusConflict)
	memberReplay := readReview(t, test.post(reviewPayload(3, 3, ""), test.noRole))
	if memberReplay.ID != memberText.ID || memberReplay.Revision != 2 || memberReplay.Rating != 4 {
		t.Fatalf("old request reverted the newer pending review: %+v", memberReplay)
	}
	readReview(t, test.action(memberText, "approve", 2, test.admin))
	readPublicReviews(t, get(reviewCard, nil), 2, 3)
	if mine := readReview(t, get(reviewOwn, test.noRole)); mine.ID != memberText.ID || mine.Status != "published" || mine.Published == nil {
		t.Fatalf("unexpected own version: %+v", mine)
	}

	playerStars := readReview(t, test.post(reviewPayload(4, 5, ""), test.player)) // Same UUID can be used by a different account.
	if playerStars.ID == memberStars.ID || playerStars.Status != "published" || playerStars.Published == nil ||
		playerStars.AuthorName == nil || *playerStars.AuthorName != "First_Builder" || playerStars.Body != nil {
		t.Fatalf("unexpected player review: %+v", playerStars)
	}
	const shown = "Подробный отзыв игрока"
	playerText := readReview(t, test.post(reviewPayload(5, 3, shown), test.player))
	if playerText.ID != playerStars.ID || playerText.Revision != 2 || playerText.Status != "published" ||
		playerText.Published == nil || playerText.Published.Body == nil || *playerText.Published.Body != shown {
		t.Fatalf("unexpected player edit: %+v", playerText)
	}
	playerReplay := readReview(t, test.post(reviewPayload(5, 3, shown), test.player))
	if playerReplay.ID != playerText.ID || playerReplay.Revision != playerText.Revision || !playerReplay.UpdatedAt.Equal(playerText.UpdatedAt) {
		t.Fatalf("replayed player edit wrote a new revision: %+v", playerReplay)
	}
	publicID := readPublicReviews(t, get(reviewCard, nil), 3, 3)[0].ID

	test.account("502", "original.author", "absent")
	pending := readReview(t, test.post(reviewPayload(6, 5, "На модерации"), test.player))
	if pending.ID != playerStars.ID || pending.Revision != 3 || pending.Status != "pending" ||
		pending.Published == nil || pending.Published.Rating != 3 || pending.Published.Body == nil || *pending.Published.Body != shown {
		t.Fatalf("older published review was lost during edit: %+v", pending)
	}
	public := readPublicReviews(t, get(reviewCard, nil), 3, 3)[0]
	if public.ID != publicID || public.Text == nil || *public.Text != shown {
		t.Fatalf("pending edit changed public view: %+v", public)
	}
	rejected := readReview(t, test.action(pending, "reject", 3, test.admin))
	if rejected.Published == nil || rejected.Status != "rejected" {
		t.Fatalf("reject removed the older public version: %+v", rejected)
	}
	readPublicReviews(t, get(reviewCard, nil), 3, 3)
	pending = readReview(t, test.post(reviewPayload(7, 5, "Одобренная правка"), test.player))
	readReview(t, test.action(pending, "approve", pending.Revision, test.admin))
	public = readPublicReviews(t, get(reviewCard, nil), 3, 11.0/3)[0]
	if public.ID != publicID || public.Text == nil || *public.Text != "Одобренная правка" {
		t.Fatalf("approval failed to update stable public review: %+v", public)
	}
	queue = readTestJSON[reviewQueueResponse](t, get(adminReviewPath, test.admin))
	if queue.Reviews == nil || len(queue.Reviews) != 0 || queue.NextAfter != nil {
		t.Fatalf("queue should have no pending reviews: %+v", queue)
	}
}

func TestReviewGuestRateLimit(t *testing.T) {
	test := newReviewTest(t, nil)
	t.Setenv("DISCORD_CLIENT_ID", "")
	test.handler = New(test.db, maps.NewImports(test.db))
	post := func(key int, addr string, requireSession bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, profileTestOrigin+reviewSave, strings.NewReader(reviewPayload(key, 1, "")))
		r.RemoteAddr = addr
		r.Header.Set("Origin", profileTestOrigin)
		r.Header.Set("X-Forwarded-For", fmt.Sprintf("198.51.100.%d", key))
		if requireSession {
			r.Header.Set("X-PepeRate-Require-Session", "true")
		}
		w := httptest.NewRecorder()
		test.handler.ServeHTTP(w, r)
		return w
	}
	assertStatus(t, post(100, "192.0.2.1:1000", true), http.StatusUnauthorized)
	for key := 1; key <= 4; key++ {
		assertStatus(t, post(key, "[2001:db8:31:5::1]:1000", false), http.StatusOK)
	}
	responses := make(chan *httptest.ResponseRecorder, 2)
	start := make(chan struct{})
	for _, key := range []int{5, 6} {
		go func() {
			<-start
			responses <- post(key, "[2001:db8:31:5::2]:2000", false)
		}()
	}
	close(start)
	first, second := <-responses, <-responses
	if first.Code == http.StatusTooManyRequests {
		first, second = second, first
	}
	assertStatus(t, first, http.StatusOK)
	assertStatus(t, second, http.StatusTooManyRequests)
	if delay, err := strconv.Atoi(second.Header().Get("Retry-After")); err != nil || delay < 1 || delay > 600 {
		t.Fatalf("unexpected Retry-After: %q", second.Header().Get("Retry-After"))
	}
	assertStatus(t, post(4, "[2001:db8:31:5::3]:3000", false), http.StatusOK)
	assertStatus(t, post(7, "192.0.2.2:3000", false), http.StatusOK)

	// Fill the remaining site allowance without making the test loop over network requests.
	if _, err := test.db.Exec(t.Context(), `INSERT INTO guest_review_rate (source)
		SELECT '198.51.100.1'::inet FROM generate_series(1,54)`); err != nil {
		t.Fatal(err)
	}
	assertStatus(t, post(8, "192.0.2.3:3000", false), http.StatusTooManyRequests)
	if _, err := test.db.Exec(t.Context(), `UPDATE guest_review_rate SET created_at=now()-interval '10 minutes'`); err != nil {
		t.Fatal(err)
	}
	assertStatus(t, post(8, "192.0.2.3:3000", false), http.StatusOK)
	var tracked int
	if err := test.db.QueryRow(t.Context(), `SELECT count(*) FROM guest_review_rate`).Scan(&tracked); err != nil || tracked != 1 {
		t.Fatalf("expected old rate data to expire: tracked=%d error=%v", tracked, err)
	}
}

func TestReviewQueueCursor(t *testing.T) {
	test := newReviewTest(t, nil)
	if _, err := test.db.Exec(t.Context(), `INSERT INTO review_submissions (point_id, rating, status)
		SELECT $1, 1, 'pending' FROM generate_series(1,51)`, reviewPointID); err != nil {
		t.Fatal(err)
	}
	get := func(query string) *httptest.ResponseRecorder {
		return test.request(http.MethodGet, adminReviewPath+query, "", "", test.admin)
	}
	assertStatus(t, get("?after=-1"), http.StatusBadRequest)
	first := readTestJSON[reviewQueueResponse](t, get(""))
	if len(first.Reviews) != 50 || first.NextAfter == nil || *first.NextAfter != first.Reviews[49].ID {
		t.Fatalf("unexpected first page: %d reviews, next=%v", len(first.Reviews), first.NextAfter)
	}
	second := readTestJSON[reviewQueueResponse](t, get(fmt.Sprintf("?after=%d", *first.NextAfter)))
	if len(second.Reviews) != 1 || second.NextAfter != nil || second.Reviews[0].ID <= *first.NextAfter {
		t.Fatalf("unexpected next page: %+v", second)
	}
}

func TestReviewMigrationPreservesLegacyPublicIDs(t *testing.T) {
	test := newReviewTest(t, func(db *pgxpool.Pool) {
		ctx := t.Context()
		if _, err := db.Exec(ctx, `CREATE TABLE schema_migrations (name text PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
			t.Fatal(err)
		}
		migrations := filepath.Join("..", "database", "migrations")
		files, err := os.ReadDir(migrations)
		if err != nil {
			t.Fatal(err)
		}
		for _, file := range files {
			name := file.Name()
			if name >= "0007_" {
				break
			}
			sql, err := os.ReadFile(filepath.Join(migrations, name))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec(ctx, string(sql)); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec(ctx, `INSERT INTO schema_migrations (name) VALUES ($1)`, name); err != nil {
				t.Fatal(err)
			}
		}
		seedReviewPoints(t, db)
		if _, err := db.Exec(ctx, `INSERT INTO point_reviews (id, point_id, rating, author_label, body, published_at)
			VALUES ('review-1', $1, 1, 'Old reviewer', 'Old review', now()-interval '1 day')`, reviewPointID); err != nil {
			t.Fatal(err)
		}
	})
	get := func(path string) *httptest.ResponseRecorder { return test.request(http.MethodGet, path, "", "", nil) }
	readPublicReviews(t, get(pointListPath+"/demo-mp1-fountain"), 3, 14.0/3)
	readPublicReviews(t, get(reviewCard), 1, 1)
	review := readReview(t, test.post(reviewPayload(1, 3, "A new review"), test.player))
	if review.ID != 1 || review.Status != "published" {
		t.Fatalf("failed to publish first managed review alongside legacy data: %+v", review)
	}
	saved := readPublicReviews(t, get(reviewCard), 2, 2)
	if saved[0].ID == saved[1].ID || saved[1].ID != "review-1" || saved[1].Text == nil || *saved[1].Text != "Old review" {
		t.Fatalf("publishing failed to preserve existing public review: %+v", saved)
	}
}
