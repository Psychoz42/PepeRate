CREATE TABLE player_profiles (
    discord_user_id text PRIMARY KEY REFERENCES discord_accounts(discord_user_id) ON DELETE CASCADE,
    minecraft_username text NOT NULL CHECK (minecraft_username ~ '^[A-Za-z0-9_]{3,16}$')
);
