package match

import "fmt"

// Freeze once before GAME_BEGIN. Difficulty does not alter the original NPC
// reward table: its explicit experience bonus is applied at settlement only.
func (battle *AdventureBattle) SetDifficulty(level byte) error {
	battle.mu.Lock()
	defer battle.mu.Unlock()
	if level > 9 || battle.difficultyFrozen {
		return fmt.Errorf("adventure difficulty invalid or already frozen")
	}
	battle.difficulty, battle.difficultyFrozen = level, true
	return nil
}

func (battle *AdventureBattle) Difficulty() byte {
	if battle == nil {
		return 0
	}
	battle.mu.Lock()
	defer battle.mu.Unlock()
	return battle.difficulty
}
