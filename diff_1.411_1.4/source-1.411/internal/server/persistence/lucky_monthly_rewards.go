package persistence

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"qqtang/internal/game/activities"
)

// LuckyMonthlyMigrationActor is written into activity_config_history so the
// pool change is auditable and distinguishable from a GM edit.
const LuckyMonthlyMigrationActor = "system:lucky-monthly-31"

// ErrLuckyMonthlyPoolNotCanonical reports a deliberately skipped upgrade: the
// stored pool is not the shipped 13-prize canonical pool, so a GM or another
// period already owns that decision and stays untouched.
var ErrLuckyMonthlyPoolNotCanonical = errors.New("lucky star pool is not the canonical 13-prize pool")

// UpgradeLuckyStarMonthlyPrizesTx upgrades the Lucky Star period to the reviewed
// current November pool. It is idempotent and side-effect free apart from one
// revision bump plus its history row:
//
//   - a missing config is not seeded here (normalizeActivitiesTx owns seeding);
//   - a pool that is not the canonical 13-prize fingerprint is preserved, so GM
//     customisations and any later edit are never overwritten;
//   - an already-upgraded pool is a no-op;
//   - dates, price, first-rare pity target, account progress, claim counters,
//     inventory, balances and switches are untouched. Only Lottery.Prizes is
//     replaced, which is what makes the new weights take effect.
//
// The caller decides whether the migration is enabled for the current build and
// runs it inside the schema-normalisation transaction, so a crash cannot leave a
// half-written pool.
func UpgradeLuckyStarMonthlyPrizesTx(ctx context.Context, tx *sql.Tx, at time.Time, enabled bool) (bool, error) {
	if !enabled {
		return false, nil
	}
	cfg, err := readActivityConfigTx(ctx, tx, activities.LuckyStarID)
	if errors.Is(err, activities.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if cfg.Kind != "lottery" || cfg.Lottery == nil {
		return false, nil
	}
	if len(cfg.Lottery.Prizes) == len(activities.LuckyStarNovemberPrizes()) && hasLuckyMonthlyFingerprint(cfg.Lottery) {
		return false, nil // Already migrated; keep the revision stable across restarts.
	}
	if !cfg.ApplyLuckyStarNovemberPool() {
		return false, nil
	}
	if cfg.Revision >= 1<<63-1 {
		return false, activities.ErrRevisionConflict
	}
	cfg.Revision++
	if err := saveActivityConfigTx(ctx, tx, cfg, LuckyMonthlyMigrationActor, at); err != nil {
		return false, fmt.Errorf("save lucky monthly pool revision %d: %w", cfg.Revision, err)
	}
	return true, nil
}

// hasLuckyMonthlyFingerprint recognises the already-migrated pool so repeated
// starts do not bump the revision forever.
func hasLuckyMonthlyFingerprint(l *activities.LotteryRule) bool {
	if l == nil || len(l.Prizes) != len(activities.LuckyStarNovemberPrizes()) || l.RarePrizeID != "night-cat" {
		return false
	}
	want := map[string]uint32{}
	for _, p := range activities.LuckyStarNovemberPrizes() {
		want[p.ID] = p.Weight
	}
	for _, p := range l.Prizes {
		if want[p.ID] != p.Weight {
			return false
		}
	}
	return len(want) == len(l.Prizes)
}

// SeedLuckyStarMonthlyPool lets a caller preview/apply the reviewed pool on a
// freshly built default config; a new database is seeded directly from
// activities.DefaultConfigs(), which already carries the current prizes.
func SeedLuckyStarMonthlyPool(cfg *activities.Config) bool {
	if cfg == nil {
		return false
	}
	return cfg.ApplyLuckyStarNovemberPool()
}
