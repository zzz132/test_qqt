package persistence

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"qqtang/internal/game/activities"
)

const superbombRetirementMigration = "superbomb-pause-20261118"
const superbombRetirementActor = "system:" + superbombRetirementMigration

// Run once so later GM rewards may use these items again. Only the current
// Lucky Star prizes change; inventory, progress and old receipts stay intact.
func retireSuperBombLuckyPrizesTx(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS activity_config_migrations(name TEXT PRIMARY KEY,applied_at TEXT NOT NULL)`); err != nil {
		return err
	}
	var done bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM activity_config_migrations WHERE name=?)`, superbombRetirementMigration).Scan(&done); err != nil {
		return err
	}
	if done {
		return nil
	}
	cfg, err := readActivityConfigTx(ctx, tx, activities.LuckyStarID)
	if errors.Is(err, activities.ErrNotFound) || errors.Is(err, activities.ErrClosed) {
		return nil
	}
	if err != nil {
		return err
	}
	if cfg.Lottery == nil {
		return nil
	}
	kept := make([]activities.Prize, 0, len(cfg.Lottery.Prizes))
	var released uint32
	for _, prize := range cfg.Lottery.Prizes {
		retired := false
		for _, item := range prize.Reward.Items {
			if item.ItemID == 32014 || item.ItemID == 32102 {
				retired = true
				break
			}
		}
		if retired {
			released += prize.Weight
		} else {
			kept = append(kept, prize)
		}
	}
	if len(kept) != len(cfg.Lottery.Prizes) {
		for i := range kept {
			if kept[i].Reward.Money != 0 && len(kept[i].Reward.Items) == 0 {
				kept[i].Weight += released
				released = 0
				break
			}
		}
		if released != 0 {
			kept = append(kept, activities.Prize{ID: "superbomb-pause-money", Title: "3333糖币", Grade: "D", Weight: released, Reward: activities.Reward{Money: 3333}})
		}
		cfg.Lottery.Prizes = kept
		cfg.Description = strings.Replace(cfg.Description, "31项奖品按固定权重展示", "29项奖品按固定权重展示", 1)
		if cfg.Revision >= 1<<63-1 {
			return activities.ErrRevisionConflict
		}
		cfg.Revision++
		if err := saveActivityConfigTx(ctx, tx, cfg, superbombRetirementActor, time.Now().UTC()); err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO activity_config_migrations(name,applied_at) VALUES(?,?)`, superbombRetirementMigration, time.Now().UTC().Format(time.RFC3339Nano))
	return err
}
