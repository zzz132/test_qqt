package probe

import (
	"crypto/rand"
	"fmt"
	"io"
	"math/big"

	"qqtang/internal/protocol/game"
)

// The native PVE initializer at Client 0x608FAC calls 0x5B6E07. Its loop
// assigns consecutive free-pool cells to GAME_BEGIN.Players in wire order,
// independently of SpawnSeed and staff identity. Shuffle only that wire array;
// authoritative participant IDs, room seats and reward ownership do not move.
func randomizeAdventureGamePlayers(players []game.PlayerGameInfo, entropy io.Reader) ([]game.PlayerGameInfo, error) {
	result := append([]game.PlayerGameInfo(nil), players...)
	for remaining := len(result); remaining > 1; remaining-- {
		chosen, err := rand.Int(entropy, big.NewInt(int64(remaining)))
		if err != nil {
			return nil, fmt.Errorf("randomize adventure spawn roster: %w", err)
		}
		index := int(chosen.Int64())
		result[remaining-1], result[index] = result[index], result[remaining-1]
	}
	return result, nil
}
