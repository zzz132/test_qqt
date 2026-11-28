package persistence

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"qqtang/internal/protocol/game"
)

// Rankings follow the task calendar's UTC+8 day boundary, independently of the
// operating system timezone. They describe committed positive increases, not
// a net balance change: lowering a balance never subtracts earlier earnings.
const RankingTimezone = "Asia/Shanghai"

var rankingLocation = time.FixedZone(RankingTimezone, 8*60*60)

type PlayerRankingEntry struct {
	Rank            int    `json:"rank"`
	UIN             uint32 `json:"uin"`
	Nickname        string `json:"nickname"`
	AdventureLevel  byte   `json:"adventure_level"`
	AdventurePoints int64  `json:"adventure_points"`
	Points          uint32 `json:"points"`
	Increase        uint64 `json:"increase"`
	Change          int64  `json:"change,omitempty"`
}

type PlayerRankings struct {
	Adventure               []PlayerRankingEntry   `json:"adventure"`
	YesterdayPoints         []PlayerRankingEntry   `json:"yesterday_points"`
	YesterdayCourage        []PlayerRankingEntry   `json:"yesterday_courage"`
	Hourly                  []HourlyPlayerRankings `json:"hourly"`
	RecentStartUTC          string                 `json:"recent_start_utc"`
	RecentEndUTC            string                 `json:"recent_end_utc"`
	RecentHistoryAvailable  bool                   `json:"recent_history_available"`
	RecentHistoryStartedUTC string                 `json:"recent_history_started_utc"`
	RecentHistoryNote       string                 `json:"recent_history_note"`
	RecentRankingBasis      string                 `json:"recent_ranking_basis"`
	Date                    string                 `json:"date"`
	Timezone                string                 `json:"timezone"`
	HistoryAvailable        bool                   `json:"history_available"`
	HistoryStartedUTC       string                 `json:"history_started_utc"`
	HistoryNote             string                 `json:"history_note"`
	Limit                   int                    `json:"limit"`
}

