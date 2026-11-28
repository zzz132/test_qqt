package probe

import (
	"reflect"
	"testing"

	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

func TestRoomReadyAdmissionBusyProfileFailsClosed(t *testing.T) {
	server, owner, peer, state := readyTimeoutParty(t)
	if !server.roomReadyStartable(state, state.Snapshot()) {
		t.Fatal("fixture should have read-only start admission")
	}
	for _, busy := range []*connectionSession{owner, peer} {
		busy.mu.Lock()
		startable := server.roomReadyStartable(state, state.Snapshot())
		busy.mu.Unlock()
		if startable {
			t.Fatal("unavailable profile admitted an automatic penalty")
		}
	}
}

func TestRoomReadyAdmissionUnavailableMapFailsClosed(t *testing.T) {
	server, owner, _, state := readyTimeoutParty(t)
	catalog := server.mapCatalog
	server.mapCatalog = nil
	if server.roomReadyStartable(state, state.Snapshot()) {
		t.Fatal("missing catalog admitted an automatic penalty")
	}
	server.mapCatalog = catalog
	settings := state.Snapshot().Settings
	settings.Map = roomstate.FixedMapSelection(1999)
	if _, err := server.worldState().UpdateMatchSettings(owner.UIN, settings); err != nil {
		t.Fatal(err)
	}
	if server.roomReadyStartable(state, state.Snapshot()) {
		t.Fatal("uninstalled map admitted an automatic penalty")
	}
}

func TestRoomReadyAdmissionLostForestUsesStoredOwnerFeatherWithoutDebit(t *testing.T) {
	server, sessions := lostForestEntryParty(t)
	owner, peer := sessions[0], sessions[1]
	state, err := server.sessionRoom(owner)
	if err != nil {
		t.Fatal(err)
	}
	// A peer's feather and a stale owner projection cannot pay the owner's
	// account-backed admission cost.
	if err = server.playerStore.SetInventoryItem(t.Context(), peer.UIN, game.NewPermanentItemInfo(lostForestFeatherItemID, 1)); err != nil {
		t.Fatal(err)
	}
	owner.Profile.Inventory = append(owner.Profile.Inventory, game.NewPermanentItemInfo(lostForestFeatherItemID, 1))
	if server.roomReadyStartable(state, state.Snapshot()) {
		t.Fatal("missing stored owner feather admitted the ready timeout")
	}
	if err = server.playerStore.SetInventoryItem(t.Context(), owner.UIN, game.NewPermanentItemInfo(lostForestFeatherItemID, 2)); err != nil {
		t.Fatal(err)
	}
	before := state.Snapshot()
	previousGameID := server.worldState().AllocateGameID()
	for attempt := 0; attempt < 3; attempt++ {
		if !server.roomReadyStartable(state, before) {
			t.Fatal("stored owner feather did not satisfy read-only admission")
		}
	}
	item, exists, err := server.playerStore.InventoryItem(t.Context(), owner.UIN, lostForestFeatherItemID)
	if err != nil || !exists || item.NumOfItem != 2 {
		t.Fatalf("read-only admission consumed feather: %+v, %v, %v", item, exists, err)
	}
	if !reflect.DeepEqual(before, state.Snapshot()) || owner.CurrentGameID != 0 || peer.CurrentGameID != 0 {
		t.Fatal("read-only admission changed room or session match state")
	}
	if next := server.worldState().AllocateGameID(); next != previousGameID+1 {
		t.Fatal("read-only admission allocated a game ID")
	}
	if server.dailyAdventure.dayKey != "" || server.dailyAdventure.routeID != 0 {
		t.Fatal("read-only admission initialized daily rewards")
	}
}

func TestRoomReadyAdmissionDoesNotUseDeferredControlCardTopology(t *testing.T) {
	server, owner, peer, state := readyTimeoutParty(t)
	settings := state.Snapshot().Settings
	settings.GameType, settings.Map = roomstate.GameTypeCompetitiveNoItem, roomstate.RandomMapSelection()
	if _, err := server.worldState().UpdateMatchSettings(owner.UIN, settings); err != nil {
		t.Fatal(err)
	}
	for _, member := range state.Snapshot().Members {
		member.TeamID = 1
		if _, err := state.UpdateMember(member); err != nil {
			t.Fatal(err)
		}
	}
	owner.Profile.Inventory = append(owner.Profile.Inventory, game.NewPermanentItemInfo(game.SinglePlayerBossCardItemID, 1))
	if err := server.validateSessionRoomStart(owner, state); err != nil {
		t.Fatalf("expected early deferred control-card gate, got %v", err)
	}
	snapshot := state.Snapshot()
	humans := []match.CompetitiveParticipant{
		{PlayerID: owner.Profile.PlayerID, RoleID: 1, TeamID: 1, Source: match.CompetitiveParticipantHuman},
		{PlayerID: peer.Profile.PlayerID, RoleID: 1, TeamID: 1, Source: match.CompetitiveParticipantHuman},
	}
	selected := mapdata.CompetitiveMap{ID: 1, NativeRule: 1, Rule: mapdata.CompetitiveRuleOrdinary, PlayerLimit: 4}
	if server.roomReadyCompetitiveMapAdmission(state, snapshot, selected, humans, competitiveMatchActivation{}, false) {
		t.Fatal("control card admitted one-camp ordinary match without Boss or AI fill")
	}
	for _, member := range snapshot.Members {
		if member.PlayerID == peer.Profile.PlayerID {
			member.TeamID = 2
			if _, err := state.UpdateMember(member); err != nil {
				t.Fatal(err)
			}
		}
	}
	humans[1].TeamID = 2
	if !server.roomReadyCompetitiveMapAdmission(state, state.Snapshot(), selected, humans, competitiveMatchActivation{}, false) {
		t.Fatal("opposing balanced human teams failed ordinary admission")
	}
}
