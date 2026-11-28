package match

// HasNativeNPCEntity recognizes the current map's fixed NPCInfo instances.
// Client.exe's map constructor (0x5E71AF, called at 0x5B6310 before map parse)
// resets the instance counter. The NPCInfo reader at 0x5E7A98 assigns
// 30300+counter, then increments it; NPCID is a separate base-type field.
// expectedNPCDeaths is the server-owned count of those same map instances.
// Unknown counts, other numeric namespaces and out-of-map IDs are not admitted.
// This is identity membership, not proof of spawn, survival, collision or damage;
// callers still authenticate the current arbitrator and current wire stage.
func (battle *AdventureBattle) HasNativeNPCEntity(objectID uint16) bool {
	const firstRuntimeID uint32 = 30300
	if battle == nil || uint32(objectID) < firstRuntimeID {
		return false
	}
	battle.mu.Lock()
	defer battle.mu.Unlock()
	count := battle.expectedNPCDeaths
	return count != 0 && count <= (1<<16)-firstRuntimeID && uint32(objectID)-firstRuntimeID < count
}
