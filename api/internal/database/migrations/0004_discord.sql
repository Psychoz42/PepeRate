CREATE TABLE discord_accounts (
    discord_user_id text PRIMARY KEY,
    username text NOT NULL,
    role_status text NOT NULL DEFAULT 'unavailable'
        CHECK (role_status IN ('confirmed', 'absent', 'unavailable')),
    role_checked_at timestamptz NOT NULL DEFAULT now(),
    role_guild_id text NOT NULL DEFAULT '',
    role_id text NOT NULL DEFAULT ''
);

CREATE TABLE auth_sessions (
    session_hash bytea PRIMARY KEY,
    discord_user_id text NOT NULL REFERENCES discord_accounts(discord_user_id) ON DELETE CASCADE,
    credentials bytea NOT NULL,
    expires_at timestamptz NOT NULL
);
CREATE INDEX auth_sessions_expiry ON auth_sessions (expires_at);

CREATE TABLE discord_login_states (
    state_hash bytea PRIMARY KEY,
    browser_hash bytea NOT NULL,
    expires_at timestamptz NOT NULL
);
CREATE INDEX discord_login_states_expiry ON discord_login_states (expires_at);
