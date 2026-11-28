package persistence

import (
	"context"
	"crypto/rand"
	"database/sql"
	"fmt"
	"math/big"
	"time"

	"qqtang/internal/game/adventurereward"
)

const dailyCompetitiveSchema = `CREATE TABLE IF NOT EXISTS daily_competitive_modes (
	day_key TEXT PRIMARY KEY CHECK(length(day_key)=10),
	mode_id INTEGER NOT NULL CHECK(mode_id IN (1,2,3,4,5,6,7,8,13)),
	created_unix INTEGER NOT NULL)`
const dailyRotationScheduleSchema = `CREATE TABLE IF NOT EXISTS daily_rotation_schedule (
	day_key TEXT NOT NULL CHECK(length(day_key)=10),
	kind TEXT NOT NULL CHECK(kind IN ('competitive','adventure')),
	choice INTEGER NOT NULL,
	PRIMARY KEY(day_key,kind),
	CHECK((kind='competitive' AND choice IN (1,2,3,4,5,6,7,8,13)) OR
	      (kind='adventure' AND choice IN (12,6,3,2,4,13))))`

func validDailyCompetitiveMode(mode uint32) bool {
	switch mode {
	case 1, 2, 3, 4, 5, 6, 7, 8, 13:
		return true
	}
	return false
}

func (store *PlayerStore) EnsureDailyCompetitiveMode(ctx context.Context, dayKey string) (uint32, error) {
	day, err := time.Parse("2006-01-02", dayKey)
	if err != nil || day.Format("2006-01-02") != dayKey {
		return 0, fmt.Errorf("invalid competitive day %q", dayKey)
	}
	var mode uint32
	err = store.db.QueryRowContext(ctx, `SELECT mode_id FROM daily_competitive_modes WHERE day_key=?`, dayKey).Scan(&mode)
	if err == sql.ErrNoRows {
		pool := [...]uint32{1, 2, 3, 4, 5, 6, 7, 8, 13}
		index, drawErr := rand.Int(rand.Reader, big.NewInt(int64(len(pool))))
		if drawErr != nil {
			return 0, drawErr
		}
		// Read the scheduled value in the winning insert, not an earlier snapshot.
		_, err = store.db.ExecContext(ctx, `INSERT INTO daily_competitive_modes(day_key,mode_id,created_unix)
			VALUES(?,COALESCE((SELECT choice FROM daily_rotation_schedule WHERE day_key=? AND kind='competitive'),?),?)
			ON CONFLICT(day_key) DO NOTHING`, dayKey, dayKey, pool[index.Int64()], time.Now().Unix())
		if err == nil {
			err = store.db.QueryRowContext(ctx, `SELECT mode_id FROM daily_competitive_modes WHERE day_key=?`, dayKey).Scan(&mode)
		}
	}
	if err != nil {
		return 0, fmt.Errorf("load daily competitive mode: %w", err)
	}
	if !validDailyCompetitiveMode(mode) {
		return 0, fmt.Errorf("invalid stored competitive mode %d", mode)
	}
	return mode, nil
}

type DailyRotation struct {
	Day                     string `json:"day"`
	CompetitiveMode         uint32 `json:"competitive_mode"`
	AdventureRoute          uint32 `json:"adventure_route"`
	Tomorrow                string `json:"tomorrow"`
	TomorrowCompetitiveMode uint32 `json:"tomorrow_competitive_mode"`
	TomorrowAdventureRoute  uint32 `json:"tomorrow_adventure_route"`
}

func (store *PlayerStore) DailyRotationAt(ctx context.Context, now time.Time) (DailyRotation, error) {
	day, reset := adventurereward.DayAt(now)
	tomorrow, _ := adventurereward.DayAt(reset)
	state := DailyRotation{Day: day, Tomorrow: tomorrow}
	var err error
	state.CompetitiveMode, err = store.EnsureDailyCompetitiveMode(ctx, day)
	if err != nil {
		return DailyRotation{}, err
	}
	state.AdventureRoute, err = store.EnsureDailyAdventureRoute(ctx, day)
	if err != nil {
		return DailyRotation{}, err
	}
	rows, err := store.db.QueryContext(ctx, `SELECT kind,choice FROM daily_rotation_schedule WHERE day_key=?`, tomorrow)
	if err != nil {
		return DailyRotation{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var kind string
		var choice uint32
		if err := rows.Scan(&kind, &choice); err != nil {
			return DailyRotation{}, err
		}
		if kind == "competitive" {
			state.TomorrowCompetitiveMode = choice
		} else {
			state.TomorrowAdventureRoute = choice
		}
	}
	return state, rows.Err()
}

// Nil preserves an omitted field; zero cancels its reservation (random draw).
// Only tomorrow can be edited. Existing current-day draws are never rewritten.
func (store *PlayerStore) SetTomorrowDailyRotation(ctx context.Context, now time.Time, target string, competitive, adventure *uint32) error {
	_, reset := adventurereward.DayAt(now)
	tomorrow, _ := adventurereward.DayAt(reset)
	if target != tomorrow {
		return fmt.Errorf("只能指定北京时间明天 %s，请刷新页面", tomorrow)
	}
	if competitive == nil && adventure == nil {
		return fmt.Errorf("没有指定明日设置")
	}
	if competitive != nil && *competitive != 0 && !validDailyCompetitiveMode(*competitive) {
		return fmt.Errorf("不支持的竞技模式")
	}
	if adventure != nil && *adventure != 0 {
		if _, ok := adventurereward.LookupRoute(*adventure); !ok {
			return fmt.Errorf("不支持的探险地图")
		}
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, item := range []struct {
		kind  string
		value *uint32
	}{{"competitive", competitive}, {"adventure", adventure}} {
		if item.value == nil {
			continue
		}
		if *item.value == 0 {
			_, err = tx.ExecContext(ctx, `DELETE FROM daily_rotation_schedule WHERE day_key=? AND kind=?`, target, item.kind)
		} else {
			_, err = tx.ExecContext(ctx, `INSERT INTO daily_rotation_schedule(day_key,kind,choice) VALUES(?,?,?)
				ON CONFLICT(day_key,kind) DO UPDATE SET choice=excluded.choice`, target, item.kind, *item.value)
		}
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}
