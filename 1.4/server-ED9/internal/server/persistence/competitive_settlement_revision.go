package persistence

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"qqtang/internal/protocol/game"
)

// ErrCompetitiveSettlementStale means nothing was committed. The caller may
// reload the profile/revision and re-project the same event with its unchanged
// trusted award policy. This is distinct from a successful event replay.
var ErrCompetitiveSettlementStale = errors.New("competitive settlement snapshot changed; reload and retry")

// Revisions are bookkeeping only: these triggers do not change legacy reward
// formulas, balances, quotas, or event keys. All profile changes (including
// Money-only updates), inventory mutations, and pet mutations invalidate old
// competitive projections. Existing accounts start at revision zero.
func ensureCompetitiveSettlementRevisions(ctx context.Context, tx *sql.Tx) error {
	for _, statement := range []string{
		`CREATE TABLE IF NOT EXISTS player_competitive_settlement_revisions (
			uin INTEGER PRIMARY KEY REFERENCES local_players(uin) ON DELETE CASCADE,
			revision INTEGER NOT NULL DEFAULT 0 CHECK (revision >= 0)
		)`,
		`INSERT INTO player_competitive_settlement_revisions(uin,revision)
		 SELECT uin,0 FROM local_players WHERE true ON CONFLICT(uin) DO NOTHING`,
		`CREATE TRIGGER IF NOT EXISTS competitive_revision_profile_insert AFTER INSERT ON local_players
		 BEGIN INSERT INTO player_competitive_settlement_revisions(uin,revision) VALUES(NEW.uin,0); END`,
		`CREATE TRIGGER IF NOT EXISTS competitive_revision_profile_update AFTER UPDATE ON local_players
		 BEGIN UPDATE player_competitive_settlement_revisions SET revision=revision+1 WHERE uin=NEW.uin; END`,
	} {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("normalize competitive settlement revisions: %w", err)
		}
	}
	// These identifiers are fixed internal schema names, never request input.
	for _, table := range []string{"player_inventory", "player_pets"} {
		for _, action := range []string{"INSERT", "UPDATE", "DELETE"} {
			where := "uin=NEW.uin"
			if action == "DELETE" {
				where = "uin=OLD.uin"
			} else if action == "UPDATE" {
				where = "uin=NEW.uin OR uin=OLD.uin"
			}
			statement := fmt.Sprintf(`CREATE TRIGGER IF NOT EXISTS competitive_revision_%s_%s AFTER %s ON %s
			 BEGIN UPDATE player_competitive_settlement_revisions SET revision=revision+1 WHERE %s; END`, table, action, action, table, where)
			if _, err := tx.ExecContext(ctx, statement); err != nil {
				return fmt.Errorf("normalize competitive %s revision trigger: %w", table, err)
			}
		}
	}
	return nil
}

// LoadCompetitiveSettlementProfile returns a profile consistent with its
// durable revision, including the separate inventory reads in Load. This
// avoids changing legacy Load behavior or holding a transaction while Load
// acquires the store's single connection. The revision is captured before any
// reads; monotonic triggers detect intervening mutations, including ABA edits.
func (store *PlayerStore) LoadCompetitiveSettlementProfile(ctx context.Context, uin uint32) (game.PlayerProfile, uint64, error) {
	if store == nil || store.db == nil || uin == 0 {
		return game.PlayerProfile{}, 0, fmt.Errorf("competitive settlement load requires a player store and non-zero UIN")
	}
	for attempt := 0; attempt < 8; attempt++ {
		var before, after uint64
		if err := store.db.QueryRowContext(ctx, `SELECT revision FROM player_competitive_settlement_revisions WHERE uin=?`, uin).Scan(&before); err != nil {
			return game.PlayerProfile{}, 0, err
		}
		profile, loadErr := store.Load(ctx, uin)
		if err := store.db.QueryRowContext(ctx, `SELECT revision FROM player_competitive_settlement_revisions WHERE uin=?`, uin).Scan(&after); err != nil {
			return game.PlayerProfile{}, 0, err
		}
		if before != after {
			continue
		}
		return profile, before, loadErr
	}
	return game.PlayerProfile{}, 0, fmt.Errorf("UIN %d: %w", uin, ErrCompetitiveSettlementStale)
}

func checkCompetitiveSettlementRevisionTx(ctx context.Context, tx *sql.Tx, uin uint32, expected uint64) error {
	var actual uint64
	if err := tx.QueryRowContext(ctx, `SELECT revision FROM player_competitive_settlement_revisions WHERE uin=?`, uin).Scan(&actual); err != nil {
		return err
	}
	if actual != expected {
		return fmt.Errorf("UIN %d: %w", uin, ErrCompetitiveSettlementStale)
	}
	return nil
}
