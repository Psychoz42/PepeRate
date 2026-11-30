CREATE TABLE points (
    id text PRIMARY KEY,
    world_id text NOT NULL REFERENCES worlds(id),
    x integer NOT NULL,
    z integer NOT NULL,
    kind text NOT NULL CHECK (kind IN ('public_space', 'build')),
    name text NOT NULL CHECK (btrim(name) <> ''),
    description text NOT NULL DEFAULT '',
    published_at timestamptz
);

CREATE INDEX points_published_by_world
    ON points (world_id, name, id) WHERE published_at IS NOT NULL;

CREATE TABLE point_authors (
    point_id text NOT NULL REFERENCES points(id) ON DELETE CASCADE,
    position integer NOT NULL CHECK (position >= 0),
    display_name text NOT NULL CHECK (btrim(display_name) <> ''),
    discord_user_id text,
    PRIMARY KEY (point_id, position),
    UNIQUE (point_id, discord_user_id)
);

CREATE TABLE point_photos (
    point_id text NOT NULL REFERENCES points(id) ON DELETE CASCADE,
    position integer NOT NULL CHECK (position >= 0),
    url text NOT NULL CHECK (url LIKE '/public/%'),
    alt text NOT NULL,
    caption text NOT NULL DEFAULT '',
    PRIMARY KEY (point_id, position)
);

CREATE TABLE point_reviews (
    id text PRIMARY KEY,
    point_id text NOT NULL REFERENCES points(id) ON DELETE CASCADE,
    rating smallint NOT NULL CHECK (rating BETWEEN 1 AND 5),
    author_label text,
    body text,
    published_at timestamptz
);

CREATE INDEX point_reviews_published_by_point
    ON point_reviews (point_id, published_at DESC, id) WHERE published_at IS NOT NULL;
