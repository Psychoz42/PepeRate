ALTER TABLE points ADD COLUMN revision integer NOT NULL DEFAULT 1;

CREATE TABLE point_photo_assets (
    id text PRIMARY KEY,
    mime_type text NOT NULL CHECK (mime_type IN ('image/png', 'image/jpeg'))
);

ALTER TABLE point_photos ADD COLUMN asset_id text REFERENCES point_photo_assets(id);
CREATE INDEX point_photos_by_asset ON point_photos (asset_id) WHERE asset_id IS NOT NULL;

CREATE TABLE point_submissions (
    id text PRIMARY KEY,
    point_id text REFERENCES points(id),
    base_revision integer,
    world_id text NOT NULL REFERENCES worlds(id),
    x integer NOT NULL,
    z integer NOT NULL,
    kind text NOT NULL CHECK (kind IN ('public_space', 'build')),
    name text NOT NULL,
    description text NOT NULL,
    authors jsonb NOT NULL,
    submitted_by text NOT NULL REFERENCES discord_accounts(discord_user_id),
    request_key text NOT NULL,
    submitted_at timestamptz NOT NULL DEFAULT now(),
    status text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'approved', 'rejected')),
    reviewed_by text REFERENCES discord_accounts(discord_user_id),
    reviewed_at timestamptz,
    rejection_reason text NOT NULL DEFAULT '',
    UNIQUE (submitted_by, request_key),
    CHECK (base_revision IS NULL OR point_id IS NOT NULL),
    CHECK ((status = 'pending') = (reviewed_by IS NULL AND reviewed_at IS NULL))
);

CREATE INDEX point_submissions_by_user ON point_submissions (submitted_by, submitted_at DESC, id);
CREATE INDEX point_submissions_queue ON point_submissions (submitted_at, id) WHERE status = 'pending';

CREATE TABLE point_submission_photos (
    submission_id text NOT NULL REFERENCES point_submissions(id) ON DELETE CASCADE,
    position integer NOT NULL CHECK (position >= 0),
    url text NOT NULL CHECK (url LIKE '/public/%'),
    alt text NOT NULL,
    caption text NOT NULL,
    asset_id text REFERENCES point_photo_assets(id),
    PRIMARY KEY (submission_id, position)
);
