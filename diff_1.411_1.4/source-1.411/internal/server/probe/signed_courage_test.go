package probe

import (
	"bytes"
	"encoding/binary"
	"io"
	"net"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
)

func TestSignedCourageProfileQuerySuppliesExactDebtOnlyToPreparedReceiver(t *testing.T) {
	store := openStaffMuteStore(t)
	const friendUIN uint32 = 1000002
	profile := game.DefaultPlayerProfile()
	profile.GameInfo.ExtPoint = -12345
	if err := store.Save(t.Context(), friendUIN, profile); err != nil {
		t.Fatal(err)
	}
	server := &Server{playerStore: store, liveSessions: make(map[net.Conn]*connectionSession), logWriter: io.Discard}
	requester := &connectionSession{UIN: 1000001, Profile: game.DefaultPlayerProfile()}
	payload := binary.BigEndian.AppendUint32(nil, requester.UIN)
	payload = binary.BigEndian.AppendUint32(payload, 123)
	payload = binary.BigEndian.AppendUint32(payload, friendUIN)
	packet := testLocalRoutedPacketWithPayload(t, game.FindFriendCommand, 2, 0xffff, 1, requester.UIN, payload)
	for _, prepared := range []bool{false, true} {
		requester.adventureStateReady.Store(prepared)
		result := server.handleLobbyMessage(ListenerConfig{Response: ResponseConfig{QQTPlayerList: true}}, requester, "signed-courage-test", packet)
		if !result.handled || len(result.response) == 0 {
			t.Fatal("ordinary profile response missing")
		}
		if !prepared {
			if len(result.followUp) != 0 {
				t.Fatal("old receiver got a private machine record")
			}
			continue
		}
		view, err := game.InspectLocalPacket(result.followUp)
		if err != nil || !bytes.Contains(view.Payload, []byte("QQT_ADVENTURE_PROGRESS|1000002|-12345|0|0|0|572")) ||
			binary.BigEndian.Uint32(view.Payload[len(view.Payload)-24:]) != 0 {
			t.Fatalf("signed profile follow-up: %+v, %v", view, err)
		}
	}
}

func TestSignedCourageBalanceSyncReplacesDebtAtZeroAndDeduplicates(t *testing.T) {
	const owner uint32 = 1000001
	request := testLocalRoutedPacketWithPayload(t, game.SectionChatCommand, 2, 0xffff, 1, owner, nil)
	serverEnd, clientEnd := net.Pipe()
	t.Cleanup(func() { serverEnd.Close(); clientEnd.Close() })
	actor := newChatSession(owner, 1, 1, 0, serverEnd, request)
	server := newChatTestServer(t, map[net.Conn]*connectionSession{serverEnd: actor})
	actor.adventureStateReady.Store(true)
	for _, points := range []int64{-1000, -1, 0, 573} {
		clientEnd.SetReadDeadline(time.Now().Add(time.Second))
		packet := readChatPacket(clientEnd)
		server.sendAdventureProgress(owner, points)
		frame := <-packet
		if frame.err != nil {
			t.Fatal(frame.err)
		}
		view, err := game.InspectLocalPacket(frame.packet)
		if err != nil || view.Command != game.SectionChatNotifyCommand || actor.adventureProgressPoints != points {
			t.Fatalf("signed courage synchronization: %+v, %v", view, err)
		}
		server.sendAdventureProgress(owner, points)
		expectNoAdventurePacket(t, clientEnd)
	}
}

func TestSignedCourageGMRefreshReadsCommittedDebtWithoutChangingBattleOrDatabase(t *testing.T) {
	const owner uint32 = 1000001
	request := testLocalRoutedPacketWithPayload(t, game.SectionChatCommand, 2, 0xffff, 1, owner, nil)
	serverEnd, clientEnd := net.Pipe()
	t.Cleanup(func() { serverEnd.Close(); clientEnd.Close() })
	actor := newChatSession(owner, 1, 1, 0, serverEnd, request)
	server := newChatTestServer(t, map[net.Conn]*connectionSession{serverEnd: actor})
	server.playerStore = openStaffMuteStore(t)
	profile := actor.Profile
	profile.GameInfo.ExtPoint = -1000
	if err := server.playerStore.Save(t.Context(), owner, profile); err != nil {
		t.Fatal(err)
	}
	actor.adventureStateReady.Store(true)
	actor.CurrentGameID, actor.CurrentMapID = 123, 1602
	actor.Profile.GameInfo.ExtPoint = 100000 // Login snapshot is obsolete.
	clientEnd.SetReadDeadline(time.Now().Add(time.Second))
	packets := readChatPackets(clientEnd, 2)
	server.sendCommittedAdventureBalanceRefresh(owner)
	first, second := <-packets, <-packets
	if first.err != nil || second.err != nil {
		t.Fatalf("refresh delivery: %v, %v", first.err, second.err)
	}
	view, err := game.InspectLocalPacket(first.packet)
	if err != nil || view.Command != game.PointsRefreshNotifyCommand {
		t.Fatalf("native balance refresh: %+v, %v", view, err)
	}
	view, err = game.InspectLocalPacket(second.packet)
	if err != nil || !bytes.Contains(view.Payload, []byte("QQT_ADVENTURE_PROGRESS|1000001|-1000|0|0|0|572")) {
		t.Fatalf("exact GM debt refresh: %+v, %v", view, err)
	}
	stored, err := server.playerStore.Load(t.Context(), owner)
	if err != nil || stored.GameInfo.ExtPoint != -1000 || actor.CurrentGameID != 123 || actor.CurrentMapID != 1602 || actor.Profile.GameInfo.ExtPoint != 100000 {
		t.Fatalf("notification persisted the obsolete snapshot or changed battle state: %+v, %v", stored.GameInfo, err)
	}
}
