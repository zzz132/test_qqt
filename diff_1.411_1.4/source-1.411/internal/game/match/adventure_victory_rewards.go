package match

// PartyRewardSnapshot is frozen from unique authenticated starters and their
// actual adventure levels, never the selectable combat tier or live room list.
func (battle *AdventureBattle) PartyRewardSnapshot() (humans, lowLevels uint32) {
	if battle == nil {
		return 0, 0
	}
	battle.mu.Lock()
	defer battle.mu.Unlock()
	return battle.initialHumans, battle.initialLowLevels
}

// OriginalRewardParticipant excludes late room occupants, spectators, reused
// player IDs and duplicate-account placeholders from the frozen group bonus.
func (battle *AdventureBattle) OriginalRewardParticipant(playerID uint16, uin uint32) bool {
	if battle == nil || uin == 0 {
		return false
	}
	battle.mu.Lock()
	defer battle.mu.Unlock()
	return battle.initialRewardParticipants[playerID] == uin
}

// ExperiencePartyRewardSnapshot changes only the mentoring experience count.
// Sealed v2 evidence of zero effective damage cannot supply a party bonus.
// Missing, legacy, incomplete and all-zero-total ledgers retain the old count:
// they cannot establish a zero-percent contribution. Other population rewards
// continue using the unfiltered PartyRewardSnapshot.
func (battle *AdventureBattle) ExperiencePartyRewardSnapshot() (humans, lowLevels uint32) {
	if battle == nil {
		return 0, 0
	}
	battle.mu.Lock()
	defer battle.mu.Unlock()
	humans, lowLevels = battle.initialHumans, battle.initialLowLevels
	for player, uin := range battle.initialRewardParticipants {
		damage, _, known := battle.adventureContributionLocked(player, uin)
		if !known || damage != 0 {
			continue
		}
		if humans > 0 {
			humans--
		}
		if battle.initialLowRewardParticipants[player] && lowLevels > 0 {
			lowLevels--
		}
	}
	return humans, lowLevels
}
