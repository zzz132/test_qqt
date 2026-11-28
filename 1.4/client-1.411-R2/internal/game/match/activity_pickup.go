package match

// CanCollectActivity excludes virtual actors, spectators, departed players and
// eliminated avatars. Cooperative victory retains the established pickup grace.
func (battle *CompetitiveBattle) CanCollectActivity(playerID uint16, uin uint32) bool {
	if battle == nil {
		return false
	}
	battle.mu.Lock()
	defer battle.mu.Unlock()
	p, ok := battle.participantByID[playerID]
	// Temporary action state (bubble, petrification, self-rescue) is checked by
	// the native collision callback. Its server mirror can lag behind a rescue.
	// Keep the authoritative membership, death and normal conclusion boundary.
	return ok && p.Source == CompetitiveParticipantHuman && p.UIN == uin && uin != 0 && battle.alive[playerID] && !battle.departed[playerID] && (!battle.concluded || battle.bossVictoryGrace)
}
