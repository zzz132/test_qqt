package persistence

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"time"

	"qqtang/internal/protocol/game"
)

type HourlyPlayerRankings struct {
	StartUTC         string               `json:"start_utc"`
	EndUTC           string               `json:"end_utc"`
	HistoryAvailable bool                 `json:"history_available"`
	Points           []PlayerRankingEntry `json:"points"`
	Courage          []PlayerRankingEntry `json:"courage"`
}

// BaseRankingChange is the signed, unboosted contribution of one committed
// reward. It overrides only that write's hourly credit; the player's awarded
// balances and yesterday's actual-increase boards are unchanged.
type BaseRankingChange struct {
	Points  int64
	Courage int64
}

func normalizeRecentRankingsTx(ctx context.Context, tx *sql.Tx) error {
	for _, statement := range []string{
		`CREATE TABLE IF NOT EXISTS player_recent_base_history (
			id INTEGER PRIMARY KEY CHECK (id = 1),
			started_utc TEXT NOT NULL,
			last_pruned_unix INTEGER NOT NULL
		)`,
		// Aggregate each account's updates within a second instead of retaining
		// raw events or whole profiles. The time-first key also bounds pruning.
		`CREATE TABLE IF NOT EXISTS player_recent_base_changes (
			recorded_unix INTEGER NOT NULL,
			uin INTEGER NOT NULL REFERENCES local_players(uin) ON DELETE CASCADE,
			points_change INTEGER NOT NULL DEFAULT 0,
			courage_change INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (recorded_unix, uin)
		)`,
		`CREATE INDEX IF NOT EXISTS player_recent_base_changes_user ON player_recent_base_changes(uin)`,
		// Preserve the old actual-change rows as historical evidence, but stop
		// using their trigger. They cannot be reliably unboosted after the fact.
		`DROP TRIGGER IF EXISTS player_recent_committed_change`,
		`CREATE TRIGGER IF NOT EXISTS player_recent_base_committed_change
		AFTER UPDATE OF profile_json ON local_players
		WHEN json_type(OLD.profile_json, '$.game_info') = 'object'
		  AND (COALESCE(json_extract(NEW.profile_json, '$.game_info.points'), 0) != COALESCE(json_extract(OLD.profile_json, '$.game_info.points'), 0)
		    OR COALESCE(json_extract(NEW.profile_json, '$.game_info.extended_points'), 0) != COALESCE(json_extract(OLD.profile_json, '$.game_info.extended_points'), 0))
		BEGIN
			INSERT INTO player_recent_base_changes(recorded_unix, uin, points_change, courage_change)
			VALUES (CAST(strftime('%s', substr(NEW.updated_utc, 1, 19)) AS INTEGER), NEW.uin,
				COALESCE(json_extract(NEW.profile_json, '$.game_info.points'), 0) - COALESCE(json_extract(OLD.profile_json, '$.game_info.points'), 0),
				COALESCE(json_extract(NEW.profile_json, '$.game_info.extended_points'), 0) - COALESCE(json_extract(OLD.profile_json, '$.game_info.extended_points'), 0))
			ON CONFLICT(recorded_unix, uin) DO UPDATE SET
				points_change = points_change + excluded.points_change,
				courage_change = courage_change + excluded.courage_change;
			DELETE FROM player_recent_base_changes
			WHERE recorded_unix < CAST(strftime('%s', substr(NEW.updated_utc, 1, 19)) AS INTEGER) - 172800
			  AND CAST(strftime('%s', substr(NEW.updated_utc, 1, 19)) AS INTEGER) >=
				(SELECT last_pruned_unix + 3600 FROM player_recent_base_history WHERE id = 1);
			UPDATE player_recent_base_history SET last_pruned_unix = CAST(strftime('%s', substr(NEW.updated_utc, 1, 19)) AS INTEGER)
			WHERE id = 1 AND CAST(strftime('%s', substr(NEW.updated_utc, 1, 19)) AS INTEGER) >= last_pruned_unix + 3600;
		END`,
	} {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("normalize recent player rankings: %w", err)
		}
	}
	now := time.Now().UTC()
	_, err := tx.ExecContext(ctx, `INSERT INTO player_recent_base_history(id, started_utc, last_pruned_unix)
		VALUES (1, ?, ?) ON CONFLICT(id) DO NOTHING`, now.Format(time.RFC3339Nano), now.Unix())
	return err
}

