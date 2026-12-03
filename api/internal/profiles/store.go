// Package profiles stores the Minecraft nickname selected by a Discord account.
package profiles

import (
	"context"
	"errors"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"peperate/internal/skins"
)

type Profile struct {
	DiscordID         string `db:"discord_user_id" json:"discordId"`
	DiscordUsername   string `db:"discord_username" json:"discordUsername"`
	MinecraftUsername string `db:"minecraft_username" json:"minecraftUsername"`
}

const profileSelect = `SELECT p.discord_user_id, a.username AS discord_username, p.minecraft_username
	FROM player_profiles p JOIN discord_accounts a USING(discord_user_id)`

func Read(ctx context.Context, db *pgxpool.Pool, discordID string) (Profile, error) {
	var profile Profile
	err := db.QueryRow(ctx, profileSelect+` WHERE p.discord_user_id = $1`, discordID).
		Scan(&profile.DiscordID, &profile.DiscordUsername, &profile.MinecraftUsername)
	return profile, err
}

// Create returns the account's profile after setup. Competing or repeated
// requests all observe the nickname from the first successful insert.
func Create(ctx context.Context, db *pgxpool.Pool, discordID, minecraftUsername string) (Profile, error) {
	minecraftUsername, err := skins.NormalizeUsername(minecraftUsername)
	if err != nil {
		return Profile{}, err
	}
	_, err = db.Exec(ctx, `INSERT INTO player_profiles(discord_user_id, minecraft_username)
		VALUES ($1, $2) ON CONFLICT (discord_user_id) DO NOTHING`, discordID, minecraftUsername)
	if err != nil {
		return Profile{}, err
	}
	// A separate statement also sees a winning concurrent insert after the
	// INSERT waited on the primary key.
	return Read(ctx, db, discordID)
}

var (
	ErrInvalidSearch = errors.New("invalid player search")
	searchPattern    = regexp.MustCompile(`^[a-zA-Z0-9_.]{1,32}$`)
)

func Search(ctx context.Context, db *pgxpool.Pool, query string) ([]Profile, error) {
	query, discordOnly := strings.CutPrefix(strings.TrimSpace(query), "@")
	if !searchPattern.MatchString(query) {
		return nil, ErrInvalidSearch
	}
	query = strings.ToLower(query)
	rows, err := db.Query(ctx, profileSelect+`
		WHERE starts_with(lower(a.username), $1)
		  OR (NOT $2 AND starts_with(lower(p.minecraft_username), $1))
		ORDER BY (lower(a.username) = $1 OR (NOT $2 AND lower(p.minecraft_username) = $1)) DESC,
		         lower(p.minecraft_username), lower(a.username), p.discord_user_id
		LIMIT 20
	`, query, discordOnly)
	if err != nil {
		return nil, err
	}
	return pgx.AppendRows([]Profile{}, rows, pgx.RowToStructByName[Profile])
}
