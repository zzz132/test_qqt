package probe

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"golang.org/x/text/encoding/simplifiedchinese"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

// Match the private feature sender's ASCII content and ordinary authenticated
// room-chat envelope. The UI never supplies a target UIN or player ID.
func ownerButtonPacket(t *testing.T, actor *connectionSession, command string) []byte {
	t.Helper()
	body := make([]byte, game.RoomChatRequestSize)
	binary.BigEndian.PutUint32(body, actor.UIN)
	binary.BigEndian.PutUint16(body[8:], 0xffff)
	binary.BigEndian.PutUint16(body[10:], uint16(len(command)))
	copy(body[game.RoomChatHeaderSize:], command)
	return testLocalRoutedPacketWithPayload(t, game.RoomChatCommand, 3, 0xffff, actor.RoomID, actor.UIN, body)
}

func ownerButtonRegister(t *testing.T, f matchStartDeliveryFixture, actor *connectionSession) {
	t.Helper()
	request := ownerButtonPacket(t, actor, "/qqt room-options owner-sync 1")
	result := dispatchReadyReentry(t, f, actor, request)
	if result.result != "qqt_room_owner_transfer_ready" || !actor.roomOwnerTransferReady.Load() {
		t.Fatal("actual feature dispatcher did not register the client", result.result)
	}
	deliverReadyReentry(t, f, actor, request, result)
}

func ownerButtonCommand(state roomstate.Snapshot) string {
	return fmt.Sprintf("/qqt room-options transfer %d %d %d", state.RoomID, state.Signup.Instance, state.Revision)
}

func TestRoomOwnerButtonActualDispatchReentryAndNextStart(t *testing.T) {
	f := newMatchStartDeliveryFixture(t)
	state, _ := f.server.sessionRoom(f.owner)
	for _, actor := range []*connectionSession{f.owner, f.peer} {
		ownerButtonRegister(t, f, actor)
	}
	before := state.Snapshot()
	request := ownerButtonPacket(t, f.owner, ownerButtonCommand(before))
	result := dispatchReadyReentry(t, f, f.owner, request)
	after := state.Snapshot()
	if result.result != fmt.Sprintf("qqt_room_owner_transferred_%d", f.peer.Profile.PlayerID) ||
		after.OwnerID != f.peer.Profile.PlayerID || after.Phase != roomstate.PhasePreparing ||
		after.ActiveGameID != 0 || !reflect.DeepEqual(before.Settings, after.Settings) {
		t.Fatal("actual room button dispatch did not commit a safe handover", result.result, after)
	}
	for _, member := range after.Members {
		if member.Ready {
			t.Fatal("handover retained a stale ready flag")
		}
	}
	deliverReadyReentry(t, f, f.owner, request, result)
	for _, actor := range []*connectionSession{f.owner, f.peer} {
		// Both a former-owner duplicate and a new-owner replay of the old
		// instance/revision must be rejected without any room mutation.
		replay := ownerButtonPacket(t, actor, ownerButtonCommand(before))
		stale := dispatchReadyReentry(t, f, actor, replay)
		if stale.result != "qqt_room_owner_transfer_rejected" || !reflect.DeepEqual(after, state.Snapshot()) {
			t.Fatal("duplicate click replay changed the room", stale.result)
		}
		deliverReadyReentry(t, f, actor, replay, stale)
		// This is the real EnterRoom request made by the owner UI's refresh,
		// not a direct replacement of native owner fields in a test cache.
		body := make([]byte, 27)
		binary.BigEndian.PutUint32(body, actor.UIN)
		binary.BigEndian.PutUint16(body[8:], actor.RoomID)
		body[10] = actor.Profile.GameInfo.RoleID
		enter := testLocalRoutedPacketWithPayload(t, game.EnterRoomCommand, 3, 0xffff, actor.Profile.PlayerID, actor.UIN, body)
		projection := dispatchReadyReentry(t, f, actor, enter)
		wire, err := game.InspectLocalPacket(projection.response)
		if err != nil || !strings.HasPrefix(projection.result, "qqt_reenter_retained_room_") ||
			len(wire.Payload) < 19 || binary.BigEndian.Uint16(wire.Payload[8:10]) != after.OwnerID {
			t.Fatal("native retained-room projection did not publish the new owner", projection.result, err)
		}
		deliverReadyReentry(t, f, actor, enter, projection)
	}
	// The successor's automatic READY cannot start a match or leave it ready.
	auto := readyReentryPacket(t, f.peer, game.ReadyCommand)
	automatic := dispatchReadyReentry(t, f, f.peer, auto)
	ready, err := game.InspectLocalPacket(automatic.followUp)
	if err != nil || ready.Command != game.ReadyStateNotifyCommand || len(ready.Payload) != 7 || ready.Payload[6] != 0 ||
		state.Snapshot().Phase != roomstate.PhasePreparing {
		t.Fatal("new-owner automatic ready changed its authority", automatic.result, err)
	}
	deliverReadyReentry(t, f, f.peer, auto, automatic)
	f.owner, f.peer = f.peer, f.owner
	start := f.start(t, f.peer) // Former owner readies; successor explicitly starts.
	f.deliver(t, start)
	if state.Snapshot().OwnerID != f.owner.Profile.PlayerID || state.Snapshot().Phase != roomstate.PhaseInMatch {
		t.Fatal("handover blocked the next real start")
	}
}

