package match

import "time"

// AdventurePenaltyMultipliers uses only authoritative server intervals. The
// base is the ordinary courage award, before deductions and with its bonuses.
func AdventureExperiencePenaltyMultiplier(elapsedMS uint32) uint32 {
	if elapsedMS >= 35000 {
		return 0
	}
	if elapsedMS >= 30000 {
		return 1
	}
	return 10 * (1 + (29999-elapsedMS)/5000)
}

func AdventureCouragePenaltyMultiplier(shortestCompletedStageMS uint32) uint32 {
	if shortestCompletedStageMS == 0 || shortestCompletedStageMS >= 11000 {
		return 0
	}
	// Zero means no completed stage. A real completion at five seconds or
	// faster takes the strongest stage penalty, including exactly 5000 ms.
	if shortestCompletedStageMS <= 5000 {
		return 100
	}
	if shortestCompletedStageMS >= 9000 {
		return 1
	}
	if shortestCompletedStageMS >= 7000 {
		return 10
	}
	return 30
}

// Ordinary adventure XP uses the original courage award for either outcome.
// Winners below 35 seconds take the short-match penalty instead of this award.
// The clock spans the complete journey. Thresholds are inclusive and a new
// battle always starts with a fresh clock; stage changes never reset it.
// No long-journey duration grants additional experience. Keep the existing
// short-run reduction independently of the removed 10/25/50/80-minute gains.
func AdventureExperienceTimePercent(elapsedMS uint32) uint32 {
	if elapsedMS < 40000 {
		return 30
	}
	return 100
}

func (battle *AdventureBattle) recordStageCompletionLocked(now time.Time) {
	if !battle.stageCompletedAt.IsZero() {
		return
	}
	start := battle.stageStartedAt
	if start.IsZero() {
		start = battle.startedAt
	}
	if start.IsZero() {
		return
	}
	battle.stageCompletedAt = now
	battle.completedStages = saturatingIncrement(battle.completedStages, 1)
	elapsed := now.Sub(start).Milliseconds()
	if elapsed < 1 {
		elapsed = 1
	}
	if elapsed > int64(^uint32(0)) {
		elapsed = int64(^uint32(0))
	}
	ms := uint32(elapsed)
	if battle.shortestCompletedStageMS == 0 || ms < battle.shortestCompletedStageMS {
		battle.shortestCompletedStageMS = ms
	}
}

// FreezeFinalDoorwayClock covers legacy stages without an NPC-count rule.
// Repeated doorway requests never reset or extend the objective interval.
func (battle *AdventureBattle) FreezeFinalDoorwayClock() {
	if battle == nil {
		return
	}
	battle.mu.Lock()
	defer battle.mu.Unlock()
	battle.recordStageCompletionLocked(time.Now())
	if battle.concludedAt.IsZero() {
		battle.concludedAt = battle.stageCompletedAt
	}
	if !battle.concluded && !battle.stageCompletedAt.IsZero() {
		battle.freezeFinalWinnersLocked()
	}
}

func (battle *AdventureBattle) ShortestCompletedStageMilliseconds() uint32 {
	if battle == nil {
		return 0
	}
	battle.mu.Lock()
	defer battle.mu.Unlock()
	return battle.shortestCompletedStageMS
}

func (battle *AdventureBattle) FreezeCompletedStageClock() {
	if battle == nil {
		return
	}
	battle.mu.Lock()
	defer battle.mu.Unlock()
	battle.recordStageCompletionLocked(time.Now())
}

// The final objective captures winners before loot grace. A later disconnect
// does not turn a captured winner into a loss.
func (battle *AdventureBattle) FinalVictoryWon(playerID uint16) bool {
	if battle == nil {
		return false
	}
	battle.mu.Lock()
	defer battle.mu.Unlock()
	for _, result := range battle.finalVictoryPlayers {
		if result.Participant.PlayerID == playerID {
			return result.Won
		}
	}
	return false
}

// AuthoritativeFinalResults cannot be created by a client's GAME_OVER table.
// Doorway validation and battle-owned death/objective state are the authority.
func (battle *AdventureBattle) AuthoritativeFinalResults() ([]AdventureFinalPlayerResult, bool) {
	if battle == nil {
		return nil, false
	}
	battle.mu.Lock()
	defer battle.mu.Unlock()
	if battle.finalVictoryPending {
		return nil, false
	}
	if !battle.concluded && battle.concludedAt.IsZero() {
		return nil, false
	}
	if len(battle.finalVictoryPlayers) != 0 {
		return append([]AdventureFinalPlayerResult(nil), battle.finalVictoryPlayers...), true
	}
	doorwayWon := !battle.stageCompletedAt.IsZero() && !battle.concluded
	results := make([]AdventureFinalPlayerResult, 0, len(battle.participants))
	for _, participant := range battle.participants {
		results = append(results, AdventureFinalPlayerResult{Participant: participant, Won: doorwayWon})
	}
	return results, true
}
