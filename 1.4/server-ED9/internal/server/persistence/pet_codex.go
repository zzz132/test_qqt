package persistence

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"sort"
	"time"

	"qqtang/internal/game/petplan"
	"qqtang/internal/protocol/game"
)

// SPetCodexEntry describes one of the currently configured S-rank pets.
// Acquired means the account has ever owned the pet, even if it was released.
// Kept for the previous client's acquisition-only S-rank view.
type SPetCodexEntry struct {
	CardItemID uint16
	PetTypeID  uint32
	Name       string
	Acquired   bool
}

func (store *PlayerStore) ListSPetCodex(ctx context.Context, uin uint32) ([]SPetCodexEntry, error) {
	if store == nil || store.db == nil || uin == 0 {
		return nil, fmt.Errorf("S pet codex requires a player store and non-zero UIN")
	}
	rows, err := store.db.QueryContext(ctx,
		`SELECT pet_type_id FROM player_pet_codex WHERE uin = ?`, uin)
	if err != nil {
		return nil, fmt.Errorf("load pet codex for UIN %d: %w", uin, err)
	}
	defer rows.Close()
	acquired := make(map[uint32]bool)
	for rows.Next() {
		var petTypeID uint32
		if err := rows.Scan(&petTypeID); err != nil {
			return nil, fmt.Errorf("scan pet codex for UIN %d: %w", uin, err)
		}
		acquired[petTypeID] = true
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate pet codex for UIN %d: %w", uin, err)
	}
	plan := petplan.BossPoolByRank(petplan.RankS)
	entries := make([]SPetCodexEntry, 0, len(plan))
	for _, pet := range plan {
		entries = append(entries, SPetCodexEntry{
			CardItemID: pet.CardItemID, PetTypeID: pet.PetTypeID,
			Name: pet.Name, Acquired: acquired[pet.PetTypeID],
		})
	}
	return entries, nil
}

type PetCodexEntry struct {
	petplan.CodexPet
	Acquired  bool
	Activated bool
	Pending   bool
}

func (store *PlayerStore) ListPetCodex(ctx context.Context, uin uint32) ([]PetCodexEntry, error) {
	return store.ListPetCodexAt(ctx, uin, time.Now())
}

func (store *PlayerStore) ListPetCodexAt(ctx context.Context, uin uint32, now time.Time) ([]PetCodexEntry, error) {
	if store == nil || store.db == nil || uin == 0 {
		return nil, fmt.Errorf("pet codex requires a player store and non-zero UIN")
	}
	return listPetCodexQuery(ctx, store.db, uin, now, petplan.AllCodex())
}

