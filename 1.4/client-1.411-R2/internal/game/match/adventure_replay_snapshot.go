package match

import "sort"

// AdventureReplaySnapshot exposes facts already owned by the battle. It does
// not infer native NPC positions, health, animation or client-only timers.
type AdventureReplaySnapshot struct {
	GameID, WireGameID, MapID, ItemSeed uint32
	ExpectedNPCDeaths, NPCDeaths        uint32
	CompletedStages                     uint32
	Difficulty                          byte
	Concluded, FinalVictoryPending      bool
	Players                             []AdventureReplayPlayer
}

type AdventureReplayPlayer struct {
	Participant AdventureParticipant
	Alive       bool
	Statistics  AdventurePlayerStatistics
	Collected   map[uint32]uint32
}

func (battle *AdventureBattle) ReplaySnapshot() AdventureReplaySnapshot {
	if battle == nil {
		return AdventureReplaySnapshot{}
	}
	battle.mu.Lock()
	defer battle.mu.Unlock()
	out := AdventureReplaySnapshot{GameID: battle.gameID, WireGameID: battle.wireStageGameID,
		MapID: battle.mapID, ItemSeed: battle.itemSeed, ExpectedNPCDeaths: battle.expectedNPCDeaths,
		NPCDeaths: battle.npcDeathCount, CompletedStages: battle.completedStages, Difficulty: battle.difficulty,
		Concluded: battle.concluded, FinalVictoryPending: battle.finalVictoryPending}
	for id, participant := range battle.participants {
		player := AdventureReplayPlayer{Participant: participant, Alive: battle.alive[id], Statistics: battle.statistics[id], Collected: map[uint32]uint32{}}
		for item, quantity := range battle.collectedItems[id] {
			player.Collected[item] = quantity
		}
		out.Players = append(out.Players, player)
	}
	sort.Slice(out.Players, func(i, j int) bool { return out.Players[i].Participant.PlayerID < out.Players[j].Participant.PlayerID })
	return out
}
