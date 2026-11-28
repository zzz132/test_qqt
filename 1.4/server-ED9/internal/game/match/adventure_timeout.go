package match

import (
	"fmt"
	"sort"
	"time"
)

// AdventureTimeLimit is the level-zero limit for each stage. Difficulty adds
// five minutes per level. Advancing starts a fresh limit; arbitrator migration
// during the same stage keeps its current deadline.
const AdventureTimeLimit = 25 * time.Minute

func (battle *AdventureBattle) Deadline() time.Time {
	_, deadline := battle.StageClock()
	return deadline
}

// StageClock identifies a timer even when two immediate transitions receive
// the same wall-clock timestamp on platforms with a coarse clock.
func (battle *AdventureBattle) StageClock() (uint64, time.Time) {
	if battle == nil {
		return 0, time.Time{}
	}
	battle.mu.Lock()
	defer battle.mu.Unlock()
	return battle.stageClockGeneration, battle.stageStartedAt.Add(battle.timeLimitLocked())
}

func (battle *AdventureBattle) timeLimitLocked() time.Duration {
	if battle.timeLimit > 0 {
		return battle.timeLimit
	}
	return AdventureTimeLimit + time.Duration(battle.difficulty)*5*time.Minute
}

// TimeLimit is the full limit for a new stage, not the previous stage's
// remaining time. Explicit event limits take precedence over difficulty.
func (battle *AdventureBattle) TimeLimit() time.Duration {
	if battle == nil {
		return 0
	}
	battle.mu.Lock()
	defer battle.mu.Unlock()
	return battle.timeLimitLocked()
}

// Event preparation may shorten a fresh battle before GAME_BEGIN is sent.
// An explicit event limit overrides the ordinary difficulty-based limit.
func (battle *AdventureBattle) ConfigureTimeLimit(limit time.Duration) error {
	if battle == nil || limit <= 0 || limit > AdventureTimeLimit {
		return fmt.Errorf("invalid adventure time limit")
	}
	battle.mu.Lock()
	defer battle.mu.Unlock()
	if battle.stageClockGeneration != 1 || battle.concluded || battle.stageCompleted {
		return fmt.Errorf("battle already advanced")
	}
	battle.timeLimit = limit
	return nil
}

// RemainingSeconds is sent to the native PVE rule whenever a scene starts.
// Round up the fractional second so a stage transition never displays zero
// before the authoritative deadline of the current stage.
func (battle *AdventureBattle) RemainingSeconds(now time.Time) uint32 {
	remaining := battle.Deadline().Sub(now)
	if remaining <= 0 {
		return 0
	}
	return uint32((remaining + time.Second - 1) / time.Second)
}

func (battle *AdventureBattle) deadlinePassedLocked(now time.Time) bool {
	return !battle.stageStartedAt.IsZero() && !now.Before(battle.stageStartedAt.Add(battle.timeLimitLocked()))
}

// ConcludeTimeout locks a loss for every current participant exactly once.
// A final objective cleared before the deadline has already locked victory;
// its ten-second loot grace must not turn that victory into a timeout loss.
func (battle *AdventureBattle) ConcludeTimeout(now time.Time) (AdventureFinalResolution, error) {
	if battle == nil {
		return AdventureFinalResolution{}, fmt.Errorf("adventure battle is nil")
	}
	battle.mu.Lock()
	defer battle.mu.Unlock()
	if battle.concluded || battle.finalVictoryPending || !battle.concludedAt.IsZero() || !battle.deadlinePassedLocked(now) {
		return AdventureFinalResolution{}, nil
	}
	results := make([]AdventureFinalPlayerResult, 0, len(battle.participants))
	for _, participant := range battle.participants {
		results = append(results, AdventureFinalPlayerResult{Participant: participant, Won: false})
	}
	sort.Slice(results, func(i, j int) bool { return results[i].Participant.PlayerID < results[j].Participant.PlayerID })
	battle.concluded = true
	battle.concludedAt = battle.stageStartedAt.Add(battle.timeLimitLocked())
	battle.finalVictoryPlayers = append([]AdventureFinalPlayerResult(nil), results...)
	return AdventureFinalResolution{NewlyConcluded: true, Players: results}, nil
}
