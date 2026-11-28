package persistence

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"qqtang/internal/game/petplan"
)

func hasPetIntimacySnapshot(pet PetRewardBonus) bool {
	return pet.Captured || pet.BasisPoints != 0 || pet.DoubleApplied || pet.DoubleChance != 0
}

// A departed spouse can be finalized from durable adventure escrow after a
// restart. Preserve their last server snapshot rather than reading a later pet.
func rememberAdventurePetIntimacyTx(ctx context.Context, tx *sql.Tx, nonce string, rewards []AdventureReward, snapshots []map[uint32]PetGrowth) error {
	if len(snapshots) == 0 {
		return nil
	}
	for _, reward := range rewards {
		pet := snapshots[0][reward.UIN].IntimacyEffect
		if !hasPetIntimacySnapshot(pet) {
			continue
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO adventure_pet_intimacy_snapshots(run_nonce,game_id,uin,raw_bps,doubled,double_chance) VALUES(?,?,?,?,?,?)
			ON CONFLICT(run_nonce,game_id,uin) DO UPDATE SET raw_bps=excluded.raw_bps,doubled=excluded.doubled,double_chance=excluded.double_chance`,
			nonce, reward.GameID, reward.UIN, pet.BasisPoints, pet.DoubleApplied, pet.DoubleChance); err != nil {
			return err
		}
	}
	return nil
}

func recoverAdventurePetIntimacyTx(ctx context.Context, tx *sql.Tx, nonce string, gameID, uin uint32, growth PetGrowth) (PetGrowth, error) {
	if hasPetIntimacySnapshot(growth.IntimacyEffect) {
		return growth, nil
	}
	err := tx.QueryRowContext(ctx, `SELECT raw_bps,doubled,double_chance FROM adventure_pet_intimacy_snapshots WHERE run_nonce=? AND game_id=? AND uin=?`,
		nonce, gameID, uin).Scan(&growth.IntimacyEffect.BasisPoints, &growth.IntimacyEffect.DoubleApplied, &growth.IntimacyEffect.DoubleChance)
	if errors.Is(err, sql.ErrNoRows) {
		return growth, nil
	}
	growth.IntimacyEffect.Captured = err == nil
	return growth, err
}

func applyPetMarriageBonusTx(ctx context.Context, tx *sql.Tx, marriage Marriage, base uint32, firstPet, secondPet PetRewardBonus, at time.Time) (uint32, error) {
	first, err := petCodexBonusesQuery(ctx, tx, marriage.UIN, at)
	if err != nil {
		return 0, err
	}
	second, err := petCodexBonusesQuery(ctx, tx, marriage.SpouseUIN, at)
	if err != nil {
		return 0, err
	}
	// Each spouse's codex and carried pet add on the same original base.
	// The shared marriage uses the stronger combined rate only once.
	bps := max(int64(first["亲密"])+firstPet.BasisPoints/5, int64(second["亲密"])+secondPet.BasisPoints/5)
	if base == 0 {
		return 0, nil
	}
	var remainder uint32
	err = tx.QueryRowContext(ctx, `SELECT remainder FROM pet_codex_marriage_remainders WHERE marriage_id=?`, marriage.ID).Scan(&remainder)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	// Shared chance is also taken once. Two 3% books must not turn into two
	// independent rolls (~5.91%); ties use the canonical first spouse's roll.
	proc := firstPet.DoubleApplied
	if secondPet.DoubleChance > firstPet.DoubleChance {
		proc = secondPet.DoubleApplied
	}
	value, remainder := petplan.RewardWithRemainder(base, bps, proc, remainder)
	_, err = tx.ExecContext(ctx, `INSERT INTO pet_codex_marriage_remainders(marriage_id,remainder) VALUES(?,?)
		ON CONFLICT(marriage_id) DO UPDATE SET remainder=excluded.remainder`, marriage.ID, remainder)
	return value, err
}

// Both modes reserve an immutable intimacy award alongside the match event.
// The existing bounded worker delivers it, with the same replay/crash guards.
func enqueueMatchMarriageRewardTx(ctx context.Context, tx *sql.Tx, nonce string, gameID uint32, marriage Marriage, base uint32, first, second PetGrowth, at time.Time) error {
	if !first.CodexAt.IsZero() {
		at = first.CodexAt
	}
	if !second.CodexAt.IsZero() && (first.CodexAt.IsZero() || second.CodexAt.Before(at)) {
		at = second.CodexAt
	}
	var active int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM player_timed_effects WHERE uin IN (?,?) AND effect_kind=? AND expires_unix>?`,
		marriage.UIN, marriage.SpouseUIN, TimedEffectLoveCard, at.Unix()).Scan(&active); err != nil {
		return err
	}
	delta := base
	if active > 0 {
		delta *= 2
	}
	delta, err := applyPetMarriageBonusTx(ctx, tx, marriage, delta, first.IntimacyEffect, second.IntimacyEffect, at)
	if err != nil {
		return err
	}
	if delta == 0 {
		return nil
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO adventure_marriage_rewards
		(run_nonce,game_id,marriage_id,uin,spouse_uin,delta,captured_unix) VALUES(?,?,?,?,?,?,?)`,
		nonce, gameID, marriage.ID, marriage.UIN, marriage.SpouseUIN, delta, at.Unix())
	return err
}

func enqueueCompetitiveMarriageRewardsTx(ctx context.Context, tx *sql.Tx, nonce string, growth map[uint32]PetGrowth, stageIDs map[uint32]uint32, at time.Time) error {
	if nonce == "" {
		return nil
	}
	for uin, first := range growth {
		if first.MarriageBase == 0 {
			continue
		}
		if first.MarriageBase > 3 {
			return fmt.Errorf("invalid marriage outcome for UIN %d", uin)
		}
		marriage, err := loadMarriageQuery(ctx, tx, uin)
		if errors.Is(err, ErrMarriageNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		second, ok := growth[marriage.SpouseUIN]
		if !ok || second.MarriageBase == 0 || uin >= marriage.SpouseUIN {
			continue
		}
		if second.MarriageBase > 3 {
			return fmt.Errorf("invalid spouse outcome for UIN %d", marriage.SpouseUIN)
		}
		gameID := stageIDs[uin]
		if gameID == 0 || stageIDs[marriage.SpouseUIN] != gameID {
			continue
		}
		if err := enqueueMatchMarriageRewardTx(ctx, tx, nonce, gameID, marriage, (first.MarriageBase+second.MarriageBase)/2, first, second, at); err != nil {
			return err
		}
	}
	return nil
}
