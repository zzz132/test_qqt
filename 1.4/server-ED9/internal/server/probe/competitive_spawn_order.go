package probe

import (
	"crypto/rand"
	"fmt"
	"io"
	"math/big"

	"qqtang/internal/game/battleengine"
	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
)

// randomizeCompetitiveSpawnRoster changes only this match's GAME_BEGIN order.
// Native free placement consumes that order directly, ignoring SpawnSeed; using
// the room's PlayerID-sorted roster therefore pins low IDs to the first cells.
// All subsequent consumers must share the returned roster, not shuffle again.
func randomizeCompetitiveSpawnRoster(selectedMap mapdata.CompetitiveMap, freeRule bool, participants []match.CompetitiveParticipant, entropy io.Reader) ([]match.CompetitiveParticipant, error) {
	result := append([]match.CompetitiveParticipant(nil), participants...)
	var groups [][]int
	mode := battleengine.NativeSpawnModeForMap(selectedMap, freeRule)
	if mode == battleengine.NativeSpawnTeams || mode == battleengine.NativeSpawnBunTeams || selectedMap.NativeRule == 13 {
		// Preserve the first-team/A and second-team/B binding. Tank also binds
		// its red/blue bases to this order even when the room uses free rules.
		teamGroups := make(map[byte]int)
		for index, participant := range result {
			group, exists := teamGroups[participant.TeamID]
			if !exists {
				group = len(groups)
				teamGroups[participant.TeamID] = group
				groups = append(groups, nil)
			}
			groups[group] = append(groups[group], index)
		}
	} else {
		slots := make([]int, len(result))
		for index := range slots {
			slots[index] = index
		}
		groups = append(groups, slots)
	}
	for _, slots := range groups {
		for remaining := len(slots); remaining > 1; remaining-- {
			chosen, err := rand.Int(entropy, big.NewInt(int64(remaining)))
			if err != nil {
				return nil, fmt.Errorf("randomize competitive spawn roster: %w", err)
			}
			left, right := slots[remaining-1], slots[int(chosen.Int64())]
			result[left], result[right] = result[right], result[left]
		}
	}
	return result, nil
}
