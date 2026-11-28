package persistence

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"qqtang/internal/protocol/game"
)

func loadProfileBase(ctx context.Context, db *sql.DB, uin uint32) (game.PlayerProfile, error) {
	if uin == 0 {
		return game.PlayerProfile{}, fmt.Errorf("player UIN must be non-zero")
	}
	var encoded string
	if err := db.QueryRowContext(ctx, `SELECT profile_json FROM local_players WHERE uin = ?`, uin).Scan(&encoded); err != nil {
		return game.PlayerProfile{}, fmt.Errorf("load profile for UIN %d: %w", uin, err)
	}
	var profile game.PlayerProfile
	if err := json.Unmarshal([]byte(encoded), &profile); err != nil {
		return game.PlayerProfile{}, fmt.Errorf("decode persisted profile for UIN %d: %w", uin, err)
	}
	profile.MigrateLegacyPatternModes()
	profile.EnsurePatternModeRecords()
	// Character selection belongs to the authenticated client session. Ignore
	// legacy profile_json values that persisted it before this boundary was
	// made explicit; REQUEST_LOGIN supplies the current value.
	profile.GameInfo.RoleID = 0
	if err := projectKinMembershipFrom(ctx, db, uin, &profile); err != nil {
		return game.PlayerProfile{}, err
	}
	if err := projectMarriageFrom(ctx, db, uin, &profile); err != nil {
		return game.PlayerProfile{}, err
	}
	return profile, nil
}
