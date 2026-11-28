package match

// RecordCommittedExperience is called only after a successful reward commit.
// Retain the first receipt: an idempotent replay awards zero additional points.
func (battle *CompetitiveBattle) RecordCommittedExperience(playerID uint16, points uint32) {
	battle.mu.Lock()
	defer battle.mu.Unlock()
	if _, ok := battle.participantByID[playerID]; !ok {
		return
	}
	if battle.committedExperience == nil {
		battle.committedExperience = make(map[uint16]uint32)
	}
	if _, exists := battle.committedExperience[playerID]; !exists {
		battle.committedExperience[playerID] = points
	}
}

func (battle *CompetitiveBattle) CommittedExperience(playerID uint16) (uint32, bool) {
	battle.mu.Lock()
	defer battle.mu.Unlock()
	points, ok := battle.committedExperience[playerID]
	return points, ok
}

// A departing actor writes outside the room actor. Final presentation must not
// invent its points while that original account transaction is still pending.
func (battle *CompetitiveBattle) BeginPendingExperienceCommit(playerID uint16) {
	battle.mu.Lock()
	defer battle.mu.Unlock()
	if battle.pendingExperience == nil {
		battle.pendingExperience = make(map[uint16]bool)
	}
	battle.pendingExperience[playerID] = true
}
func (battle *CompetitiveBattle) EndPendingExperienceCommit(playerID uint16) {
	battle.mu.Lock()
	defer battle.mu.Unlock()
	delete(battle.pendingExperience, playerID)
}
func (battle *CompetitiveBattle) HasPendingExperienceCommits() bool {
	battle.mu.Lock()
	defer battle.mu.Unlock()
	return len(battle.pendingExperience) != 0
}
