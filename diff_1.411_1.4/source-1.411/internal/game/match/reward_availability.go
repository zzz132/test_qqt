package match

import (
	"sync"
	"time"
)

// RewardAvailability belongs to one authenticated participant in one match.
// Transport observations grant bounded future leases, never credit past gaps.
// It has no callbacks and never acquires session, room, or battle locks.
type RewardAvailability struct {
	mu         sync.Mutex
	spans      []rewardAvailableSpan
	proofAfter time.Time
}

type rewardAvailableSpan struct{ start, end time.Time }

const maxRewardAvailabilitySpans = 4096

func (a *RewardAvailability) Refresh(now, until time.Time) { a.RefreshProof(now, until, now) }

func (a *RewardAvailability) RefreshProof(now, until, proof time.Time) {
	if a == nil || !until.After(now) {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if proof.Before(a.proofAfter) {
		return
	}
	if len(a.spans) != 0 {
		last := &a.spans[len(a.spans)-1]
		if now.Before(last.start) {
			return
		}
		if !now.After(last.end) {
			if until.After(last.end) {
				last.end = until
			}
			return
		}
	}
	if len(a.spans) < maxRewardAvailabilitySpans {
		a.spans = append(a.spans, rewardAvailableSpan{now, until})
	}
}

func (a *RewardAvailability) Suspend(now time.Time) {
	if a == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.spans) != 0 {
		last := &a.spans[len(a.spans)-1]
		if !now.Before(last.start) && now.Before(last.end) {
			last.end = now
		}
	}
}

func (a *RewardAvailability) BeginStage(now time.Time) {
	if a == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.spans) != 0 {
		last := &a.spans[len(a.spans)-1]
		if !now.Before(last.start) && now.Before(last.end) {
			last.end = now
		}
	}
	a.proofAfter = now
}

func (a *RewardAvailability) ProofCurrent(at time.Time) bool {
	if a == nil {
		return true
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return !at.Before(a.proofAfter)
}

func (a *RewardAvailability) Allows(at time.Time) bool {
	if a == nil {
		return true
	} // Unconfigured rule-only battles retain legacy behavior.
	a.mu.Lock()
	defer a.mu.Unlock()
	for i := len(a.spans) - 1; i >= 0; i-- {
		span := a.spans[i]
		if !at.Before(span.start) {
			return at.Before(span.end)
		}
	}
	return false
}

func (a *RewardAvailability) Duration(start, end time.Time) time.Duration {
	if !end.After(start) {
		return 0
	}
	if a == nil {
		return end.Sub(start)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	var result time.Duration
	for _, span := range a.spans {
		lo, hi := span.start, span.end
		if lo.Before(start) {
			lo = start
		}
		if hi.After(end) {
			hi = end
		}
		if hi.After(lo) {
			result += hi.Sub(lo)
		}
	}
	return result
}

// EnableRewardAvailability must run before publishing the battle. Separate
// windows prevent a healthy host from granting a missing secondary rewards.
func (battle *AdventureBattle) EnableRewardAvailability() {
	battle.mu.Lock()
	defer battle.mu.Unlock()
	if battle.rewardAvailability != nil {
		return
	}
	battle.rewardAvailability = make(map[uint16]*RewardAvailability, len(battle.participants))
	for id := range battle.participants {
		battle.rewardAvailability[id] = &RewardAvailability{}
	}
}

func (battle *AdventureBattle) RewardAvailability(playerID uint16) *RewardAvailability {
	battle.mu.Lock()
	defer battle.mu.Unlock()
	return battle.rewardAvailability[playerID]
}

func (battle *CompetitiveBattle) EnableRewardAvailability() {
	battle.mu.Lock()
	defer battle.mu.Unlock()
	if battle.rewardAvailability != nil {
		return
	}
	battle.rewardAvailability = make(map[uint16]*RewardAvailability, len(battle.participants))
	battle.rewardKills = make(map[uint16]uint32)
	battle.rewardRescues = make(map[uint16]uint32)
	for _, player := range battle.participants {
		battle.rewardAvailability[player.PlayerID] = &RewardAvailability{}
	}
}

func (battle *CompetitiveBattle) RewardAvailability(playerID uint16) *RewardAvailability {
	battle.mu.Lock()
	defer battle.mu.Unlock()
	return battle.rewardAvailability[playerID]
}

// Aggregate native/participation points have no individual event timestamps;
// accrue them only over verified observable time. Kill/rescue points use their
// actual event eligibility instead. Pickups are already filtered at receipt.
func (battle *CompetitiveBattle) ObservableRewardPoints(playerID uint16, points, killPoints, rescuePoints, actionCap uint32) uint32 {
	battle.mu.Lock()
	defer battle.mu.Unlock()
	availability := battle.rewardAvailability[playerID]
	if availability == nil {
		return points
	}
	end := battle.concludedAt
	if end.IsZero() {
		end = time.Now()
	}
	elapsed := end.Sub(battle.startedAt)
	if elapsed <= 0 {
		return 0
	}
	score := func(n, p uint32) uint32 {
		if n > actionCap {
			n = actionCap
		}
		return n * p
	}
	actions := score(battle.kills[playerID], killPoints) + score(battle.rescues[playerID], rescuePoints)
	eligibleActions := score(battle.rewardKills[playerID], killPoints) + score(battle.rewardRescues[playerID], rescuePoints)
	if actions > points {
		actions = points
	}
	if eligibleActions > actions {
		eligibleActions = actions
	}
	eligible := availability.Duration(battle.startedAt, end)
	// Milliseconds bound the multiplication for arbitrary native uint32 points.
	totalMS, eligibleMS := uint64(elapsed/time.Millisecond), uint64(eligible/time.Millisecond)
	if totalMS == 0 {
		return 0
	}
	base := uint64(points-actions) * eligibleMS / totalMS
	return saturatingIncrement(uint32(base), eligibleActions)
}

func (battle *CompetitiveBattle) ObservableRewardElapsedMS(playerID uint16) *uint32 {
	battle.mu.Lock()
	defer battle.mu.Unlock()
	return observableElapsedMS(battle.rewardAvailability[playerID], battle.startedAt, battle.concludedAt)
}

func (battle *AdventureBattle) ObservableRewardElapsedMS(playerID uint16) *uint32 {
	battle.mu.Lock()
	defer battle.mu.Unlock()
	return observableElapsedMS(battle.rewardAvailability[playerID], battle.startedAt, battle.concludedAt)
}

func observableElapsedMS(a *RewardAvailability, start, end time.Time) *uint32 {
	if a == nil {
		return nil
	}
	if end.IsZero() {
		end = time.Now()
	}
	ms := uint64(a.Duration(start, end) / time.Millisecond)
	if ms > uint64(^uint32(0)) {
		ms = uint64(^uint32(0))
	}
	result := uint32(ms)
	return &result
}
