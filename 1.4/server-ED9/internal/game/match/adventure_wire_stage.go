package match

// PublishWireStage records the server-created NEXT_MAP identity before peer
// session projections are queued. A busy TCP session is not the stage authority.
func (battle *AdventureBattle) PublishWireStage(matchGameID, stageGameID uint32) bool {
	if battle == nil || matchGameID == 0 || stageGameID == 0 {
		return false
	}
	battle.mu.Lock()
	defer battle.mu.Unlock()
	if battle.gameID != matchGameID {
		return false
	}
	if battle.wireStageGameID != stageGameID {
		battle.regionCleared = 0
	}
	battle.wireStageGameID = stageGameID
	return true
}

func (battle *AdventureBattle) WireStageGameID() uint32 {
	if battle == nil {
		return 0
	}
	battle.mu.Lock()
	defer battle.mu.Unlock()
	return battle.wireStageGameID
}

// TryNativeAuthority samples one coherent stage/arbitrator pair for optional
// presentation traffic. A busy battle drops that sample instead of holding
// the shared UDP receiver behind settlement or a stage transition.
func (battle *AdventureBattle) TryNativeAuthority() (uint32, uint16, bool) {
	if battle == nil || !battle.mu.TryLock() {
		return 0, 0, false
	}
	defer battle.mu.Unlock()
	if battle.concluded || battle.wireStageGameID == 0 || battle.arbitratorID == 0 {
		return 0, 0, false
	}
	return battle.wireStageGameID, battle.arbitratorID, true
}
