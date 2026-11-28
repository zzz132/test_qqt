package probe

import (
	"encoding/binary"
	"io"
	"sync"
	"testing"
	"time"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

func TestQuickJoinRandomizesEligibleRooms(t *testing.T) {
	server := &Server{logWriter: io.Discard}
	t.Cleanup(server.roomActors.close)
	const gameType = byte(roomstate.GameTypeAdventure)
	for id := uint16(1); id <= 2; id++ {
		if err := server.createSessionRoom(contestRoomSession(id, ""), id, gameType); err != nil {
			t.Fatal(err)
		}
	}
	peer := contestRoomSession(3, "")
	if err := server.worldState().EnterLobby(peer.UIN, peer.Profile); err != nil {
		t.Fatal(err)
	}
	seen := make(map[uint16]bool)
	for i := 0; i < 48 && len(seen) < 2; i++ {
		id, _, err := server.quickJoinSessionRoom(peer, game.JoinRoomRequest{UIN: peer.UIN, GameType: gameType})
		if err != nil || (id != 1 && id != 2) {
			t.Fatalf("quick join = %d, %v", id, err)
		}
		seen[id] = true
		if _, err := server.leaveSessionRoom(peer, roomstate.LeaveVoluntary); err != nil {
			t.Fatal(err)
		}
	}
	if len(seen) != 2 {
		t.Fatalf("quick join repeatedly selected the same room: %v", seen)
	}
}

func TestQuickJoinRetriesRoomThatChangesWhileQueued(t *testing.T) {
	for _, change := range []string{"last seat closes", "match starts"} {
		t.Run(change, func(t *testing.T) {
			server := &Server{logWriter: io.Discard}
			t.Cleanup(server.roomActors.close)
			const gameType = byte(roomstate.GameTypeAdventure)
			ready := make(chan struct{}, 2)
			release := make(chan struct{})
			var releaseOnce sync.Once
			unblock := func() { releaseOnce.Do(func() { close(release) }) }
			defer unblock()
			changed := make(chan error, 2)
			var firstRoom uint16
			for id := uint16(1); id <= 2; id++ {
				if err := server.createSessionRoom(contestRoomSession(id, ""), id, gameType); err != nil {
					t.Fatal(err)
				}
				go func() {
					changed <- runRoomActor(server, id, "change-before-quick-join", func() error {
						ready <- struct{}{}
						<-release
						if id != firstRoom {
							return nil
						}
						state, _ := server.worldState().Room(id)
						if change == "match starts" {
							_, err := state.StartMatch(42)
							return err
						}
						ownerSeat := state.Snapshot().Members[0].SeatID
						for seat := byte(1); seat <= roomstate.RoomSeatCount; seat++ {
							if seat != ownerSeat {
								if _, err := state.SetSeatLocked(id, seat, true); err != nil {
									return err
								}
							}
						}
						return nil
					})
				}()
			}
			<-ready
			<-ready
			peer := contestRoomSession(3, "")
			if err := server.worldState().EnterLobby(peer.UIN, peer.Profile); err != nil {
				t.Fatal(err)
			}
			type result struct {
				id  uint16
				err error
			}
			joined := make(chan result, 1)
			go func() {
				id, _, err := server.quickJoinSessionRoom(peer, game.JoinRoomRequest{UIN: peer.UIN, GameType: gameType})
				joined <- result{id, err}
			}()
			deadline := time.Now().Add(3 * time.Second)
			for firstRoom == 0 && time.Now().Before(deadline) {
				for id := uint16(1); id <= 2; id++ {
					if len(server.roomActors.shards[id].commands) != 0 {
						firstRoom = id
						break
					}
				}
				if firstRoom == 0 {
					time.Sleep(time.Millisecond)
				}
			}
			if firstRoom == 0 {
				t.Fatal("quick join did not queue for either room")
			}
			unblock()
			for i := 0; i < 2; i++ {
				if err := <-changed; err != nil {
					t.Fatal(err)
				}
			}
			got := <-joined
			if got.err != nil || got.id != 3-firstRoom || peer.RoomID != got.id {
				t.Fatalf("first room %d, quick join = %d, %v, session room %d", firstRoom, got.id, got.err, peer.RoomID)
			}
		})
	}
}

func TestEmptyQuickJoinRespondsAndLeavesCreateRoomAvailable(t *testing.T) {
	const uin uint32 = 1_000_001
	server := &Server{logWriter: io.Discard}
	profile := game.DefaultPlayerProfile()
	session := &connectionSession{UIN: uin, Profile: profile}
	if err := server.worldState().EnterLobby(uin, profile); err != nil {
		t.Fatal(err)
	}

	joinPayload := make([]byte, 9)
	binary.BigEndian.PutUint32(joinPayload[0:4], uin)
	joinPayload[8] = byte(roomstate.GameTypeCompetitiveNoItem)
	joinPacket := testLocalRoutedPacketWithPayload(t, game.JoinRoomCommand, 2, 0xFFFF, 1, uin, joinPayload)
	joinResult := server.handleLobbyMessage(ListenerConfig{Response: ResponseConfig{QQTRoomList: true}}, session, "empty-quick-join", joinPacket)
	if !joinResult.handled || len(joinResult.response) == 0 || session.RoomID != 0 {
		t.Fatalf("empty quick join result=%+v room=%d", joinResult, session.RoomID)
	}
	inspection, err := game.InspectLocalPacket(joinResult.response)
	if err != nil {
		t.Fatal(err)
	}
	if inspection.Command != game.JoinRoomCommand || game.EnterRoomResultID(binary.BigEndian.Uint16(inspection.Payload[0:2])) != game.EnterRoomResultRoomUnavailable {
		t.Fatalf("empty quick join response command=0x%04X payload=%X", inspection.Command, inspection.Payload)
	}

	createPayload := make([]byte, 50)
	binary.BigEndian.PutUint32(createPayload[0:4], uin)
	copy(createPayload[8:28], []byte("after-quick-join"))
	createPayload[45] = byte(roomstate.GameTypeCompetitiveNoItem)
	createPacket := testLocalRoutedPacketWithPayload(t, game.CreateRoomCommand, 2, 0xFFFF, 1, uin, createPayload)
	createResult := server.handleLobbyMessage(ListenerConfig{Response: ResponseConfig{QQTCreateRoomSuccess: true}}, session, "create-after-empty-join", createPacket)
	if !createResult.handled || len(createResult.response) == 0 || session.RoomID == 0 {
		t.Fatalf("create after empty quick join result=%+v room=%d", createResult, session.RoomID)
	}
}
