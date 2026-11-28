package persistence

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"qqtang/internal/protocol/game"
)

// ApplyChatIdleReward commits only the progression changed by a chat-room
// reward. Rewriting inventory, recipes or pets is unnecessary for this award
// and can overwrite an independent inventory operation with an older snapshot.
func (store *PlayerStore) ApplyChatIdleReward(ctx context.Context, uin, points, courage uint32, baseRankings ...BaseRankingChange) error {
	if store == nil || store.db == nil || uin == 0 {
		return fmt.Errorf("chat idle reward requires a player store and non-zero UIN")
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin chat idle reward for UIN %d: %w", uin, err)
	}
	defer tx.Rollback()
	var encoded, infoKind string
	if err = tx.QueryRowContext(ctx, `SELECT profile_json,
		COALESCE(json_type(profile_json,'$.game_info'),'') FROM local_players WHERE uin = ?`, uin).Scan(&encoded, &infoKind); err != nil {
		return fmt.Errorf("load chat idle reward profile for UIN %d: %w", uin, err)
	}
	if infoKind != "object" {
		return fmt.Errorf("chat idle reward profile for UIN %d requires a game_info object", uin)
	}
	var profile game.PlayerProfile
	if err = json.Unmarshal([]byte(encoded), &profile); err != nil {
		return fmt.Errorf("decode chat idle reward profile for UIN %d: %w", uin, err)
	}
	before := profile.GameInfo
	at := time.Now().UTC()
	points, err = competitiveExperienceAllowanceTx(ctx, tx, uin, points, store.CompetitiveDailyExperienceLimit(), at)
	if err != nil {
		return err
	}
	after, _ := game.ApplyCompetitiveExperience(before, points)
	after, _ = game.ApplyAdventureExperience(after, courage)
	if err = after.ValidateLocalClientBounds(); err != nil {
		return fmt.Errorf("validate chat idle reward for UIN %d: %w", uin, err)
	}
	// Updating profile_json retains the existing actual-increase/ranking
	// triggers. Keep unknown JSON fields and all non-reward account data,
	// while maintaining the existing rule that character choice is not stored.
	_, err = tx.ExecContext(ctx, `UPDATE local_players SET
		profile_json = json_remove(json_set(profile_json,
			'$.game_info.points', ?, '$.game_info.degree', ?,
			'$.game_info.extended_points', ?), '$.game_info.role_id'),
		updated_utc = ? WHERE uin = ?`,
		after.Point, after.Degree, after.ExtPoint, at.Format(time.RFC3339Nano), uin)
	if err != nil {
		return fmt.Errorf("save chat idle reward for UIN %d: %w", uin, err)
	}
	if len(baseRankings) != 0 {
		if err = correctRecentBaseRankingTx(ctx, tx, uin, at, before, after, baseRankings[0]); err != nil {
			return fmt.Errorf("save chat idle base ranking for UIN %d: %w", uin, err)
		}
	}
	if err = tx.Commit(); err != nil {
		return fmt.Errorf("commit chat idle reward for UIN %d: %w", uin, err)
	}
	return nil
}
