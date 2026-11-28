package persistence

import (
	"context"
	"strings"
	"time"

	"qqtang/internal/game/petplan"
)

var petCodexCollectionPlan = petplan.CodexCollection()

// The acquisition trigger records the first adoption permanently. The first
// midnight after adoption and the rollout cutoff both have to pass. Reading
// that immutable history also gives retries the correct settlement day.
func petCodexCollectionAt(ctx context.Context, query petCodexQuery, uin uint32, now time.Time) (map[uint32]bool, error) {
	local := now.In(petCodexBeijing)
	midnight := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, petCodexBeijing)
	args := []any{midnight.Unix(), petCodexDayKey(now), uin, now.Unix()}
	for _, pet := range petCodexCollectionPlan {
		args = append(args, pet.PetTypeID)
	}
	placeholders := strings.Repeat("?,", len(petCodexCollectionPlan)-1) + "?"
	rows, err := query.QueryContext(ctx, `SELECT pet_type_id, acquired_unix < ? AND first_effective_day <= ?
		FROM player_pet_codex CROSS JOIN pet_codex_collection_policy
		WHERE uin = ? AND acquired_unix <= ? AND pet_type_id IN (`+placeholders+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	states := make(map[uint32]bool)
	for rows.Next() {
		var petTypeID uint32
		var active bool
		if err := rows.Scan(&petTypeID, &active); err != nil {
			return nil, err
		}
		states[petTypeID] = active
	}
	return states, rows.Err()
}

func addPetCodexCollectionBonuses(ctx context.Context, query petCodexQuery, uin uint32, now time.Time, bonuses map[string]uint32) (map[string]uint32, error) {
	states, err := petCodexCollectionAt(ctx, query, uin, now)
	if err != nil {
		return nil, err
	}
	for _, pet := range petCodexCollectionPlan {
		if states[pet.PetTypeID] {
			for _, bonus := range pet.Bonuses {
				bonuses[bonus.Target] += petplan.EffectiveCodexBasisPoints(bonus.Target, bonus.BasisPoints)
			}
		}
	}
	return bonuses, nil
}
