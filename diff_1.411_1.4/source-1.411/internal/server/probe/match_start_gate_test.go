package probe

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

func startGatedFixture(t *testing.T) (matchStartDeliveryFixture, tcpDispatchOutcome) {
	t.Helper()
	f := newMatchStartDeliveryFixture(t)
	f.owner.matchStartReady.Store(true)
	f.peer.matchStartReady.Store(true)
	start := f.start(t, f.peer)
	if start.matchStart.gate == nil {
		t.Fatal("paired clients did not arm scene confirmation")
	}
	start.afterFollowUp()
	return f, start
}

func gateCommand(f matchStartDeliveryFixture, start tcpDispatchOutcome, peer *connectionSession, kind string) protocolMessageResult {
	g := start.matchStart.gate
	return f.server.handleMatchStartCommand(peer, nil, []string{"match-start", kind, g.nonce, fmt.Sprint(g.wireID), fmt.Sprint(g.mapID)})
}

func TestMatchStartGateWaitsForAllScenesAndCommitsOnce(t *testing.T) {
	f, start := startGatedFixture(t)
	g := start.matchStart.gate
	var commits, activates int
	g.commit = func(*connectionSession) ([]inventoryAbsoluteRefresh, error) { commits++; return nil, nil }
	g.activate = func() { activates++ }
	if f.server.validateMatchInputMembership(f.owner) == nil {
		t.Fatal("gameplay allowed during scene loading")
	}
	gateCommand(f, start, f.owner, "loaded")
	gateCommand(f, start, f.owner, "commit")
	if commits != 0 || activates != 0 {
		t.Fatal("started before peer scene confirmation")
	}
	gateCommand(f, start, f.peer, "loaded")
	gateCommand(f, start, f.peer, "commit")
	if commits != 0 {
		t.Fatal("peer charged owner entry")
	}
	gateCommand(f, start, f.owner, "commit")
	gateCommand(f, start, f.owner, "commit")
	if commits != 1 || activates != 1 || !g.finished {
		t.Fatalf("commit=%d activate=%d", commits, activates)
	}
	if err := f.server.validateMatchInputMembership(f.peer); err != nil {
		t.Fatal(err)
	}
}

func TestMatchStartGateRetriesOnlyExplicitUnloadedRecipient(t *testing.T) {
	f, start := startGatedFixture(t)
	written := recordMatchStartDelivery(t, f.server, f.peer)
	gateCommand(f, start, f.peer, "waiting")
	gateCommand(f, start, f.peer, "waiting")
	gateCommand(f, start, f.peer, "loaded")
	start.matchStart.gate.lastRetry[f.peer] = time.Time{}
	gateCommand(f, start, f.peer, "waiting")
	if got := matchStartDeliveredGameIDs(t, f.server, f.peer, written); len(got) != 1 {
		t.Fatalf("GAME_BEGIN retries=%v", got)
	}
	g := start.matchStart.gate
	r := f.server.handleMatchStartCommand(f.peer, nil, []string{"match-start", "loaded", strings.Repeat("b", 32), fmt.Sprint(g.wireID), fmt.Sprint(g.mapID)})
	if r.result != "qqt_match_start_rejected" {
		t.Fatal("stale nonce accepted")
	}
}

func TestMatchStartGateCancellationClearsBusyProjectionAndAllowsAnotherRoom(t *testing.T) {
	for _, kind := range []string{"timeout", "entry_failure", "departure"} {
		t.Run(kind, func(t *testing.T) {
			f, start := startGatedFixture(t)
			s := f.server
			g := start.matchStart.gate
			var commits int
			g.commit = func(*connectionSession) ([]inventoryAbsoluteRefresh, error) {
				commits++
				return nil, errors.New("entry recheck")
			}
			gameID := f.owner.CurrentGameID
			// Reproduce a busy peer whose START projection was not consumed.
			f.peer.CurrentGameID, f.peer.CurrentStageGameID = 0, 0
			f.peer.enqueueProjection(sessionProjection{kind: sessionProjectionStartMatch, roomID: f.peer.RoomID, gameID: gameID, stageGameID: gameID, mapID: 1})
			switch kind {
			case "timeout":
				g.deadline = time.Now().Add(-time.Second)
				f.peer.mu.Lock()
				if err := start.matchStart.cancelGate(s, nil, "load_timeout"); err != nil {
					t.Fatal(err)
				}
				f.peer.mu.Unlock()
				f.peer.applyPendingProjections()
			case "entry_failure":
				f.peer.applyPendingProjections()
				gateCommand(f, start, f.owner, "loaded")
				gateCommand(f, start, f.peer, "loaded")
				gateCommand(f, start, f.owner, "commit")
			case "departure":
				if err := s.handleActiveAdventureExitToLobby(f.peer, "unloaded_leave"); err != nil {
					t.Fatal(err)
				}
			}
			if kind != "entry_failure" && commits != 0 {
				t.Fatal("failed load charged entry")
			}
			if f.owner.CurrentGameID != 0 || f.peer.CurrentGameID != 0 || !g.finished {
				t.Fatal("stale match projection survived")
			}
			if _, err := s.competitiveBattle(gameID); err == nil {
				t.Fatal("cancelled battle survived")
			}
			if f.peer.RoomID != 0 {
				if _, err := s.leaveSessionRoom(f.peer, roomstate.LeaveVoluntary); err != nil {
					t.Fatal(err)
				}
			}
			if err := s.createSessionRoom(f.peer, 8, byte(roomstate.GameTypeCompetitiveNoItem)); err != nil {
				t.Fatal("could not create another room", err)
			}
			// Old queued start/advance must not resurrect the previous game.
			f.peer.enqueueProjection(sessionProjection{kind: sessionProjectionStartMatch, roomID: 7, gameID: gameID})
			f.peer.applyPendingProjections()
			if f.peer.RoomID != 8 || f.peer.CurrentGameID != 0 {
				t.Fatal("old start leaked into new room")
			}
		})
	}
}

