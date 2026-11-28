package probe

import (
	"encoding/binary"
	"fmt"
	"reflect"
	"strings"
	"testing"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

func TestRoomOwnerAutomaticReadyAfterTransferBroadcastsCommittedFalse(t *testing.T) {
	server, owner, peer, state := readyTimeoutParty(t)
	before := state.Snapshot()
	if _, err := server.worldState().TransferNextRoomOwner(owner.UIN, before.Signup.Instance, before.Revision); err != nil {
		t.Fatal(err)
	}
	newOwner := state.Snapshot()
	for n := 0; n < 3; n++ {
		body := binary.BigEndian.AppendUint32(nil, peer.UIN)
		body = binary.BigEndian.AppendUint32(body, uint32(n))
		packet := testLocalRoutedPacketWithPayload(t, game.ReadyCommand, 3, 0xffff, peer.RoomID, peer.UIN, body)
		result := server.handleRoomMessage(ListenerConfig{Response: ResponseConfig{QQTRoomList: true}}, peer, "automatic-ready", packet)
		frame, err := game.InspectLocalPacket(result.followUp)
		if err != nil || frame.Command != game.ReadyStateNotifyCommand || len(frame.Payload) != 7 || frame.Payload[6] != 0 {
			t.Fatal("stale automatic READY was rebroadcast as ready", result.result, err)
		}
		if after := state.Snapshot(); after.Revision != newOwner.Revision || after.Phase != roomstate.PhasePreparing || after.ActiveGameID != 0 {
			t.Fatal("automatic READY mutated owner or started a game", after)
		}
	}
	// The former host may now ready normally, and the new host's explicit
	// GAME_START still reaches the ordinary start transition.
	if _, err := server.worldState().SetReady(owner.UIN, true); err != nil {
		t.Fatal(err)
	}
	if _, err := server.worldState().StartMatchWithID(peer.UIN, 777); err != nil {
		t.Fatal("new owner cannot GAME_START after automatic READY", err)
	}
	if _, err := server.worldState().TransferNextRoomOwner(peer.UIN, newOwner.Signup.Instance, newOwner.Revision); err == nil {
		t.Fatal("stale transfer entered running match")
	}
}

func TestRoomOwnerTransferAndExplicitStartCommitOnlyOneTransition(t *testing.T) {
	for n := 0; n < 12; n++ {
		server, owner, peer, state := readyTimeoutParty(t)
		before := state.Snapshot()
		start := make(chan struct{})
		results := make(chan error, 2)
		go func() {
			<-start
			_, err := server.worldState().TransferNextRoomOwner(owner.UIN, before.Signup.Instance, before.Revision)
			results <- err
		}()
		go func() { <-start; _, err := server.worldState().StartMatchWithID(owner.UIN, 777); results <- err }()
		close(start)
		a, b := <-results, <-results
		if (a == nil) == (b == nil) {
			t.Fatal("start and transfer did not commit exactly one transition", a, b)
		}
		after := state.Snapshot()
		if after.Phase == roomstate.PhaseInMatch {
			if after.OwnerID != owner.Profile.PlayerID || after.ActiveGameID != 777 {
				t.Fatal("running match changed owner", after)
			}
		} else if after.Phase != roomstate.PhasePreparing || after.OwnerID != peer.Profile.PlayerID || after.ActiveGameID != 0 {
			t.Fatal("transfer left partial game state", after)
		}
	}
}

func ownerTransferArgs(s roomstate.Snapshot) []string {
	return []string{"room-options", "transfer", fmt.Sprint(s.RoomID), fmt.Sprint(s.Signup.Instance), fmt.Sprint(s.Revision)}
}

func TestRoomOwnerManualTransferAndNativeDepartureStillHandsOver(t *testing.T) {
	for _, reason := range []roomstate.LeaveReason{roomstate.LeaveVoluntary, roomstate.LeaveDisconnected} {
		server, owner, peer, state := readyTimeoutParty(t)
		for _, player := range []*connectionSession{owner, peer} {
			r := server.handleRoomOwnerTransfer(player, nil, []string{"room-options", "owner-sync", "1"}, true)
			if r.result != "qqt_room_owner_transfer_ready" || !player.roomOwnerTransferReady.Load() {
				t.Fatal("capability registration failed", r.result)
			}
		}
		before := state.Snapshot()
		for n := 0; n < 4; n++ {
			current := state.Snapshot()
			actor := owner
			if current.OwnerID == peer.Profile.PlayerID {
				actor = peer
			}
			result := server.handleRoomOwnerTransfer(actor, nil, ownerTransferArgs(current), true)
			after := state.Snapshot()
			if !strings.HasPrefix(result.result, "qqt_room_owner_transferred_") || after.OwnerID == current.OwnerID {
				t.Fatal("manual handover failed", result.result, after)
			}
			for _, member := range after.Members {
				if member.Ready {
					t.Fatal("transferred owner/member is still ready")
				}
			}
			if !reflect.DeepEqual(before.Settings, after.Settings) {
				t.Fatal("transfer changed rules")
			}
			// Every successor can start after the other member readies. Merely
			// validate here so the next transfer exercises the same room.
			ready := peer
			if after.OwnerID == peer.Profile.PlayerID {
				ready = owner
			}
			if _, err := server.worldState().SetReady(ready.UIN, true); err != nil {
				t.Fatal(err)
			}
			if err := state.ValidateStart(after.OwnerID); err != nil {
				t.Fatal("handover deadlocked Start", err)
			}
			if _, err := state.TransferNextOwner(after.OwnerID, after.Signup.Instance, after.Revision); err == nil {
				t.Fatal("stale transfer replay accepted")
			}
		}

		departure, err := server.leaveSessionRoom(owner, reason)
		after := state.Snapshot()
		if err != nil || departure.NewOwnerID != peer.Profile.PlayerID || after.OwnerID != peer.Profile.PlayerID || len(after.Members) != 1 {
			t.Fatal("automatic handover broken", departure, after, err)
		}
		if !reflect.DeepEqual(after.Settings, before.Settings) {
			t.Fatal("automatic handover changed difficulty/settings")
		}
		projection, joined, err := server.enterSessionRoom(peer, game.EnterRoomRequest{UIN: peer.UIN, RoomID: before.RoomID})
		if err != nil || joined || projection.RoomOwnerID != peer.Profile.PlayerID {
			t.Fatal("native owner projection", projection, joined, err)
		}
		if _, err = projection.MarshalNetworkBinary(); err != nil {
			t.Fatal(err)
		}
		if _, err := server.worldState().UpdateMatchSettings(peer.UIN, after.Settings); err != nil {
			t.Fatal("automatic successor lost settings authority", err)
		}
	}
}

func TestRoomOwnerTransferRejectsInvalidSessionAndOldClients(t *testing.T) {
	for _, name := range []string{"peer_request", "outsider", "closed", "auxiliary", "peer_auxiliary", "peer_kicked", "not_in_room", "wrong_room", "wrong_instance", "wrong_revision", "extra_target", "old_peer", "departed_peer", "playing"} {
		t.Run(name, func(t *testing.T) {
			server, owner, peer, state := readyTimeoutParty(t)
			owner.roomOwnerTransferReady.Store(true)
			peer.roomOwnerTransferReady.Store(true)
			actor := owner
			inRoom := true
			args := ownerTransferArgs(state.Snapshot())
			switch name {
			case "peer_request":
				actor = peer
			case "outsider":
				clone := &connectionSession{UIN: 9000001, RoomID: owner.RoomID, Profile: owner.Profile}
				actor = clone
			case "closed":
				owner.transportClosed.Store(true)
			case "auxiliary":
				owner.auxiliary = true
			case "peer_auxiliary":
				peer.auxiliary = true
			case "peer_kicked":
				peer.moderationKicked.Store(true)
			case "not_in_room":
				inRoom = false
			case "wrong_room":
				args[2] = "999"
			case "wrong_instance":
				args[3] = "0"
			case "wrong_revision":
				args[4] = "0"
			case "extra_target":
				args = append(args, "2")
			case "old_peer":
				peer.roomOwnerTransferReady.Store(false)
			case "departed_peer":
				peer.transportClosed.Store(true)
			case "playing":
				if _, err := state.StartMatch(192); err != nil {
					t.Fatal(err)
				}
			}
			before := state.Snapshot()
			r := server.handleRoomOwnerTransfer(actor, nil, args, inRoom)
			if strings.Contains(r.result, "transferred_") || !reflect.DeepEqual(before, state.Snapshot()) {
				t.Fatal("rejection mutated room", r.result)
			}
		})
	}
}

func TestRoomOwnerTransferControlClassification(t *testing.T) {
	for _, command := range []string{"/qqt room-options transfer 7 1 2", "/qqt room-options owner-sync 1"} {
		if !isRoomOwnerTransferCommand(command) {
			t.Fatal(command)
		}
	}
	for _, command := range []string{"转让房主", "/qqt room-options", "/qqt room-options transferX", "/qqt screen off", "hello /qqt room-options transfer 7 1 2"} {
		if isRoomOwnerTransferCommand(command) {
			t.Fatal(command)
		}
	}
}
