CREATE TABLE map_versions (
    world_id text NOT NULL REFERENCES worlds(id),
    version text NOT NULL,
    size integer NOT NULL CHECK (size > 0),
    origin_x integer NOT NULL,
    origin_z integer NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (world_id, version)
);

ALTER TABLE worlds ADD COLUMN active_map_version text,
    ADD FOREIGN KEY (id, active_map_version) REFERENCES map_versions(world_id, version);
