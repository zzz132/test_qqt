package probe

import (
	"encoding/binary"
	"net"
	"testing"
	"time"

	"qqtang/internal/game/itemdelivery"
	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

type handoffRecordingConn struct {
	net.Conn
	frames chan []byte
}

func (c *handoffRecordingConn) Write(data []byte) (int, error) {
	c.frames <- append([]byte(nil), data...)
	return len(data), nil
}
func recordHandoffFrames(t *testing.T, server *Server, peer *connectionSession) <-chan []byte {
	t.Helper()
	conn := &handoffRecordingConn{Conn: peer.connection, frames: make(chan []byte, 64)}
	server.liveMu.Lock()
	delete(server.liveSessions, peer.connection)
	peer.connection = conn
	server.liveSessions[conn] = peer
	server.liveMu.Unlock()
	body := make([]byte, 8)
	binary.BigEndian.PutUint32(body, peer.UIN)
	peer.notePacket(testLocalRoutedPacketWithPayload(t, game.LeaveRoomCommand, 3, 0xffff, peer.RoomID, peer.UIN, body))
	return conn.frames
}
func assertHandoffFrames(t *testing.T, frames <-chan []byte, next uint16) {
	t.Helper()
	want := []uint16{game.LeaveRoomNotifyCommand, game.NotifyChangeArbitrator, itemdelivery.ReceiptSchema}
	for _, kind := range want {
		select {
		case packet := <-frames:
			header, err := game.InspectLocalPacket(packet)
			if err != nil {
				t.Fatal(err)
			}
			if kind == game.LeaveRoomNotifyCommand {
				if header.Command != kind || binary.BigEndian.Uint16(header.Payload[2:4]) != next {
					t.Fatalf("leave projection: %+v", header)
				}
			} else {
				event, err := game.ParseNotifyGameEventPayload(header.Payload)
				if header.Command != game.GameEventNotifyCommand || err != nil || event.Schema != kind {
					t.Fatalf("handoff order: want %x got %+v/%v", kind, event, err)
				}
				if kind == game.NotifyChangeArbitrator && binary.BigEndian.Uint16(event.Body[:2]) != next {
					t.Fatal("wrong native arbitrator")
				}
				if kind == itemdelivery.ReceiptSchema {
					receipt, err := itemdelivery.ParseReceipt(event.Body)
					if err != nil || receipt.Kind != itemdelivery.ReceiptEpoch || receipt.AuthorID != next {
						t.Fatalf("delivery epoch %+v/%v", receipt, err)
					}
				}
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("handoff stalled before %x", kind)
		}
	}
}
func TestBossHandoffDoesNotWaitForDepartingDatabase(t *testing.T) {
	server, owner, peer, battle := newBossCoinUDPFixture(t)
	defer func() { server.roomActors.close(); server.roomActors.wait() }()
	frames := recordHandoffFrames(t, server, peer)
	for _, s := range []*connectionSession{owner, peer} {
		s.Profile.Identity = 0
		s.Profile.Inventory = nil
		s.Profile.GameInfo.Money = 625
	}
	db := retrySettlementDatabase(t, server, []*connectionSession{owner, peer})
	defer server.playerStore.Close()
	server.authenticationState = newAuthenticationState()
	_, receipt := coinUDPBatch(t, 77, 1, 1, game.NotifyPlayerGetItem, 101)
	server.observeBossCoinUDPPickups(owner, 7, receipt)
	if err := server.initializeWorkbookDelivery(game.GameBeginData{GameID: 77, MapID: 906, ArbitratorPlayerID: 1}); err != nil {
		t.Fatal(err)
	}
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err = tx.Exec("UPDATE local_players SET uin=uin WHERE uin=1000001"); err != nil {
		t.Fatal(err)
	}
	body := make([]byte, 8)
	binary.BigEndian.PutUint32(body, owner.UIN)
	request := testLocalRoutedPacketWithPayload(t, game.LeaveRoomCommand, 3, 0xffff, 7, owner.UIN, body)
	done := make(chan bool, 1)
	go func() {
		done <- server.handleTCPMessage(owner.connection, ListenerConfig{Response: ResponseConfig{QQTRoomList: true}}, owner, "owner-exit", "local", owner.remoteAddress, request)
	}()
	assertHandoffFrames(t, frames, 2)
	// The original connection has not completed persistence, but this room's
	// actor and shared scene must already be usable by the elected successor.
	select {
	case <-done:
		t.Fatal("quit persistence did not wait for locked database")
	default:
	}
	actorDone := make(chan error, 1)
	go func() {
		actorDone <- runRoomActor(server, 7, "post-handoff-boss-action", func() error {
			packet := game.GameplayDataPackage{GameID: 77, PlayerID: 2, Messages: []game.BattleMessageData{qqt2AuthorityBomb(t, 30001, game.PlayerUseBomb)}}
			return validateNativeEventActors(packet, 2, battle, nil)
		})
	}()
	select {
	case err = <-actorDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("remaining room still blocked on departing account")
	}
	if current, _ := server.competitiveBattle(77); current != battle {
		t.Fatal("handoff recreated the battle")
	}
	if _, closed := battle.ConcludedResolution(); closed {
		t.Fatal("handoff concluded live boss")
	}
	if battle.SceneRewards()[1].Money != 100 {
		t.Fatal("handoff lost accepted pickup")
	}
	if err = tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	select {
	case ok := <-done:
		if !ok {
			t.Fatal("leave reply failed")
		}
	case <-time.After(4 * time.Second):
		t.Fatal("departure did not finish after database release")
	}
	stored, err := server.playerStore.Load(t.Context(), 1000001)
	if err != nil || stored.GameInfo.Money != 625 {
		t.Fatalf("departing wallet %d/%v", stored.GameInfo.Money, err)
	}
	if owner.CurrentGameID != 0 || owner.RoomID != 0 {
		t.Fatal("frozen settlement restored stale membership")
	}
}

func TestBossHandoffSuccessiveOwnersPreserveRoundAndDelivery(t *testing.T) {
	server, owner, peer := newRoomPeerUDPTestServerForMode(t, roomstate.GameTypeCompetitiveNoItem)
	defer func() { server.roomActors.close(); server.roomActors.wait() }()
	thirdServer, thirdClient := net.Pipe()
	defer thirdServer.Close()
	defer thirdClient.Close()
	profile := game.DefaultPlayerProfile()
	profile.PlayerID = 3
	third := &connectionSession{UIN: 1000003, Profile: profile, connection: thirdServer, remoteAddress: "127.0.0.1:41003"}
	if err := server.worldState().EnterLobby(third.UIN, third.Profile); err != nil {
		t.Fatal(err)
	}
	if _, err := server.worldState().JoinRoom(third.UIN, third.Profile, 7, third.Profile.GameInfo.RoleID, 3); err != nil {
		t.Fatal(err)
	}
	third.setRoomID(7)
	third.worldUIN = third.UIN
	third.setUIN(third.UIN)
	server.liveSessions[thirdServer] = third
	frames := recordHandoffFrames(t, server, third)
	for _, s := range []*connectionSession{peer, third} {
		if _, err := server.worldState().SetReady(s.UIN, true); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := server.worldState().StartMatchWithID(owner.UIN, 77); err != nil {
		t.Fatal(err)
	}
	battle, err := match.NewCompetitiveBattleWithRuleConfig(77, 906, 1, []match.CompetitiveParticipant{{PlayerID: 1, RoleID: 7, TeamID: 1}, {PlayerID: 2, RoleID: 8, TeamID: 1}, {PlayerID: 3, RoleID: 9, TeamID: 1}}, match.CompetitiveRuleConfig{ConclusionPolicy: match.CompetitiveConclusionClientRule, Objective: match.CompetitiveObjectiveBoss, TeamTopology: match.CompetitiveTeamsCooperative, BossEntityIDs: []uint16{30001}, BossID: "christmas_griffin"})
	if err != nil {
		t.Fatal(err)
	}
	server.competitiveBattles = map[uint32]*match.CompetitiveBattle{77: battle}
	for _, s := range []*connectionSession{owner, peer, third} {
		s.CurrentGameID = 77
	}
	if err = server.initializeWorkbookDelivery(game.GameBeginData{GameID: 77, MapID: 906, ArbitratorPlayerID: 1}); err != nil {
		t.Fatal(err)
	}
	for _, entry := range []struct {
		session *connectionSession
		next    uint16
	}{{owner, 2}, {peer, 3}} {
		var work departureWork
		err = runRoomActor(server, 7, "successive-host-exit", func() error {
			entry.session.mu.Lock()
			defer entry.session.mu.Unlock()
			entry.session.departureWork = &work
			defer func() { entry.session.departureWork = nil }()
			return server.handleActiveAdventureExitToLobby(entry.session, "owner-exit")
		})
		if err != nil {
			t.Fatal(err)
		}
		assertHandoffFrames(t, frames, entry.next)
		packet := game.GameplayDataPackage{GameID: 77, PlayerID: entry.next, Messages: []game.BattleMessageData{qqt2AuthorityBomb(t, 30001, game.PlayerUseBomb)}}
		if err = validateNativeEventActors(packet, entry.next, battle, nil); err != nil {
			t.Fatal(err)
		}
		if err = validateNativeEventActors(packet, entry.session.Profile.PlayerID, battle, nil); err == nil {
			t.Fatal("departed controller still accepted")
		}
		if len(work.callbacks) != 1 {
			t.Fatalf("personal work count %d", len(work.callbacks))
		}
		work.drain()
		if current, _ := server.competitiveBattle(77); current != battle {
			t.Fatal("battle replaced")
		}
		if _, closed := battle.ConcludedResolution(); closed {
			t.Fatal("remaining boss round ended")
		}
	}
	resolution, err := battle.RecordCompetitiveBossDeathEvent(30001, 1000, nil)
	if err != nil || !resolution.NewlyConcluded {
		t.Fatalf("successor cannot finish original boss: %+v/%v", resolution, err)
	}
}
