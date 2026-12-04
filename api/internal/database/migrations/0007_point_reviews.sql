CREATE TABLE review_submissions (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    point_id text NOT NULL REFERENCES points(id) ON DELETE CASCADE,
    discord_user_id text REFERENCES discord_accounts(discord_user_id),
    rating smallint NOT NULL CHECK (rating BETWEEN 1 AND 5),
    body text CHECK (char_length(body) <= 2000),
    status text NOT NULL CHECK (status IN ('pending', 'published', 'rejected')),
    revision integer NOT NULL DEFAULT 1 CHECK (revision > 0),
    updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    UNIQUE (point_id, discord_user_id)
);

CREATE INDEX review_submissions_queue ON review_submissions (id) WHERE status = 'pending';

ALTER TABLE point_reviews ADD COLUMN submission_id bigint UNIQUE
    REFERENCES review_submissions(id) ON DELETE CASCADE;

CREATE TABLE review_save_requests (
    actor_key text NOT NULL,
    request_id uuid NOT NULL,
    payload_hash bytea NOT NULL CHECK (octet_length(payload_hash) = 32),
    submission_id bigint NOT NULL REFERENCES review_submissions(id) ON DELETE CASCADE,
    PRIMARY KEY (actor_key, request_id)
);

CREATE INDEX review_save_requests_by_submission ON review_save_requests (submission_id);

CREATE TABLE guest_review_rate (
    source inet NOT NULL,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
