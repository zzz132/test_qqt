package probe

import (
	"encoding/binary"
	"io"
	"net"
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/capture"
	"qqtang/internal/protocol/game"
)

func TestAdventureGameBeginSendsSecondsToNativePVEClock(t *testing.T) {
	server := &Server{}
	session := &connectionSession{Profile: game.DefaultPlayerProfile(), CurrentGameID: 9}
	participants := []match.AdventureParticipant{{PlayerID: session.Profile.PlayerID, RoleID: 1, TeamID: 1}}
	data, err := server.newAdventureGameData(session, 9, mapdata.AdventureMap{ID: 1601}, session.Profile.PlayerID, participants)
	if err != nil {
		t.Fatal(err)
	}
	wire, err := data.MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	seconds := binary.BigEndian.Uint32(wire[len(wire)-4:])
	if seconds != 1500 || time.Duration(seconds)*time.Second != match.AdventureTimeLimit {
		t.Fatalf("native PVE wire duration = %d seconds; want 1500", seconds)
	}
	if err := server.replaceAdventureBattle(9, 1601, participants[0].PlayerID, participants); err != nil {
		t.Fatal(err)
	}
	battle, _ := server.adventureBattle(9)
	next, err := server.newAdventureGameData(session, 10, mapdata.AdventureMap{ID: 1602}, participants[0].PlayerID, participants)
	if err != nil || next.GameID != 10 || next.GameTime != 1500 {
		t.Fatalf("next-scene wire clock = %+v, %v", next, err)
	}
	if err := battle.AdvanceStage(1602, participants[0].PlayerID, participants); err != nil {
		t.Fatal(err)
	}
	if got := battle.RemainingSeconds(time.Now()); got != 1500 {
		t.Fatalf("new scene authoritative clock = %d", got)
	}
}

