package probe

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"qqtang/internal/game/activities"
	"qqtang/internal/game/match"
)

func (r *activityRound) mapID() uint32 {
	if r.adventure != nil {
		m, _, _ := r.adventure.AdventureActivityState()
		return m
	}
	return r.battle.MapID()
}
func (r *activityRound) wireID() uint32 {
	if r.adventure != nil {
		return r.adventure.WireStageGameID()
	}
	return r.matchID
}
func (r *activityRound) elapsed() uint32 {
	if r.adventure != nil {
		return r.adventure.ElapsedMilliseconds()
	}
	return r.battle.ElapsedMilliseconds()
}
func (r *activityRound) concluded() bool {
	if r.adventure != nil {
		_, _, loot := r.adventure.AdventureActivityState()
		return !loot
	}
	return r.battle.IsConcluded()
}
func (r *activityRound) isArbitrator(id uint16) bool {
	if r.adventure != nil {
		return r.adventure.IsArbitrator(id)
	}
	return r.battle.IsArbitrator(id)
}
func (r *activityRound) canCollect(id uint16, uin uint32) bool {
	if r.humans[id] != uin || uin == 0 {
		return false
	}
	if r.adventure != nil {
		return r.adventure.CanCollectActivity(id, uin)
	}
	return r.battle.CanCollectActivity(id, uin)
}

func (r *activityRound) canCollectItem(id uint16, uin uint32, itemID uint32) bool {
	if r.adventure != nil && r.isPetEggItem(itemID) {
		return r.adventurePetEggs && r.humans[id] == uin && r.adventure.CanCollectPetEgg(id, uin)
	}
	return r.canCollect(id, uin)
}
func (r *activityRound) syncStageLocked() {
	stage := r.wireID()
	if r.stageID == stage {
		return
	}
	r.stageID = stage
	r.positions = map[uint16]activityPosition{}
	r.items = map[activitySceneKey]*activitySceneItem{}
	r.occupied = map[[2]byte]bool{}
	r.nativeCellItems = map[[2]byte]map[uint32]uint32{}
	r.lastDispatchTime = 0
	r.nativePetEggUsed = nil
}

// Called at initial route start, before anyone can leave. Never rebuild the
// initial human set from the survivors at the final stage.
func (s *Server) initializeAdventureActivity(roomID uint16, gameID, mapID uint32, b *match.AdventureBattle) {
	// Every adventure needs round state for the start pet snapshot, including
	// routes that do not participate in seasonal drops. An unknown route keeps
	// LastMap zero, so dropAdventureActivities still cannot award materials.
	route, _ := activities.AdventureRouteForStart(mapID)
	token := make([]byte, 16)
	if _, err := rand.Read(token); err != nil {
		panic(err)
	}
	r := &activityRound{adventure: b, adventureRoute: route, matchID: gameID, stageID: b.WireStageGameID(), roomID: roomID,
		// Released clients collect the native cards; the private egg shell is
		// not part of the shipped adventure inventory.
		adventurePetEggs: false,
		nonce:            hex.EncodeToString(token), rolled: map[string]bool{}, humans: map[uint16]uint32{},
		positions: map[uint16]activityPosition{}, items: map[activitySceneKey]*activitySceneItem{}, occupied: map[[2]byte]bool{}, nativeCellItems: map[[2]byte]map[uint32]uint32{}}
	ids := map[uint16]bool{}
	for _, p := range b.Participants() {
		ids[p.PlayerID] = true
	}
	s.liveMu.RLock()
	for _, session := range s.liveSessions {
		player, uin := session.routingPlayerID(), session.liveUIN.Load()
		if uin != 0 && session.liveRoomID.Load() == uint32(roomID) && ids[player] {
			r.humans[player] = uin
		}
	}
	s.liveMu.RUnlock()
	s.activityRounds.Store(gameID, r)
}
func (s *Server) dropAdventureActivities(schedule adventureFinalVictorySchedule) {
	r := s.activityRound(schedule.gameID)
	if r == nil || r.adventure != schedule.battle || r.roomID != schedule.roomID {
		return
	}
	m, _, finalLoot := r.adventure.AdventureActivityState()
	if !finalLoot || m != r.adventureRoute.LastMap {
		return
	}
	players, err := s.players()
	if err != nil {
		return
	}
	configs, err := players.ListActivityConfigs(context.Background())
	if err != nil {
		return
	}
	for _, c := range configs {
		for _, source := range []string{activities.SourceAdventureCandy, activities.SourceAdventureBox} {
			s.dropActivity(r, c.ID, source, 0)
		}
	}
}

// adventureStarDropQuantity rolls once per eligible human, never once per party.
func adventureStarDropQuantity(eligible int, chance uint32, quantity int, random func(uint32) uint32) int {
	total := 0
	for i := 0; i < eligible; i++ {
		if random(10000) < chance {
			total += quantity
		}
	}
	return total
}
