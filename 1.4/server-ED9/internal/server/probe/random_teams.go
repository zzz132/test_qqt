package probe

import (
	"crypto/rand"
	"fmt"
	"io"
	"math/big"

	"qqtang/internal/game/match"
)

// A fresh Fisher-Yates shuffle makes balanced teams without using lobby colors.
// Shuffle a copy so failures cannot partly mutate the caller's roster.
func randomCompetitiveTeams(players []match.CompetitiveParticipant, entropy io.Reader) ([]match.CompetitiveParticipant, error) {
	if len(players) < 2 || len(players)%2 != 0 || len(players) > 8 {
		return nil, fmt.Errorf("random teams require an even number of human players, at least two: participants=%d", len(players))
	}
	if entropy == nil {
		return nil, fmt.Errorf("random teams require entropy")
	}
	result := append([]match.CompetitiveParticipant(nil), players...)
	for i := len(result) - 1; i > 0; i-- {
		j, err := rand.Int(entropy, big.NewInt(int64(i+1)))
		if err != nil {
			return nil, fmt.Errorf("shuffle teams: %w", err)
		}
		result[i], result[j.Int64()] = result[j.Int64()], result[i]
	}
	for i := range result {
		result[i].TeamID = byte(1 + i/(len(result)/2))
	}
	return result, nil
}