func TestAdventureTimeoutPushesLossToEveryPlayerAndSettlesOnce(t *testing.T) {
	cap, err := capture.Open(filepath.Join(t.TempDir(), "capture.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer cap.Close()
	server := &Server{logWriter: io.Discard, capture: cap, liveSessions: make(map[net.Conn]*connectionSession)}
	var sessions []*connectionSession
	type received struct {
		over game.GameOverData
		err  error
	}
	packets := make(chan received, 16)
	for i := range 2 {
		serverEnd, clientEnd := net.Pipe()
		defer serverEnd.Close()
		defer clientEnd.Close()
		_ = clientEnd.SetReadDeadline(time.Now().Add(5 * time.Second))
		profile := game.DefaultPlayerProfile()
		profile.PlayerID = uint16(i + 1)
		session := &connectionSession{UIN: uint32(1_000_001 + i), Profile: profile, connection: serverEnd}
		session.setUIN(session.UIN)
		server.liveSessions[serverEnd] = session
		sessions = append(sessions, session)
		go func() {
			for {
				header := make([]byte, 4)
				if _, err := io.ReadFull(clientEnd, header); err != nil {
					return
				}
				size := binary.BigEndian.Uint32(header)
				if size < 4 || size > 65536 {
					return
				}
				packet := make([]byte, size)
				copy(packet, header)
				if _, err := io.ReadFull(clientEnd, packet[4:]); err != nil {
					return
				}
				inspection, err := game.InspectLocalPacket(packet)
				if err != nil {
					packets <- received{err: err}
					return
				}
				if inspection.Command != game.GameEventNotifyCommand {
					continue
				}
				event, err := game.ParseNotifyGameEventPayload(inspection.Payload)
				if err == nil && event.Schema == game.NotifyGameOverEvent {
					over, err := game.ParseGameOverData(event.Body)
					packets <- received{over: over, err: err}
				}
			}
		}()
	}
	owner, peer := sessions[0], sessions[1]
	if err := server.createSessionRoom(owner, 1, byte(roomstate.GameTypeAdventure)); err != nil {
		t.Fatal(err)
	}
	if err := server.worldState().EnterLobby(peer.UIN, peer.Profile); err != nil {
		t.Fatal(err)
	}
	if _, err := server.worldState().JoinRoom(peer.UIN, peer.Profile, owner.RoomID, peer.Profile.GameInfo.RoleID, 1); err != nil {
		t.Fatal(err)
	}
	peer.setRoomID(owner.RoomID)
	peer.worldUIN = peer.UIN
	if _, err := server.worldState().SetReady(peer.UIN, true); err != nil {
		t.Fatal(err)
	}
	const gameID uint32 = 88
	if _, err := server.worldState().StartMatchWithID(owner.UIN, gameID); err != nil {
		t.Fatal(err)
	}
	participants, err := server.localAdventureParticipants(owner)
	if err != nil {
		t.Fatal(err)
	}
	if err := server.replaceAdventureBattle(gameID, 1601, owner.Profile.PlayerID, participants); err != nil {
		t.Fatal(err)
	}
	server.projectRoomMatch(owner.RoomID, gameID, 1601)
	for _, session := range sessions {
		session.notePacket(testLocalRoutedPacket(t, game.GameEventRequestCommand, 4, 0xffff, owner.RoomID, session.UIN))
	}
	battle, _ := server.adventureBattle(gameID)
	if _, err := battle.RecordNPCDeath(100); err != nil {
		t.Fatal(err)
	}
	if _, err := battle.RecordDeath(peer.Profile.PlayerID); err != nil {
		t.Fatal(err)
	}
	schedule := adventureTimeoutSchedule{RoomID: owner.RoomID, GameID: gameID, Battle: battle, Deadline: battle.Deadline()}
	if err := server.completeAdventureTimeoutOnRoomActor(schedule, battle.Deadline()); err != nil {
		t.Fatal(err)
	}
	for range sessions {
		select {
		case got := <-packets:
			if got.err != nil || got.over.GameMode != game.SettlementGameModeAdventure || got.over.Time != 1_500_000 || len(got.over.Results) != 2 {
				t.Fatalf("timeout notification = %+v, %v", got.over, got.err)
			}
			for _, result := range got.over.Results {
				if result.Result != game.GameResultLoss {
					t.Fatalf("timeout result is not loss: %+v", result)
				}
			}
		case <-time.After(3 * time.Second):
			t.Fatal("missing timeout notification")
		}
	}
	for _, session := range sessions {
		if session.CurrentGameID != 0 || session.CurrentMapID != 0 || session.RoomID != schedule.RoomID {
			t.Fatalf("timeout did not return participant to retained room: %+v", session)
		}
	}
	before := owner.Profile.GameInfo.ExtPoint
	if err := server.completeAdventureTimeoutOnRoomActor(schedule, battle.Deadline().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if owner.Profile.GameInfo.ExtPoint != before {
		t.Fatal("duplicate timeout changed rewards")
	}
	// A stale callback must not settle a replacement battle, even with the
	// same registry key (normal world allocation also uses a fresh GameID).
	if err := server.replaceAdventureBattle(gameID, 1601, participants[0].PlayerID, participants); err != nil {
		t.Fatal(err)
	}
	replacement, _ := server.adventureBattle(gameID)
	if err := server.completeAdventureTimeoutOnRoomActor(schedule, battle.Deadline().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, ended := replacement.AuthoritativeFinalResults(); ended {
		t.Fatal("old timeout concluded replacement battle")
	}
}

func TestAdventureOldStageTimeoutCannotEndNewStageEvenWhenDelayed(t *testing.T) {
	participants := []match.AdventureParticipant{{PlayerID: 1, RoleID: 1, TeamID: 1}}
	battle, err := match.NewAdventureBattle(7, 1601, 1, participants)
	if err != nil {
		t.Fatal(err)
	}
	server := &Server{battles: map[uint32]*match.AdventureBattle{7: battle}, logWriter: io.Discard}
	old := adventureTimeoutSchedule{RoomID: 1, GameID: 7, Battle: battle, Deadline: battle.Deadline()}
	old.Stage, old.Deadline = battle.StageClock()
	if err := battle.AdvanceStage(1602, 1, participants); err != nil {
		t.Fatal(err)
	}
	current := adventureTimeoutSchedule{RoomID: 1, GameID: 7, Battle: battle, Deadline: battle.Deadline()}
	current.Stage, current.Deadline = battle.StageClock()
	if old.Stage == current.Stage {
		t.Fatal("stage timer identity was not reset")
	}
	for _, now := range []time.Time{old.Deadline, current.Deadline.Add(time.Hour)} {
		if err := server.completeAdventureTimeoutOnRoomActor(old, now); err != nil {
			t.Fatal(err)
		}
		if _, ended := battle.AuthoritativeFinalResults(); ended {
			t.Fatal("stale previous-stage timer ended the current stage")
		}
	}
	if err := server.completeAdventureTimeoutOnRoomActor(current, current.Deadline.Add(-time.Nanosecond)); err != nil {
		t.Fatal(err)
	}
	if _, ended := battle.AuthoritativeFinalResults(); ended {
		t.Fatal("current-stage timer ended early")
	}
	if err := server.completeAdventureTimeoutOnRoomActor(current, current.Deadline); err != nil {
		t.Fatal(err)
	}
	if players, ended := battle.AuthoritativeFinalResults(); !ended || len(players) != 1 || players[0].Won {
		t.Fatalf("current-stage deadline did not conclude loss: %+v, %t", players, ended)
	}
}