func TestRoomOwnerButtonActualDispatchRejectsIneligibleConnections(t *testing.T) {
	for _, name := range []string{"nonowner", "wrong_instance", "wrong_revision", "extra_target", "old_peer", "closed_peer", "auxiliary_peer", "unregistered_owner", "member_without_connection", "lobby_only_viewer"} {
		t.Run(name, func(t *testing.T) {
			f := newMatchStartDeliveryFixture(t)
			state, _ := f.server.sessionRoom(f.owner)
			ownerButtonRegister(t, f, f.owner)
			ownerButtonRegister(t, f, f.peer)
			actor := f.owner
			if name == "member_without_connection" {
				if _, err := f.server.worldState().AttachMember(f.owner.RoomID, roomstate.Member{PlayerID: 99, RoleID: 1, TeamID: 1}); err != nil {
					t.Fatal(err)
				}
			}
			if name == "lobby_only_viewer" {
				if _, err := f.server.worldState().LeaveRoom(f.peer.UIN, roomstate.LeaveVoluntary); err != nil {
					t.Fatal(err)
				}
				actor = f.peer // A retained native room label is not membership.
			}
			before := state.Snapshot()
			command := ownerButtonCommand(before)
			switch name {
			case "nonowner":
				actor = f.peer
			case "wrong_instance":
				stale := before
				stale.Signup.Instance++
				command = ownerButtonCommand(stale)
			case "wrong_revision":
				stale := before
				stale.Revision++
				command = ownerButtonCommand(stale)
			case "extra_target":
				command += " 1000002"
			case "old_peer":
				f.peer.roomOwnerTransferReady.Store(false)
			case "closed_peer":
				f.peer.transportClosed.Store(true)
			case "auxiliary_peer":
				f.peer.auxiliary = true
			case "unregistered_owner":
				f.server.liveMu.Lock()
				delete(f.server.liveSessions, f.owner.connection)
				f.server.liveMu.Unlock()
			}
			request := ownerButtonPacket(t, actor, command)
			result := dispatchReadyReentry(t, f, actor, request)
			if result.result != "qqt_room_owner_transfer_rejected" || !reflect.DeepEqual(before, state.Snapshot()) {
				t.Fatal("actual dispatch accepted an ineligible owner/target", result.result)
			}
		})
	}
}

func TestRoomOwnerButtonServerRejectionHasReadableFeedback(t *testing.T) {
	f := newMatchStartDeliveryFixture(t)
	ownerButtonRegister(t, f, f.owner) // The peer intentionally has not opted in.
	written := recordMatchStartDelivery(t, f.server, f.owner)
	state, _ := f.server.sessionRoom(f.owner)
	request := ownerButtonPacket(t, f.owner, ownerButtonCommand(state.Snapshot()))
	result := dispatchReadyReentry(t, f, f.owner, request)
	if result.result != "qqt_room_owner_transfer_rejected" || result.postResponse == nil {
		t.Fatal("server rejection silently disappeared", result.result)
	}
	deliverReadyReentry(t, f, f.owner, request, result)
	want, err := simplifiedchinese.GBK.NewEncoder().Bytes([]byte("请全员使用支持房主转让的配套客户端"))
	if err != nil {
		t.Fatal(err)
	}
	for _, packet := range matchStartDeliveredPackets(t, f.server, f.owner, written) {
		if packet.Command == game.RoomChatNotifyCommand && bytes.Contains(packet.Payload, want) {
			return
		}
	}
	t.Fatal("server denial did not reach the ordinary native room chat notification")
}