// normalizeRankings deliberately does not backfill from current balances or
// player_daily_points: the latter reserves daily allowances before settlement
// and does not include all rewards. There is no authoritative legacy courage
// history. The marker survives restarts so partial days remain visibly partial.
func (store *PlayerStore) normalizeRankings(ctx context.Context) error {
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin player-ranking normalization: %w", err)
	}
	defer tx.Rollback()
	// Reserve the migration write boundary and inspect the OLD source before
	// normalization can create an empty replacement for missing history.
	if err := ensureCompetitiveExperienceBuckets(ctx, tx); err != nil {
		return err
	}
	for _, statement := range []string{
		`CREATE TABLE IF NOT EXISTS player_ranking_history (
			id INTEGER PRIMARY KEY CHECK (id = 1),
			started_utc TEXT NOT NULL,
			timezone TEXT NOT NULL CHECK (timezone = 'Asia/Shanghai')
		)`,
		`CREATE TABLE IF NOT EXISTS player_daily_increases (
			uin INTEGER NOT NULL REFERENCES local_players(uin) ON DELETE CASCADE,
			day TEXT NOT NULL CHECK (length(day) = 10),
			points INTEGER NOT NULL DEFAULT 0 CHECK (points >= 0),
			courage INTEGER NOT NULL DEFAULT 0 CHECK (courage >= 0),
			PRIMARY KEY (uin, day)
		)`,
		`CREATE INDEX IF NOT EXISTS player_daily_increases_points ON player_daily_increases(day, points DESC, uin)`,
		`CREATE INDEX IF NOT EXISTS player_daily_increases_courage ON player_daily_increases(day, courage DESC, uin)`,
		// UPDATE covers match batches, chat-idle rewards, task rewards and GM
		// edits through both profile persistence paths. It runs inside their
		// existing transaction, so a rollback or idempotent replay cannot earn
		// ranking credit. INSERT and registration's {} placeholder UPDATE are
		// excluded: initial/seed values are not earned increases. One row per
		// player/day bounds storage growth.
		`CREATE TRIGGER IF NOT EXISTS player_ranking_committed_increase
		AFTER UPDATE OF profile_json ON local_players
		WHEN json_type(OLD.profile_json, '$.game_info') = 'object'
		  AND (COALESCE(json_extract(NEW.profile_json, '$.game_info.points'), 0) > COALESCE(json_extract(OLD.profile_json, '$.game_info.points'), 0)
		    OR COALESCE(json_extract(NEW.profile_json, '$.game_info.extended_points'), 0) > COALESCE(json_extract(OLD.profile_json, '$.game_info.extended_points'), 0))
		BEGIN
			INSERT INTO player_daily_increases(uin, day, points, courage)
			VALUES (NEW.uin, strftime('%Y-%m-%d', NEW.updated_utc, '+8 hours'),
				MAX(0, COALESCE(json_extract(NEW.profile_json, '$.game_info.points'), 0) - COALESCE(json_extract(OLD.profile_json, '$.game_info.points'), 0)),
				MAX(0, COALESCE(json_extract(NEW.profile_json, '$.game_info.extended_points'), 0) - COALESCE(json_extract(OLD.profile_json, '$.game_info.extended_points'), 0)))
			ON CONFLICT(uin, day) DO UPDATE SET
				points = points + excluded.points, courage = courage + excluded.courage;
		END`,
	} {
		if _, err = tx.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("normalize player rankings: %w", err)
		}
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO player_ranking_history(id, started_utc, timezone)
		VALUES (1, ?, ?) ON CONFLICT(id) DO NOTHING`, time.Now().UTC().Format(time.RFC3339Nano), RankingTimezone); err != nil {
		return fmt.Errorf("record player-ranking start: %w", err)
	}
	if err := normalizeRecentRankingsTx(ctx, tx); err != nil {
		return err
	}
	if err := migrateLegacyCompetitiveExperienceTx(ctx, tx, time.Now()); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return fmt.Errorf("commit player-ranking normalization: %w", err)
	}
	return nil
}

// PlayerRankings reads daily and hourly boards from one SQLite snapshot. Empty daily
// boards are distinct from missing historical coverage (HistoryAvailable).
// Yesterday uses a calendar date, not now minus 24 hours. Ties are resolved by
// UIN ascending. Only accounts that still exist appear in any board.
func (store *PlayerStore) PlayerRankings(ctx context.Context, now time.Time, limit int) (PlayerRankings, error) {
	if store == nil || store.db == nil {
		return PlayerRankings{}, fmt.Errorf("player store is nil")
	}
	if now.IsZero() {
		return PlayerRankings{}, fmt.Errorf("rankings require a current time")
	}
	if limit <= 0 {
		limit = 100
	}
	if limit > 500 {
		limit = 500
	}
	local := now.In(rankingLocation)
	yesterday := time.Date(local.Year(), local.Month(), local.Day()-1, 0, 0, 0, 0, rankingLocation)
	result := PlayerRankings{
		Date: yesterday.Format("2006-01-02"), Timezone: RankingTimezone, Limit: limit,
		HistoryNote: "按北京时间自然日统计已入库的正向积分、勇气增加；注册初始值不计，下调不抵扣，GM正向修改计入。历史缺失不按当前余额回填。",
	}
	tx, err := store.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return PlayerRankings{}, fmt.Errorf("begin player rankings: %w", err)
	}
	defer tx.Rollback()
	if err = tx.QueryRowContext(ctx, `SELECT started_utc FROM player_ranking_history WHERE id = 1`).Scan(&result.HistoryStartedUTC); err != nil {
		return PlayerRankings{}, fmt.Errorf("load player-ranking coverage: %w", err)
	}
	started, err := time.Parse(time.RFC3339Nano, result.HistoryStartedUTC)
	if err != nil {
		return PlayerRankings{}, fmt.Errorf("decode player-ranking coverage: %w", err)
	}
	result.HistoryAvailable = !started.After(yesterday)
	result.Adventure, err = queryRankingEntries(ctx, tx, `SELECT p.uin,
		COALESCE(json_extract(p.profile_json, '$.nickname'), ''),
		COALESCE(json_extract(p.profile_json, '$.game_info.points'), 0),
		COALESCE(json_extract(p.profile_json, '$.game_info.extended_points'), 0), 0
		FROM local_players AS p
		ORDER BY COALESCE(json_extract(p.profile_json, '$.game_info.extended_points'), 0) DESC, p.uin ASC LIMIT ?`, limit)
	if err != nil {
		return PlayerRankings{}, err
	}
	for _, board := range []struct {
		column string
		output *[]PlayerRankingEntry
	}{{"points", &result.YesterdayPoints}, {"courage", &result.YesterdayCourage}} {
		// column is a fixed internal allowlist, never request text.
		*board.output, err = queryRankingEntries(ctx, tx, `SELECT p.uin,
			COALESCE(json_extract(p.profile_json, '$.nickname'), ''),
			COALESCE(json_extract(p.profile_json, '$.game_info.points'), 0),
			COALESCE(json_extract(p.profile_json, '$.game_info.extended_points'), 0), d.`+board.column+`
			FROM player_daily_increases AS d JOIN local_players AS p ON p.uin = d.uin
			WHERE d.day = ? AND d.`+board.column+` > 0
			ORDER BY d.`+board.column+` DESC, p.uin ASC LIMIT ?`, result.Date, limit)
		if err != nil {
			return PlayerRankings{}, err
		}
	}
	if err := readRecentRankings(ctx, tx, now, limit, &result); err != nil {
		return PlayerRankings{}, err
	}
	if err = tx.Commit(); err != nil {
		return PlayerRankings{}, fmt.Errorf("finish player rankings: %w", err)
	}
	return result, nil
}

func queryRankingEntries(ctx context.Context, tx *sql.Tx, query string, args ...any) ([]PlayerRankingEntry, error) {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("query player rankings: %w", err)
	}
	defer rows.Close()
	entries := make([]PlayerRankingEntry, 0)
	for rows.Next() {
		var entry PlayerRankingEntry
		if err = rows.Scan(&entry.UIN, &entry.Nickname, &entry.Points, &entry.AdventurePoints, &entry.Increase); err != nil {
			return nil, fmt.Errorf("read player-ranking entry: %w", err)
		}
		entry.Rank = len(entries) + 1
		entry.AdventureLevel = game.AdventureRankForPoints(entry.AdventurePoints).Level
		entries = append(entries, entry)
	}
	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("read player rankings: %w", err)
	}
	return entries, nil
}
