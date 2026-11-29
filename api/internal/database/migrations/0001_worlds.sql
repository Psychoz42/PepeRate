CREATE TABLE worlds (
    id text PRIMARY KEY,
    name text NOT NULL,
    sort_order smallint NOT NULL UNIQUE
);

INSERT INTO worlds (id, name, sort_order) VALUES
    ('mp1', 'МП1', 1),
    ('mp2', 'МП2', 2),
    ('mf', 'МФ', 3),
    ('tz', 'ТЗ', 4);