func readRecentRankings(ctx context.Context, tx *sql.Tx, now time.Time, limit int, result *PlayerRankings) error {
	// The second buckets describe the last 24 hours with at most one
	// second of display lag. Current, unfinished buckets cannot leak past end.
	end := now.UTC().Truncate(time.Second)
	start := end.Add(-24 * time.Hour)
	result.RecentStartUTC, result.RecentEndUTC = start.Format(time.RFC3339), end.Format(time.RFC3339)
	result.RecentRankingBasis = "base"
	result.RecentHistoryNote = "小时榜按基础竞技积分、基础探险勇气值排名，扣减按基础值计入；不含紫钻、VIP、装备、宠物、结婚、周末、GM倍数、网管双倍及探险胜利／时长加成。按北京时间整点分段，首尾可能不足一小时，统计精度为秒。聊天室按基础值计入，注册初始值不计，GM直接修改计入。基础值从升级后记录，旧到账历史不倒推。"
	if err := tx.QueryRowContext(ctx, `SELECT started_utc FROM player_recent_base_history WHERE id = 1`).Scan(&result.RecentHistoryStartedUTC); err != nil {
		return err
	}
	started, err := time.Parse(time.RFC3339Nano, result.RecentHistoryStartedUTC)
	if err != nil {
		return err
	}
	result.RecentHistoryAvailable = !started.After(start)
	result.Hourly = make([]HourlyPlayerRankings, 0, 25)
	hours := make(map[int64]int)
	for cursor := start; cursor.Before(end); {
		next := cursor.Truncate(time.Hour).Add(time.Hour)
		if next.After(end) {
			next = end
		}
		hours[cursor.Truncate(time.Hour).Unix()] = len(result.Hourly)
		result.Hourly = append(result.Hourly, HourlyPlayerRankings{
			StartUTC: cursor.Format(time.RFC3339), EndUTC: next.Format(time.RFC3339),
			HistoryAvailable: !started.After(cursor),
			Points:           make([]PlayerRankingEntry, 0), Courage: make([]PlayerRankingEntry, 0),
		})
		cursor = next
	}
	rows, err := tx.QueryContext(ctx, `SELECT d.recorded_unix - d.recorded_unix % 3600, p.uin,
		COALESCE(json_extract(p.profile_json, '$.nickname'), ''),
		COALESCE(json_extract(p.profile_json, '$.game_info.points'), 0),
		COALESCE(json_extract(p.profile_json, '$.game_info.extended_points'), 0),
		SUM(d.points_change), SUM(d.courage_change)
		FROM player_recent_base_changes AS d JOIN local_players AS p ON p.uin = d.uin
		WHERE d.recorded_unix >= ? AND d.recorded_unix < ? GROUP BY 1, p.uin`, start.Unix(), end.Unix())
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var hour, points, courage int64
		var entry PlayerRankingEntry
		if err := rows.Scan(&hour, &entry.UIN, &entry.Nickname, &entry.Points, &entry.AdventurePoints, &points, &courage); err != nil {
			return err
		}
		entry.AdventureLevel = game.AdventureRankForPoints(entry.AdventurePoints).Level
		bucket := &result.Hourly[hours[hour]]
		if points != 0 {
			entry.Change = points
			bucket.Points = append(bucket.Points, entry)
		}
		if courage != 0 {
			entry.Change = courage
			bucket.Courage = append(bucket.Courage, entry)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for index := range result.Hourly {
		for _, entries := range []*[]PlayerRankingEntry{&result.Hourly[index].Points, &result.Hourly[index].Courage} {
			sort.Slice(*entries, func(i, j int) bool {
				if (*entries)[i].Change == (*entries)[j].Change {
					return (*entries)[i].UIN < (*entries)[j].UIN
				}
				return (*entries)[i].Change > (*entries)[j].Change
			})
			if len(*entries) > limit {
				*entries = (*entries)[:limit]
			}
			for index := range *entries {
				(*entries)[index].Rank = index + 1
			}
		}
	}
	return nil
}

// The profile trigger has already credited this update's actual delta. Apply
// the difference in the same transaction and second bucket, preserving any
// other rewards/GM edits in that second. Replay/rollback cannot earn credit.
func correctRecentBaseRankingTx(ctx context.Context, tx *sql.Tx, uin uint32, at time.Time,
	before, after game.GameInfo, base BaseRankingChange) error {
	points := base.Points - (int64(after.Point) - int64(before.Point))
	courage := base.Courage - (int64(after.ExtPoint) - int64(before.ExtPoint))
	if points == 0 && courage == 0 {
		return nil
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO player_recent_base_changes(recorded_unix,uin,points_change,courage_change)
		VALUES(?,?,?,?) ON CONFLICT(recorded_unix,uin) DO UPDATE SET
		points_change=points_change+excluded.points_change,courage_change=courage_change+excluded.courage_change`,
		at.Unix(), uin, points, courage)
	return err
}