func listPetCodexQuery(ctx context.Context, query petCodexQuery, uin uint32, now time.Time, plan []petplan.CodexPet) ([]PetCodexEntry, error) {
	rows, err := query.QueryContext(ctx, `SELECT pet_type_id, 0, '' FROM player_pet_codex WHERE uin = ?
		UNION ALL SELECT pet_type_id, 1, effective_day FROM player_pet_codex_activations WHERE uin = ?`, uin, uin)
	if err != nil {
		return nil, fmt.Errorf("load pet codex: %w", err)
	}
	defer rows.Close()
	acquired, activated, pending := make(map[uint32]bool), make(map[uint32]bool), make(map[uint32]bool)
	day := petCodexDayKey(now)
	for rows.Next() {
		var petTypeID uint32
		var released bool
		var effectiveDay string
		if err := rows.Scan(&petTypeID, &released, &effectiveDay); err != nil {
			return nil, err
		}
		acquired[petTypeID] = true
		if released {
			activated[petTypeID] = effectiveDay == "" || effectiveDay <= day
			pending[petTypeID] = effectiveDay != "" && effectiveDay > day
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var collection map[uint32]bool
	for _, pet := range plan {
		if petplan.IsPreviewCard(pet.CardItemID) {
			collection, err = petCodexCollectionAt(ctx, query, uin, now)
			if err != nil {
				return nil, err
			}
			break
		}
	}
	entries := make([]PetCodexEntry, 0, len(plan))
	for _, pet := range plan {
		for i := range pet.Bonuses {
			pet.Bonuses[i].BasisPoints = petplan.EffectiveCodexBasisPoints(pet.Bonuses[i].Target, pet.Bonuses[i].BasisPoints)
		}
		entry := PetCodexEntry{CodexPet: pet, Acquired: acquired[pet.PetTypeID], Activated: activated[pet.PetTypeID], Pending: pending[pet.PetTypeID]}
		if petplan.IsPreviewCard(pet.CardItemID) {
			entry.Activated, entry.Acquired = collection[pet.PetTypeID]
			entry.Pending = entry.Acquired && !entry.Activated
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

// ReadPetCodexSnapshot reads ownership and the durable daily bonuses from one
// SQLite read transaction. Page retransmission must reuse this result rather
// than rereading account state between packets. Daily initialization retains
// the existing next-day activation/settlement semantics.
func (store *PlayerStore) ReadPetCodexSnapshot(ctx context.Context, uin uint32, now time.Time) ([]PetCodexEntry, PetCodexDailySnapshot, error) {
	return store.ReadPetCodexSnapshotForCatalog(ctx, uin, now, petplan.AllCodex())
}

func (store *PlayerStore) ReadPetCodexSnapshotForCatalog(ctx context.Context, uin uint32, now time.Time, catalog []petplan.CodexPet) ([]PetCodexEntry, PetCodexDailySnapshot, error) {
	if _, err := store.PetCodexDailySnapshotAt(ctx, uin, now); err != nil {
		return nil, PetCodexDailySnapshot{}, err
	}
	tx, err := store.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, PetCodexDailySnapshot{}, err
	}
	defer tx.Rollback()
	snapshot, err := loadPetCodexDaily(ctx, tx, uin, petCodexDayKey(now))
	if err != nil {
		return nil, PetCodexDailySnapshot{}, err
	}
	entries, err := listPetCodexQuery(ctx, tx, uin, now, catalog)
	if err != nil {
		return nil, PetCodexDailySnapshot{}, err
	}
	if err := tx.Commit(); err != nil {
		return nil, PetCodexDailySnapshot{}, err
	}
	return entries, snapshot, nil
}

func petCodexBonusesQuery(ctx context.Context, query petCodexQuery, uin uint32, now time.Time) (map[string]uint32, error) {
	snapshot, err := petCodexDailySnapshotTx(ctx, query, uin, now)
	if err != nil {
		return nil, err
	}
	return addPetCodexCollectionBonuses(ctx, query, uin, now, snapshot.Bonuses())
}

func (store *PlayerStore) PetCodexBonuses(ctx context.Context, uin uint32) (map[string]uint32, error) {
	return store.PetCodexBonusesAt(ctx, uin, time.Now())
}

func (store *PlayerStore) PetCodexBonusesAt(ctx context.Context, uin uint32, now time.Time) (map[string]uint32, error) {
	snapshot, err := store.PetCodexDailySnapshotAt(ctx, uin, now)
	if err != nil {
		return nil, err
	}
	return addPetCodexCollectionBonuses(ctx, store.db, uin, now, snapshot.Bonuses())
}

// Material fractions are carried per account AND material type. A +1% reward
// on single-item pickups eventually pays an item, without converting cheap
// materials into a fractional credit for rare ones. The event claim, fraction
// update and inventory grant all share the match settlement transaction.
func applyPetCodexMaterialsTx(ctx context.Context, tx *sql.Tx, uin uint32, profile game.PlayerProfile, quantities map[uint32]uint32, now time.Time) (game.PlayerProfile, error) {
	return applyPetMaterialBonusesTx(ctx, tx, uin, profile, quantities, nil, now)
}

func applyPetMaterialBonusesTx(ctx context.Context, tx *sql.Tx, uin uint32, profile game.PlayerProfile, quantities map[uint32]uint32, pets map[uint32]PetRewardBonus, now time.Time) (game.PlayerProfile, error) {
	bonuses, err := petCodexBonusesQuery(ctx, tx, uin, now)
	if err != nil {
		return profile, err
	}
	bps := bonuses["材料"]
	if bps == 0 && len(pets) == 0 {
		return profile, nil
	}
	profile.Inventory = append([]game.ItemInfo(nil), profile.Inventory...)
	ids := make([]uint32, 0, len(quantities))
	for id, quantity := range quantities {
		if quantity != 0 {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	for _, id := range ids {
		if id == 0 || id > math.MaxUint16 {
			return profile, fmt.Errorf("invalid codex material ID %d", id)
		}
		var remainder uint32
		err := tx.QueryRowContext(ctx, `SELECT remainder FROM pet_codex_material_remainders WHERE uin = ? AND item_id = ?`, uin, id).Scan(&remainder)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return profile, err
		}
		pet := pets[id]
		grant, nextRemainder := petplan.RewardWithRemainder(quantities[id], int64(bps)+pet.BasisPoints, pet.DoubleApplied, remainder)
		if pet.Prohibited {
			grant, nextRemainder = 0, remainder
		}
		found := false
		for i := range profile.Inventory {
			item := &profile.Inventory[i]
			if uint32(item.ItemID) != id {
				continue
			}
			found = true
			if uint64(item.NumOfItem) < uint64(quantities[id]) {
				return profile, fmt.Errorf("codex material %d is absent from the projected reward", id)
			}
			previous := uint64(item.NumOfItem) - uint64(quantities[id])
			if item.NumOfItem == math.MaxUint32 {
				// The raw projection may already have saturated. Do not let a
				// negative rate remove any pre-existing inventory at this boundary.
				var stored uint64
				err := tx.QueryRowContext(ctx, `SELECT quantity FROM player_inventory WHERE uin=? AND item_id=?`, uin, id).Scan(&stored)
				if err != nil && !errors.Is(err, sql.ErrNoRows) {
					return profile, err
				}
				if stored+uint64(quantities[id]) > math.MaxUint32 {
					previous = stored
				}
			}
			next := previous + uint64(grant)
			if next > math.MaxUint32 {
				next = math.MaxUint32
			}
			item.NumOfItem = uint32(next)
			break
		}
		if !found {
			return profile, fmt.Errorf("codex material %d has no collected inventory entry", id)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO pet_codex_material_remainders(uin, item_id, remainder) VALUES(?, ?, ?)
			ON CONFLICT(uin, item_id) DO UPDATE SET remainder = excluded.remainder`, uin, id, nextRemainder); err != nil {
			return profile, err
		}
	}
	return profile, nil
}

func applyPetCodexMarriageBonusTx(ctx context.Context, tx *sql.Tx, marriage Marriage, base uint32, now time.Time) (uint32, error) {
	return applyPetMarriageBonusTx(ctx, tx, marriage, base, PetRewardBonus{}, PetRewardBonus{}, now)
}
