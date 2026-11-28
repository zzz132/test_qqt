package match

// MaxAdventureBaseScore limits each player's combined kill, rescue and pickup
// scores across the whole adventure route, before outcome and reward bonuses.
const MaxAdventureBaseScore uint32 = 400000

// adventureBaseScoreAward consumes only the score allowance. Callers still
// record the event, its count, stage progress and collected items at the cap.
// Statistics travel with the player across stages of the same battle.
func adventureBaseScoreAward(statistics AdventurePlayerStatistics, score uint32) uint32 {
	total := uint64(statistics.KillScore) + uint64(statistics.RescueScore) + uint64(statistics.RewardScore)
	if total >= uint64(MaxAdventureBaseScore) {
		return 0
	}
	remaining := MaxAdventureBaseScore - uint32(total)
	if score > remaining {
		return remaining
	}
	return score
}