func TestMatchDepartureReconcilesWorldWhenLocalGameProjectionIsMissing(t *testing.T) {
	f := newMatchStartDeliveryFixture(t)
	f.start(t, f.peer)
	f.peer.CurrentGameID, f.peer.CurrentStageGameID, f.peer.CurrentMapID = 0, 0, 0
	if err := f.server.handleActiveAdventureExitToLobby(f.peer, "missing_projection"); err != nil {
		t.Fatal(err)
	}
	if f.peer.RoomID != 0 || f.peer.CurrentGameID != 0 {
		t.Fatal("departure retained room/game")
	}
	if _, _, ok := f.server.worldState().PlayerRoom(f.peer.UIN); ok {
		t.Fatal("world retained membership")
	}
	if err := f.server.createSessionRoom(f.peer, 8, byte(roomstate.GameTypeCompetitiveNoItem)); err != nil {
		t.Fatal(err)
	}
}

func TestMatchStartGateAdventureBossWaitsForBothClients(t *testing.T) {
	f := newMatchStartDeliveryFixtureForMode(t, roomstate.GameTypeAdventure, 1601)
	f.owner.matchStartReady.Store(true)
	f.peer.matchStartReady.Store(true)
	written := recordMatchStartDelivery(t, f.server, f.owner)
	start := f.start(t, f.peer)
	if start.matchStart.gate == nil || len(start.startFollowUp) != 0 {
		t.Fatal("BOSS creation still precedes scene confirmations")
	}
	start.afterFollowUp()
	for _, packet := range matchStartDeliveredPackets(t, f.server, f.owner, written) {
		if packet.Command == game.GameEventNotifyCommand {
			t.Fatal("BOSS was sent before peer loaded")
		}
	}
	gateCommand(f, start, f.owner, "loaded")
	gateCommand(f, start, f.peer, "loaded")
	gateCommand(f, start, f.owner, "commit")
	var boss, release int
	for i, packet := range matchStartDeliveredPackets(t, f.server, f.owner, written) {
		if packet.Command == game.GameEventNotifyCommand {
			boss = i + 1
		}
		if packet.Command == game.SectionChatNotifyCommand && strings.Contains(string(packet.Payload), "QQT_START1|R|") {
			release = i + 1
		}
	}
	if boss == 0 || release <= boss {
		t.Fatalf("BOSS/release order=%d/%d", boss, release)
	}
}

func TestMatchStartGateLostForestEntryNotChargedWhileLoading(t *testing.T) {
	s, party := lostForestEntryParty(t)
	owner := party[0]
	for _, peer := range party {
		peer.matchStartReady.Store(true)
	}
	if err := s.playerStore.SetInventoryItem(t.Context(), owner.UIN, game.NewPermanentItemInfo(473, 2)); err != nil {
		t.Fatal(err)
	}
	request := testLocalRoutedPacketWithPayload(t, game.StartGameCommand, 3, 0xffff, owner.RoomID, owner.UIN, nil)
	prepared, err := s.prepareAdventureRoomMatchStart(owner, request)
	if err != nil {
		t.Fatal(err)
	}
	item, _, err := s.playerStore.InventoryItem(t.Context(), owner.UIN, 473)
	if err != nil || item.NumOfItem != 2 || prepared.commitEntry == nil {
		t.Fatal("entry charged during load", item, err)
	}
	if _, err := prepared.commitEntry(owner); err != nil {
		t.Fatal(err)
	}
	item, _, err = s.playerStore.InventoryItem(t.Context(), owner.UIN, 473)
	if err != nil || item.NumOfItem != 1 {
		t.Fatal("confirmed entry not charged exactly once", item, err)
	}
}

func TestMatchProjectionEpochRejectsOldStartAfterSameRoomRejoin(t *testing.T) {
	f := newMatchStartDeliveryFixture(t)
	peer := f.peer
	peer.enqueueProjection(sessionProjection{kind: sessionProjectionStartMatch, roomID: peer.RoomID, gameID: 99})
	room := peer.RoomID
	peer.setRoomID(0)
	peer.setRoomID(room)
	peer.applyPendingProjections()
	if peer.CurrentGameID != 0 {
		t.Fatal("old start crossed leave/rejoin epoch")
	}
}

func TestMatchStartGateClosedSocketsStillCancelAuthoritativeWorld(t *testing.T) {
	f, start := startGatedFixture(t)
	f.owner.transportClosed.Store(true)
	f.peer.transportClosed.Store(true)
	if err := start.matchStart.cancelGate(f.server, nil, "transport_failed"); err != nil {
		t.Fatal(err)
	}
	state, err := f.server.sessionRoom(f.owner)
	if err != nil || state.Snapshot().ActiveGameID != 0 || state.Snapshot().Phase != roomstate.PhasePreparing {
		t.Fatal("closed transports stranded active room", err)
	}
}
