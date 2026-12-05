CREATE TABLE map_imports (
    id text PRIMARY KEY CHECK (id ~ '^[A-Z2-7]{26}$'),
    world_id text NOT NULL REFERENCES worlds(id),
    origin_x integer NOT NULL,
    origin_z integer NOT NULL,
    status text NOT NULL CHECK (status IN ('queued', 'processing', 'ready', 'failed')),
    size integer CHECK (size > 0),
    error_code text,
    created_at timestamptz NOT NULL DEFAULT now(),
    CHECK ((status = 'ready') = (size IS NOT NULL)),
    CHECK ((status = 'failed') = (error_code IS NOT NULL))
);

CREATE UNIQUE INDEX map_imports_single_pending ON map_imports ((true))
    WHERE status IN ('queued', 'processing');

CREATE INDEX map_imports_world_recent ON map_imports (world_id, created_at DESC, id DESC);
