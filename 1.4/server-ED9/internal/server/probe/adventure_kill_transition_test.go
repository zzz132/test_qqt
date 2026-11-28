package probe

import (
	"encoding/binary"
	"testing"

	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

// These regressions use synthetic profiles, drained net.Pipe connections and
// the existing fixture's t.TempDir capture. They never start a real server or
// open a player database, and do not require installed client/map assets.
func newAdventureKillTransitionFixture(t *testing.T) (*Server, *connectionSession, *connectionSession, *match.AdventureBattle) {
	t.Helper()
	server, owner, peer := newRoomPeerUDPTestServer(t)
	if _, err := server.worldState().SetReady(peer.UIN, true); err != nil {
		t.Fatal(err)
	}
	const gameID uint32 = 77
	if _, err := server.worldState().StartMatchWithID(owner.UIN, gameID); err != nil {
		t.Fatal(err)
	}
	battle, err := match.NewAdventureBattle(gameID, 1601, owner.Profile.PlayerID, []match.AdventureParticipant{
		{PlayerID: owner.Profile.PlayerID, RoleID: owner.Profile.GameInfo.RoleID, TeamID: 1},
		{PlayerID: peer.Profile.PlayerID, RoleID: peer.Profile.GameInfo.RoleID, TeamID: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	server.battles = map[uint32]*match.AdventureBattle{gameID: battle}
	server.projectRoomMatch(owner.RoomID, gameID, 1601)
	for _, session := range []*connectionSession{owner, peer} {
		session.notePacket(testLocalRoutedPacketWithPayload(t, game.PlayerListCommand, 2, 0xffff, 1, session.UIN, make([]byte, 8)))
	}
	return server, owner, peer, battle
}

func sendAdventureTransitionEvent(t *testing.T, server *Server, sender *connectionSession, tag uint32, schema uint16, body []byte) gameEventMessageResult {
	t.Helper()
	payload, err := game.MarshalGameEventPayload(sender.UIN, tag, schema, body)
	if err != nil {
		t.Fatal(err)
	}
	packet := testLocalRoutedPacketWithPayload(t, game.GameEventRequestCommand, 3, 0xffff, sender.RoomID, sender.UIN, payload)
	return server.handleGameEventMessage(ListenerConfig{Response: ResponseConfig{QQTGameEventRelay: true}}, sender, "adventure-kill-transition", "local", "remote", packet)
}

func adventureTransitionKilledBody(t *testing.T, sourceID, targetID uint16, clientTime uint32) []byte {
	t.Helper()
	body, err := (game.PlayerKilledEvent{PlayerInteractionEvent: game.PlayerInteractionEvent{
		PlayerID: sourceID, DestinationPlayerID: targetID, ClientTime: clientTime, PosX: 20, PosY: 30,
	}}).MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func adventureTransitionDeathBody(t *testing.T, playerID uint16, clientTime uint32) []byte {
	t.Helper()
	body, err := (game.PlayerDeathEvent{PlayerID: playerID, ClientTime: clientTime, PosX: 20, PosY: 30}).MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func TestAdventureNextMapKilledNotificationExcludesVictimAtDoorway(t *testing.T) {
	for _, victimIsOwner := range []bool{false, true} {
		name := "peer"
		if victimIsOwner {
			name = "owner"
		}
		t.Run(name, func(t *testing.T) {
			server, owner, peer, battle := newAdventureKillTransitionFixture(t)
			victim, survivor := peer, owner
			if victimIsOwner {
				victim, survivor = owner, peer
			}
			roomID, gameID := owner.RoomID, owner.CurrentGameID
			// The confirmed native kill reaches the actor immediately before the
			// doorway; no later 0x0FA7 has arrived yet. Its source is a native NPC,
			// so using PlayerID instead of DestinationPlayerID would miss the death.
			killed := sendAdventureTransitionEvent(t, server, owner, 1, game.NotifyPlayerKilled,
				adventureTransitionKilledBody(t, 30001, victim.Profile.PlayerID, 1000))
			if len(killed.response) == 0 || len(killed.followUp) != 0 || len(killed.startFollowUp) != 0 || killed.completeAdventureAfterSend {
				t.Fatalf("one-player kill should ACK without duplicate scene delivery or team conclusion: %+v", killed)
			}
			transition, err := battle.PrepareNextStage(survivor.Profile.PlayerID)
			if err != nil {
				t.Fatal(err)
			}
			if len(transition.Survivors) != 1 || transition.Survivors[0].PlayerID != survivor.Profile.PlayerID ||
				len(transition.SettledOut) != 1 || transition.SettledOut[0].Participant.PlayerID != victim.Profile.PlayerID ||
				transition.ArbitratorPlayerID != survivor.Profile.PlayerID {
				t.Fatalf("doorway carried a confirmed dead player forward: %+v", transition)
			}
			body := binary.BigEndian.AppendUint16(nil, survivor.Profile.PlayerID)
			body = binary.BigEndian.AppendUint32(body, 1001)
			body = binary.BigEndian.AppendUint32(body, game.NoRemoteContinueFileIDWire)
			body = binary.BigEndian.AppendUint32(body, 1602)
			payload, err := game.MarshalGameEventPayload(survivor.UIN, 2, game.RequestGameNextMap, body)
			if err != nil {
				t.Fatal(err)
			}
			request := testLocalRoutedPacketWithPayload(t, game.GameEventRequestCommand, 3, 0xffff, roomID, survivor.UIN, payload)
			plan, err := server.prepareAdventureStageEliminations(request, roomID, gameID, 1001, transition.ArbitratorPlayerID, battle, transition.SettledOut)
			if err != nil {
				t.Fatal(err)
			}
			if err = battle.AdvanceStageWithRule(1602, 9, 2, transition.ArbitratorPlayerID, transition.Survivors); err != nil {
				t.Fatal(err)
			}
			server.projectRoomAdventureStageFromLockedSession(nil, roomID, gameID, 78, 1602, adventureParticipantIDs(transition.Survivors))
			if err = server.applyAdventureStageEliminations(plan); err != nil {
				t.Fatal(err)
			}
			if victim.RoomID != 0 || victim.CurrentGameID != 0 || victim.CurrentStageGameID != 0 || victim.CurrentMapID != 0 || victim.liveRoomID.Load() != 0 {
				t.Fatalf("eliminated player retained room/stage routing: room=%d game=%d stage=%d map=%d live=%d", victim.RoomID, victim.CurrentGameID, victim.CurrentStageGameID, victim.CurrentMapID, victim.liveRoomID.Load())
			}
			state, active := server.worldState().Room(roomID)
			if !active {
				t.Fatal("survivor room was removed")
			}
			snapshot := state.Snapshot()
			if len(snapshot.Members) != 1 || snapshot.Members[0].PlayerID != survivor.Profile.PlayerID || snapshot.OwnerID != survivor.Profile.PlayerID || snapshot.Phase != roomstate.PhaseInMatch {
				t.Fatalf("room retained a ghost member or lost its survivor owner: %+v", snapshot)
			}
			if !server.closeDetachedAdventureStageScene(roomID, victim.Profile.PlayerID, victim, victim.packetTemplate()) {
				t.Fatal("eliminated native result scene could not be closed")
			}
			readyPayload := binary.BigEndian.AppendUint32(nil, victim.UIN)
			readyPayload = binary.BigEndian.AppendUint32(readyPayload, 2000)
			ready := testLocalRoutedPacketWithPayload(t, game.ReadyCommand, 3, 0xffff, roomID, victim.UIN, readyPayload)
			readyResult := server.handleRoomMessage(ListenerConfig{Response: ResponseConfig{QQTRoomList: true}}, victim, "eliminated-ready", ready)
			if len(readyResult.response) != 0 || len(readyResult.followUp) != 0 {
				t.Fatal("removed player received a false ready acknowledgement")
			}
		})
	}
}

func TestAdventureFinalStageKilledNotificationConcludesOnceAndAllowsNextReady(t *testing.T) {
	for _, lastSchema := range []uint16{game.NotifyPlayerKilled, game.NotifyPlayerDieEvent} {
		name := "last-killed"
		if lastSchema == game.NotifyPlayerDieEvent {
			name = "last-death"
		}
		t.Run(name, func(t *testing.T) {
			server, owner, peer, _ := newAdventureKillTransitionFixture(t)
			first := sendAdventureTransitionEvent(t, server, owner, 1, game.NotifyPlayerKilled,
				adventureTransitionKilledBody(t, 30001, peer.Profile.PlayerID, 1000))
			if len(first.response) == 0 || first.completeAdventureAfterSend {
				t.Fatalf("first kill unexpectedly concluded: %+v", first)
			}
			body := adventureTransitionKilledBody(t, 30001, owner.Profile.PlayerID, 1001)
			if lastSchema == game.NotifyPlayerDieEvent {
				body = adventureTransitionDeathBody(t, owner.Profile.PlayerID, 1001)
			}
			last := sendAdventureTransitionEvent(t, server, owner, 2, lastSchema, body)
			if len(last.response) == 0 || len(last.followUp) != 0 || len(last.startFollowUp) == 0 || !last.completeAdventureAfterSend || last.adventureRoomSettlement == nil {
				t.Fatalf("last confirmed death lost team settlement: %+v", last)
			}
			inspection, err := game.InspectLocalPacket(last.startFollowUp)
			if err != nil {
				t.Fatal(err)
			}
			notify, err := game.ParseNotifyGameEventPayload(inspection.Payload)
			if err != nil || notify.Schema != game.NotifyGameOverEvent {
				t.Fatalf("terminal notify = %+v, err=%v", notify, err)
			}
			over, err := game.ParseGameOverData(notify.Body)
			if err != nil || over.GameMode != game.SettlementGameModeAdventure || len(over.Results) != 2 {
				t.Fatalf("terminal result = %+v, err=%v", over, err)
			}
			for _, result := range over.Results {
				if result.Result != game.GameResultLoss {
					t.Fatalf("team death result = %+v", result)
				}
			}
			duplicate := sendAdventureTransitionEvent(t, server, owner, 3, lastSchema, body)
			if len(duplicate.response) == 0 || len(duplicate.startFollowUp) != 0 || duplicate.completeAdventureAfterSend || duplicate.adventureRoomSettlement != nil {
				t.Fatalf("duplicate death concluded twice: %+v", duplicate)
			}
			lateDeath := sendAdventureTransitionEvent(t, server, owner, 4, game.NotifyPlayerDieEvent, adventureTransitionDeathBody(t, peer.Profile.PlayerID, 1000))
			if len(lateDeath.startFollowUp) != 0 || lateDeath.completeAdventureAfterSend {
				t.Fatal("0x0FA7 following a confirmed kill concluded a second time")
			}
			if err = server.completeAdventureRoomMatch(owner, "terminal-kill", *last.adventureRoomSettlement); err != nil {
				t.Fatal(err)
			}
			state, err := server.sessionRoom(owner)
			if err != nil || state.Snapshot().Phase != roomstate.PhasePreparing || owner.CurrentGameID != 0 || peer.CurrentGameID != 0 {
				t.Fatalf("terminal kill did not return both peers to preparation: err=%v", err)
			}
			readyPayload := binary.BigEndian.AppendUint32(nil, peer.UIN)
			readyPayload = binary.BigEndian.AppendUint32(readyPayload, 2000)
			ready := testLocalRoutedPacketWithPayload(t, game.ReadyCommand, 3, 0xffff, owner.RoomID, peer.UIN, readyPayload)
			readyResult := server.handleRoomMessage(ListenerConfig{Response: ResponseConfig{QQTRoomList: true}}, peer, "next-ready", ready)
			if len(readyResult.response) == 0 || len(readyResult.followUp) == 0 {
				t.Fatal("surviving connection could not enter a real ready state after settlement")
			}
			for _, member := range state.Snapshot().Members {
				if member.PlayerID == peer.Profile.PlayerID && !member.Ready {
					t.Fatal("native ready acknowledgement did not update authoritative readiness")
				}
			}
		})
	}
}

func TestAdventureNextMapKilledNotificationRequiresArbitratorAndCurrentVictim(t *testing.T) {
	for _, test := range []struct {
		name           string
		peerReporter   bool
		source, target uint16
		wantACK        bool
	}{
		{name: "non-arbitrator", peerReporter: true, source: 30001, target: 1},
		{name: "unknown-human-target", source: 30001, target: 99, wantACK: true},
		{name: "native-NPC-target", source: 1, target: 30001, wantACK: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			server, owner, peer, battle := newAdventureKillTransitionFixture(t)
			reporter := owner
			if test.peerReporter {
				reporter = peer
			}
			result := sendAdventureTransitionEvent(t, server, reporter, 1, game.NotifyPlayerKilled,
				adventureTransitionKilledBody(t, test.source, test.target, 1000))
			if (len(result.response) != 0) != test.wantACK || len(result.startFollowUp) != 0 || result.completeAdventureAfterSend {
				t.Fatalf("kill report authority/target boundary: %+v", result)
			}
			transition, err := battle.PrepareNextStage(owner.Profile.PlayerID)
			if err != nil || len(transition.Survivors) != 2 || len(transition.SettledOut) != 0 {
				t.Fatalf("untrusted kill mutated lifecycle: %+v, err=%v", transition, err)
			}
		})
	}
}

func TestAdventureNextMapKillRequestDoesNotConfirmDeath(t *testing.T) {
	server, owner, peer, battle := newAdventureKillTransitionFixture(t)
	body, err := (game.PlayerInteractionEvent{PlayerID: owner.Profile.PlayerID, DestinationPlayerID: peer.Profile.PlayerID, ClientTime: 1000}).MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	result := sendAdventureTransitionEvent(t, server, owner, 1, game.RequestKillPlayer, body)
	if len(result.response) == 0 || result.completeAdventureAfterSend {
		t.Fatalf("kill request audit failed: %+v", result)
	}
	transition, err := battle.PrepareNextStage(peer.Profile.PlayerID)
	if err != nil || len(transition.Survivors) != 2 || len(transition.SettledOut) != 0 {
		t.Fatalf("unconfirmed kill request eliminated its target: %+v, err=%v", transition, err)
	}
}

func TestAdventureNextMapDelayedEliminatedDeathCannotCountAsNPC(t *testing.T) {
	server, owner, peer, battle := newAdventureKillTransitionFixture(t)
	if _, err := battle.RecordDeath(peer.Profile.PlayerID); err != nil {
		t.Fatal(err)
	}
	transition, err := battle.PrepareNextStage(owner.Profile.PlayerID)
	if err != nil {
		t.Fatal(err)
	}
	if err = battle.AdvanceStageWithRule(1602, 9, 2, owner.Profile.PlayerID, transition.Survivors); err != nil {
		t.Fatal(err)
	}
	server.projectRoomAdventureStageFromLockedSession(nil, owner.RoomID, owner.CurrentGameID, 78, 1602, adventureParticipantIDs(transition.Survivors))
	result := sendAdventureTransitionEvent(t, server, owner, 1, game.NotifyPlayerDieEvent, adventureTransitionDeathBody(t, peer.Profile.PlayerID, 1000))
	statistics, err := battle.PlayerStatistics(owner.Profile.PlayerID)
	if err != nil || len(result.response) == 0 || statistics.KillCount != 0 || battle.CanAdvanceStage() || result.completeAdventureAfterSend {
		t.Fatalf("old human death corrupted next-stage NPC progress: stats=%+v result=%+v err=%v", statistics, result, err)
	}
	// A real native NPC still contributes once through the original death path.
	npc := sendAdventureTransitionEvent(t, server, owner, 2, game.NotifyPlayerDieEvent, adventureTransitionDeathBody(t, 30001, 1001))
	statistics, err = battle.PlayerStatistics(owner.Profile.PlayerID)
	if err != nil || len(npc.response) == 0 || statistics.KillCount != 1 || battle.CanAdvanceStage() {
		t.Fatalf("native NPC progress was lost: stats=%+v result=%+v err=%v", statistics, npc, err)
	}
}
