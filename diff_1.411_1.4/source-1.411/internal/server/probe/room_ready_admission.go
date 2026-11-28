package probe

import (
	"context"

	"qqtang/internal/game/itemeffect"
	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

// roomReadyStartable is a read-only admission check for an automatic penalty.
// Unlike the early Start response gate, it must resolve deferred competitive
// topology. Uncertain admission is never grounds for removing the owner.
// Call on the room actor, without holding a participant's session mutex.
// This deliberately does not prepare a match, allocate IDs, create runtimes,
// initialize daily rewards, reserve contest attempts, or consume inventory.
func (server *Server) roomReadyStartable(state *roomstate.State, snapshot roomstate.Snapshot) bool {
	if server == nil || state == nil || server.mapCatalog == nil || !roomAllPeersReady(snapshot) {
		return false
	}
	current := state.Snapshot()
	if current.RoomID != snapshot.RoomID || current.OwnerID != snapshot.OwnerID || current.Revision != snapshot.Revision {
		return false
	}
	if err := state.ValidateStartWithOptions(snapshot.OwnerID, roomstate.StartValidationOptions{DeferCompetitiveTopology: true}); err != nil {
		return false
	}
	owner, profiles := server.roomReadyAdmissionProfiles(snapshot)
	if owner == nil || server.validateContestStart(owner, snapshot) != nil {
		return false
	}
	category, err := snapshot.Settings.GameType.Category()
	if err != nil {
		return false
	}
	switch category {
	case roomstate.CategoryAdventure:
		return server.roomReadyAdventureAdmission(owner, state, snapshot, profiles)
	case roomstate.CategoryCompetitive:
		return server.roomReadyCompetitiveAdmission(owner, state, snapshot, profiles)
	default:
		return false
	}
}

// Capture complete live identities without waiting on another connection.
// Durable inventory takes precedence over a possibly stale session projection
// (an auxiliary shop connection may have changed it). No profile is written.
func (server *Server) roomReadyAdmissionProfiles(snapshot roomstate.Snapshot) (*connectionSession, map[uint16]game.PlayerProfile) {
	profiles := make(map[uint16]game.PlayerProfile, len(snapshot.Members))
	var owner *connectionSession
	for _, member := range snapshot.Members {
		live := server.liveRoomSessionForPlayer(snapshot.RoomID, member.PlayerID)
		if live == nil || !live.mu.TryLock() {
			return nil, nil
		}
		valid := !live.auxiliary && !live.transportClosed.Load() && !live.moderationKicked.Load() &&
			live.liveRoomID.Load() == uint32(snapshot.RoomID) && live.RoomID == snapshot.RoomID &&
			live.liveUIN.Load() != 0 && live.Profile.PlayerID == member.PlayerID && live.CurrentGameID == 0
		profile := clonePlayerProfile(live.Profile)
		uin, worldUIN := live.UIN, sessionWorldUIN(live)
		contestReady := live.contestReady.Load()
		live.mu.Unlock()
		if !valid || uin == 0 || worldUIN == 0 {
			return nil, nil
		}
		if server.playerStore != nil {
			stored, err := server.playerStore.Load(context.Background(), uin)
			if err != nil {
				return nil, nil
			}
			stored.PlayerID, stored.SectionID = profile.PlayerID, profile.SectionID
			stored.GameInfo.RoleID = profile.GameInfo.RoleID
			profile = stored
		}
		profiles[member.PlayerID] = profile
		if member.PlayerID == snapshot.OwnerID {
			owner = &connectionSession{UIN: uin, worldUIN: worldUIN, RoomID: snapshot.RoomID, Profile: profile}
			owner.contestReady.Store(contestReady)
		}
	}
	return owner, profiles
}

func (server *Server) roomReadyAdventureAdmission(owner *connectionSession, state *roomstate.State, snapshot roomstate.Snapshot, profiles map[uint16]game.PlayerProfile) bool {
	if state.ValidateStart(snapshot.OwnerID) != nil {
		return false
	}
	participants, err := server.localAdventureParticipants(owner)
	if err != nil {
		return false
	}
	if _, err = match.SelectAdventureArbitrator(snapshot.OwnerID, participants); err != nil {
		return false
	}
	for _, participant := range participants {
		if _, err = server.preparedAdventureItems(profiles[participant.PlayerID], participant.RoleID); err != nil {
			return false
		}
	}
	var maps []mapdata.AdventureMap
	switch snapshot.Settings.Map.Kind {
	case roomstate.MapSelectionFixed:
		selected, ok := server.mapCatalog.SelectableMap(snapshot.Settings.Map.MapID)
		if plan := server.contestPlanForRoom(snapshot.RoomID); plan != nil && plan.UIN == owner.UIN && plan.clientMap() == snapshot.Settings.Map.MapID {
			selected, ok = server.mapCatalog.Map(snapshot.Settings.Map.MapID)
		}
		if !ok {
			return false
		}
		maps = append(maps, selected)
	case roomstate.MapSelectionRandom:
		for _, id := range server.mapCatalog.SelectableIDs() {
			selected, ok := server.mapCatalog.SelectableMap(id)
			if !ok {
				return false
			}
			maps = append(maps, selected)
		}
	default:
		return false
	}
	// A random preview must not punish a host whose actual draw could require
	// an unavailable admission item. Require every selectable route to qualify.
	for _, selected := range maps {
		if selected.ID >= 1800 && selected.ID <= 1804 {
			if server.playerStore == nil {
				return false
			}
			if inventoryQuantity(profiles[snapshot.OwnerID].Inventory, lostForestFeatherItemID) == 0 {
				return false
			}
		}
		if stage, exists := server.adventureStageRule(selected.ID); exists {
			if _, err := adventureWallItemsToWire(stage, 1); err != nil {
				return false
			}
		}
	}
	return len(maps) != 0
}

func (server *Server) roomReadyCompetitiveAdmission(owner *connectionSession, state *roomstate.State, snapshot roomstate.Snapshot, profiles map[uint16]game.PlayerProfile) bool {
	field, ok := snapshot.Settings.GameType.CompetitiveField()
	if !ok {
		return false
	}
	humans, err := server.localCompetitiveParticipants(owner)
	if err != nil || len(humans) == 0 {
		return false
	}
	if _, err = match.SelectCompetitiveArbitrator(snapshot.OwnerID, humans); err != nil {
		return false
	}
	if field == roomstate.CompetitiveFieldItem {
		for _, participant := range humans {
			if _, err = server.preparedMatchItems(profiles[participant.PlayerID], participant.RoleID, itemeffect.ScopeCompetitiveItem); err != nil {
				return false
			}
		}
	}
	if snapshot.Settings.RandomTeams {
		// Only the balanced partition matters to admission; avoid drawing the
		// actual assignment or changing the room's saved team colors.
		for index := range humans {
			humans[index].TeamID = byte(1 + index%2)
		}
	}
	aiAuthorized := !snapshot.Settings.RandomTeams && server.config.CompetitiveAI.Enabled &&
		profileOwnsActiveUncollectedItem(owner.Profile, game.CompetitiveAICardItemID)
	mapCount := len(humans)
	if aiAuthorized && field == roomstate.CompetitiveFieldNoItem && snapshot.Settings.Map.Kind == roomstate.MapSelectionRandom {
		if snapshot.Properties.UsesFreeRule() {
			mapCount = int(snapshot.Capacity())
		} else if roomReadyOneCompetitiveTeam(humans) && len(humans)*2 <= int(snapshot.Capacity()) {
			mapCount = len(humans) * 2
		}
	}
	itemField := byte(0)
	if field == roomstate.CompetitiveFieldItem {
		itemField = 1
	}
	maps := server.roomReadyCompetitiveMaps(owner, snapshot, mapCount, itemField)
	if len(maps) == 0 {
		return false
	}
	inventories := make(map[uint16][]game.ItemInfo, len(profiles))
	for id, profile := range profiles {
		inventories[id] = profile.Inventory
	}
	for _, selected := range maps {
		var qualified []satisfiedCompetitiveBossCandidate
		if roomReadyOneCompetitiveTeam(humans) {
			qualified, err = satisfiedCompetitiveBossCandidatesWithFreeTickets(selected.ID, selected.BossCandidates, humans, inventories, snapshot.OwnerID, server.weekendFreeTicket(selected.ID))
			if err != nil {
				return false
			}
		}
		if len(qualified) != 0 {
			if validateCompetitiveBossParticipantCount(len(humans)) != nil {
				return false
			}
			for _, candidate := range qualified {
				if len(candidate.Plan) != 0 && server.playerStore == nil {
					return false
				}
				activation := competitiveMatchActivation{MapID: selected.ID, Active: true, Candidate: candidate.Candidate}
				if !server.roomReadyCompetitiveMapAdmission(state, snapshot, selected, humans, activation, false) {
					return false
				}
			}
		} else if !server.roomReadyCompetitiveMapAdmission(state, snapshot, selected, humans, competitiveMatchActivation{}, aiAuthorized) {
			return false
		}
	}
	return true
}

func roomReadyOneCompetitiveTeam(participants []match.CompetitiveParticipant) bool {
	if len(participants) == 0 {
		return false
	}
	for _, participant := range participants[1:] {
		if participant.TeamID != participants[0].TeamID {
			return false
		}
	}
	return true
}

// Mirror the catalog's random admission filter without consuming randomness.
// Fixed maps still need the map-specific native participant-count gate later.
func (server *Server) roomReadyCompetitiveMaps(owner *connectionSession, snapshot roomstate.Snapshot, count int, itemField byte) []mapdata.CompetitiveMap {
	ids := []uint32{snapshot.Settings.Map.MapID}
	random := snapshot.Settings.Map.Kind == roomstate.MapSelectionRandom
	if random {
		ids = server.mapCatalog.CompetitiveIDs()
	} else if snapshot.Settings.Map.Kind != roomstate.MapSelectionFixed {
		return nil
	}
	var result []mapdata.CompetitiveMap
	for _, id := range ids {
		selected, ok := server.mapCatalog.CompetitiveMap(id)
		if !ok || int(selected.PlayerLimit) < count || selected.RequiredItemField != itemField ||
			(!profileOwnsActiveItem(owner.Profile, vipCardItemID) && owner.Profile.GameInfo.Point < selected.RequiredPoints) {
			continue
		}
		if random {
			mode := uint32(snapshot.Settings.CompetitiveMode)
			allowed := mode == 0 || selected.NativeRule == mode
			if snapshot.Settings.RandomCompetitivePool {
				allowed = true
			}
			if !allowed || selected.ValidateParticipantCount(count) != nil {
				continue
			}
		}
		result = append(result, selected)
	}
	return result
}

func (server *Server) roomReadyCompetitiveMapAdmission(state *roomstate.State, snapshot roomstate.Snapshot, selected mapdata.CompetitiveMap, humans []match.CompetitiveParticipant, activation competitiveMatchActivation, aiAuthorized bool) bool {
	spec, ok := mapdata.LookupCompetitiveRule(selected.Rule)
	if !ok || selected.Rule == mapdata.CompetitiveRuleUnknown || spec.RoundDurationMS == 0 {
		return false
	}
	lifecycle := spec.PlayerLifecycle
	if activation.Active && activation.Candidate.Overlay.Kind != mapdata.CompetitiveOverlayNone {
		lifecycle = activation.Candidate.Overlay.PlayerLifecycle
	}
	if _, err := competitivePlayerLifecycle(lifecycle); err != nil {
		return false
	}
	participants := append([]match.CompetitiveParticipant(nil), humans...)
	options := roomstate.StartValidationOptions{}
	if activation.Active {
		options.DeferCompetitiveTopology = true
		if _, _, err := server.competitiveBossStartData(activation, 1, len(humans)); err != nil {
			return false
		}
		if competitiveOverlayHasSceneCapability(activation.Candidate.Overlay, mapdata.CompetitiveBossSceneAirborneBombs) && len(selected.AirborneCells) == 0 {
			return false
		}
	} else if aiAuthorized {
		fill, err := planCompetitiveAIFill(snapshot, selected, humans, 1)
		if err != nil {
			return false
		}
		if len(fill.Participants) != 0 {
			if server.competitiveAIPolicy == nil {
				return false
			}
			if _, err = buildCompetitiveAIRoomProjections(snapshot, fill.Participants); err != nil {
				return false
			}
		}
		participants = append(participants, fill.Participants...)
		options.VirtualCompetitiveTeamIDs = fill.TeamIDs()
	}
	if state.ValidateStartWithOptions(snapshot.OwnerID, options) != nil || selected.ValidateParticipantCount(len(participants)) != nil {
		return false
	}
	projected, _, err := projectCompetitiveParticipants(activation.Candidate.Overlay, participants)
	if err != nil {
		return false
	}
	// Readiness/owner timeout admission must agree with the GAME_BEGIN gate.
	if validateCompetitiveRoomParticipantTeams(selected, projected, snapshot, activation.Active) != nil {
		return false
	}
	if selected.NativeRule == 13 {
		if _, err = normalizeTankParticipants(projected); err != nil {
			return false
		}
	}
	return true
}
