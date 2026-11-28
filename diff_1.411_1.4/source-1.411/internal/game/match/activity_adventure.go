package match

// AdventureActivityState does not regard the final loot grace as settled.
func (b *AdventureBattle) AdventureActivityState() (mapID, wireID uint32, finalLoot bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.mapID, b.wireStageGameID, b.finalVictoryPending && !b.concluded
}
func (b *AdventureBattle) CanCollectActivity(playerID uint16, uin uint32) bool {
	if b == nil || uin == 0 {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	participant, present := b.participants[playerID]
	return present && participant.UIN == uin && b.alive[playerID] && b.finalVictoryPending && !b.concluded
}

// Pet-drop supplements may be collected during any live ordinary stage, as
// well as the final loot grace. Seasonal materials retain their final-only gate.
func (b *AdventureBattle) CanCollectPetEgg(playerID uint16, uin uint32) bool {
	if b == nil || uin == 0 {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	_, present := b.participants[playerID]
	return present && b.alive[playerID] && !b.concluded
}
