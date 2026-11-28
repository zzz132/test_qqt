package persistence

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"qqtang/internal/protocol/game"
)

// PetGrowth is derived from a server-owned round clock, never a client reward.
type PetGrowth struct {
	MatchTasks *MatchTaskPlan
	PetID      uint32
	Experience uint32
	Thresholds []uint32
	// One point for an authoritative victory, committed with its match event.
	VictoryMood     bool
	CodexMaterials  map[uint32]uint32
	MaterialEffects map[uint32]PetRewardBonus
	IntimacyEffect  PetRewardBonus
	// Non-zero only for a completed competitive room (loss/draw/win = 1/2/3).
	MarriageBase uint32
	CodexAt      time.Time
	// RoomClaim is set only on a room-wide terminal batch. It is written as a
	// credential inside the same transaction; departures/activities leave it nil.
	RoomClaim *RoomSettlementClaim
	// NewbieAward is a prepared point entitlement, written as committed in the
	// same transaction as the final adventure reward.
	NewbieAward *NewbiePointAward
}

// PetRewardBonus is captured from an authoritative active pet and its learned
// skills, never from the client's settlement packet. Intimacy stores raw BPS;
// only its fixed percentage is divided by five at the actual reward boundary.
type PetRewardBonus struct {
	BasisPoints   int64
	DoubleApplied bool
	DoubleChance  uint32
	Prohibited    bool
	// Captured distinguishes an authoritative no-pet snapshot from a departed
	// adventure participant reconstructed later from durable reward escrow.
	Captured bool
}

func applyPetGrowthTx(ctx context.Context, tx *sql.Tx, uin uint32, growth PetGrowth) error {
	if growth.PetID == 0 || (growth.Experience == 0 && !growth.VictoryMood) {
		return nil
	}
	if growth.Experience != 0 {
		if err := validatePetExperienceThresholds(growth.Thresholds); err != nil {
			return err
		}
	}
	pet, err := readPetTx(ctx, tx, uin, growth.PetID)
	if errors.Is(err, ErrPetNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if pet.PetState != game.PetStateActive {
		return nil
	}
	if growth.Experience != 0 {
		pet.PetExperience = boundedAddUint32(pet.PetExperience, growth.Experience, growth.Thresholds[len(growth.Thresholds)-1])
		pet.PetLevel = petLevelForExperience(pet.PetExperience, growth.Thresholds)
	}
	if growth.VictoryMood && pet.PetMood < game.PetMaxMood {
		pet.PetMood++
	}
	_, err = tx.ExecContext(ctx, `UPDATE player_pets SET experience = ?, level = ?, mood = ? WHERE uin = ? AND pet_id = ?`, pet.PetExperience, pet.PetLevel, pet.PetMood, uin, pet.PetID)
	return err
}

// AdvanceActivePetCare receives only elapsed ONLINE time. Remainders survive
// logout, but no offline wall-clock timestamp is persisted or charged.
func (store *PlayerStore) AdvanceActivePetCare(ctx context.Context, uin uint32, elapsedMS int64) (bool, error) {
	if elapsedMS <= 0 {
		return false, nil
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var id uint32
	err = tx.QueryRowContext(ctx, `SELECT pet_id FROM player_pets WHERE uin = ? AND state = ?`, uin, game.PetStateActive).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	pet, err := readPetTx(ctx, tx, uin, id)
	if err != nil {
		return false, err
	}
	var hunger, mood int64
	err = tx.QueryRowContext(ctx, `SELECT hunger_ms, mood_ms FROM pet_care_clock WHERE pet_id = ?`, id).Scan(&hunger, &mood)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	// Bound each advance to a duration representable by time.Duration.
	if elapsedMS > 9223372036854 {
		return false, fmt.Errorf("pet care interval overflows")
	}
	hunger += elapsedMS
	mood += elapsedMS
	subtract := func(value uint32, amount int64) uint32 {
		if amount >= int64(value) {
			return 0
		}
		return value - uint32(amount)
	}
	loyalty := subtract(pet.PetLoyalty, hunger/20000)
	nextMood := uint16(subtract(uint32(pet.PetMood), mood/40000))
	changed := loyalty != pet.PetLoyalty || nextMood != pet.PetMood
	if _, err = tx.ExecContext(ctx, `INSERT INTO pet_care_clock(pet_id,hunger_ms,mood_ms) VALUES(?,?,?) ON CONFLICT(pet_id) DO UPDATE SET hunger_ms=excluded.hunger_ms,mood_ms=excluded.mood_ms`, id, hunger%20000, mood%40000); err != nil {
		return false, err
	}
	if changed {
		if _, err = tx.ExecContext(ctx, `UPDATE player_pets SET loyalty=?, mood=? WHERE pet_id=? AND uin=?`, loyalty, nextMood, id, uin); err != nil {
			return false, err
		}
	}
	return changed, tx.Commit()
}
