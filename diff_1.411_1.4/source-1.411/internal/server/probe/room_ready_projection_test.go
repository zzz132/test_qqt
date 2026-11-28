package probe

import (
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

func readyReentryPacket(t *testing.T, session *connectionSession, command uint16) []byte {
	t.Helper()
	body := binary.BigEndian.AppendUint32(nil, session.UIN)
	body = binary.BigEndian.AppendUint32(body, 1)
	return testLocalRoutedPacketWithPayload(t, command, 3, 0xffff, session.RoomID, session.UIN, body)
}

func finishReadyReentryAdventure(t *testing.T, f matchStartDeliveryFixture) {
	t.Helper()
	for i, actor := range []*connectionSession{f.owner, f.peer} {
		body, err := (game.PlayerDeathEvent{PlayerID: actor.Profile.PlayerID, ClientTime: uint32(20 + i), PosX: 60, PosY: 60}).MarshalNetworkBinary()
		if err != nil {
			t.Fatal(err)
		}
		payload, err := game.MarshalGameEventPayload(actor.UIN, uint32(i+1), game.NotifyPlayerDieEvent, body)
		if err != nil {
			t.Fatal(err)
		}
		request := testLocalRoutedPacketWithPayload(t, game.GameEventRequestCommand, 3, 0xffff, actor.RoomID, actor.UIN, payload)
		result := dispatchReadyReentry(t, f, actor, request)
		if len(result.response) == 0 {
			t.Fatalf("death rejected: %s", result.result)
		}
		if result.completeAdventureAfterSend && result.adventureRoomSettlement == nil {
			t.Fatal("missing real room settlement")
		}
		deliverReadyReentry(t, f, actor, request, result)
	}
	state, err := f.server.sessionRoom(f.owner)
	if err != nil || state.Snapshot().Phase != room.PhasePreparing || state.Snapshot().ActiveGameID != 0 || f.owner.CurrentGameID != 0 || f.peer.CurrentGameID != 0 {
		t.Fatalf("terminal did not return both real sessions: phase=%d owner=%d peer=%d err=%v", state.Snapshot().Phase, f.owner.CurrentGameID, f.peer.CurrentGameID, err)
	}
}

// The last authoritative enter-room snapshot may contradict a
// READY which the same receiver already received. Assertions inspect actual
// decrypted packets; no toy client cache or fake room state is used.
func checkReadyReentryOrder(t *testing.T, order string) {
	f := newMatchStartDeliveryFixtureForMode(t, room.GameTypeAdventure, 1601)
	f.config.Response.QQTGameEventRelay = true
	s := f.server
	for round := 0; round < 3; round++ {
		startReadyReentryAdventure(t, f)
		finishReadyReentryAdventure(t, f)
	}
	state, _ := s.sessionRoom(f.owner)
	written := recordMatchStartDelivery(t, s, f.owner)
	preparePeer := func() {
		readyPacket := readyReentryPacket(t, f.peer, game.ReadyCommand)
		f.peer.notePacket(readyPacket)
		ready := dispatchReadyReentry(t, f, f.peer, readyPacket)
		if !strings.HasSuffix(ready.result, "_ready_true") || ready.postResponse == nil {
			t.Fatal(ready.result)
		}
		if !s.deliverTCPSequence(tcpSequenceDelivery{connection: f.peer.connection, session: f.peer, config: f.config,
			response: ready.response, result: ready.result, followUp: ready.followUp, followUpResult: ready.followUpResult, postResponse: ready.postResponse}) {
			t.Fatal("READY delivery failed")
		}
	}
	if order == "ready-before-snapshot" {
		preparePeer()
	}
	payload := make([]byte, 27)
	binary.BigEndian.PutUint32(payload, f.owner.UIN)
	binary.BigEndian.PutUint16(payload[8:], f.owner.RoomID)
	payload[10] = f.owner.Profile.GameInfo.RoleID
	request := testLocalRoutedPacketWithPayload(t, game.EnterRoomCommand, 3, 0xffff, f.owner.Profile.PlayerID, f.owner.UIN, payload)
	f.owner.notePacket(request)
	entering := dispatchReadyReentry(t, f, f.owner, request)
	if !strings.HasPrefix(entering.result, "qqt_reenter_retained_room_") || len(entering.response) == 0 || entering.postResponse == nil {
		t.Fatalf("retained reentry was not accepted: %s", entering.result)
	}
	// Its first compact player is the remote peer (self is last). This status
	// byte's offset is from PLAYER_INFO_IN_ROOM_OLD's actual wire definition.
	oldView, err := game.InspectLocalPacket(entering.response)
	if err != nil {
		t.Fatal(err)
	}
	playerOffset := 19
	idOffset := playerOffset + 4 + game.PlayerNicknameSlotSize
	statusOffset := idOffset + 2 + 1
	if len(oldView.Payload) <= statusOffset || binary.BigEndian.Uint32(oldView.Payload[playerOffset:]) != f.peer.UIN || binary.BigEndian.Uint16(oldView.Payload[idOffset:]) != f.peer.Profile.PlayerID {
		t.Fatal("unexpected compact entering player layout")
	}
	oldStatus := oldView.Payload[statusOffset]
	if order == "ready-between-snapshot-and-delivery" {
		preparePeer()
	}
	if !s.deliverTCPSequence(tcpSequenceDelivery{
		connection: f.owner.connection, session: f.owner, config: f.config, connectionID: "ready-review-reenter",
		request: request, beforeResponse: entering.beforeResponse, beforeResponseResult: entering.beforeResponseResult,
		response: entering.response, result: entering.result, followUp: entering.followUp, followUpResult: entering.followUpResult, postResponse: entering.postResponse,
	}) {
		t.Fatal("retained room response delivery failed")
	}
	if order == "ready-after-delivery" {
		preparePeer()
	}
	packets := matchStartDeliveredPackets(t, s, f.owner, written)
	lastEnter, lastReady := -1, -1
	var lastReadyValue byte
	for i, p := range packets {
		if p.Command == game.EnterRoomCommand {
			lastEnter = i
		}
		if p.Command == game.ReadyStateNotifyCommand && len(p.Payload) == 7 && binary.BigEndian.Uint16(p.Payload[4:]) == f.peer.Profile.PlayerID {
			lastReady = i
			lastReadyValue = p.Payload[6]
		}
	}
	current := false
	for _, m := range state.Snapshot().Members {
		if m.PlayerID == f.peer.Profile.PlayerID {
			current = m.Ready
		}
	}
	startRequest := readyReentryPacket(t, f.owner, game.StartGameCommand)
	wouldStart := dispatchReadyReentry(t, f, f.owner, startRequest)
	line := fmt.Sprintf("%s: 3 completed rounds, no auto-ready/transfer: authorityReady=%v, last READY index=%d value=%d, ENTER_ROOM_OLD(status=%d) index=%d, laterReadyRepair=%v, actual next Start=%s\n", order, current, lastReady, lastReadyValue, oldStatus, lastEnter, lastReady > lastEnter, wouldStart.result)
	t.Log(strings.TrimSpace(line))
	if output := os.Getenv("QQT_READY_REVIEW_OUTPUT"); output != "" {
		vectors := make([]map[string]any, 0, len(packets))
		for _, packet := range packets {
			vectors = append(vectors, map[string]any{"command": packet.Command, "recipient": packet.EnvelopeUIN, "payload_hex": hex.EncodeToString(packet.Payload)})
		}
		encoded, err := json.MarshalIndent(map[string]any{"peer_uin": f.peer.UIN, "peer_player_id": f.peer.Profile.PlayerID,
			"owner_uin": f.owner.UIN, "owner_player_id": f.owner.Profile.PlayerID, "peer_status_offset": statusOffset, "packets": vectors}, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		for name, data := range map[string][]byte{order + "-wire-observation.txt": []byte(line), order + "-response-payload.bin": oldView.Payload, order + "-wire-vectors.json": encoded} {
			if err := os.WriteFile(filepath.Join(output, name), data, 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	if current && oldStatus == 0 && (lastReady < lastEnter || lastReadyValue != 1) {
		t.Fatal("retained reentry delivered stale unready after committed READY without any later ready correction")
	}
	wireReady := oldStatus&1 != 0
	if lastReady > lastEnter {
		wireReady = lastReadyValue == 1
	}
	if !current || wireReady != current || wouldStart.result != "qqt_start_game_success" {
		t.Fatal("final authority/wire/next START disagreed")
	}
}

func TestRoomReadyReentryOrderingMatrix(t *testing.T) {
	for _, order := range []string{"ready-before-snapshot", "ready-between-snapshot-and-delivery", "ready-after-delivery"} {
		t.Run(order, func(t *testing.T) { checkReadyReentryOrder(t, order) })
	}
}

func TestRoomReadyReentryOldEndPreservesNewReady(t *testing.T) {
	f := newMatchStartDeliveryFixtureForMode(t, room.GameTypeAdventure, 1601)
	f.config.Response.QQTGameEventRelay = true
	for round := 0; round < 3; round++ {
		startReadyReentryAdventure(t, f)
		previous := f.owner.CurrentGameID
		finishReadyReentryAdventure(t, f)
		ready := dispatchReadyReentry(t, f, f.peer, readyReentryPacket(t, f.peer, game.ReadyCommand))
		if !strings.HasSuffix(ready.result, "_ready_true") {
			t.Fatal(ready.result)
		}
		if _, err := f.server.worldState().CompleteMatch(f.owner.UIN, previous); err == nil {
			t.Fatal("old Complete accepted")
		}
		body, err := (game.GameOverData{Time: 20, GameMode: game.SettlementGameModeAdventure,
			Results: []game.GameResultData{{PlayerID: 1, Result: game.GameResultLoss}, {PlayerID: 2, Result: game.GameResultLoss}}}).MarshalNetworkBinary()
		if err != nil {
			t.Fatal(err)
		}
		payload, err := game.MarshalGameEventPayload(f.owner.UIN, 900+uint32(round), game.NotifyGameOverEvent, body)
		if err != nil {
			t.Fatal(err)
		}
		request := testLocalRoutedPacketWithPayload(t, game.GameEventRequestCommand, 3, 0xffff, f.owner.RoomID, f.owner.UIN, payload)
		result := dispatchReadyReentry(t, f, f.owner, request)
		if !result.handledWithoutResponse || result.result != "qqt_game_event_late_client_game_over_ignored" {
			t.Fatal(result.result)
		}
		state, _ := f.server.sessionRoom(f.owner)
		for _, member := range state.Snapshot().Members {
			if member.PlayerID == f.peer.Profile.PlayerID && !member.Ready {
				t.Fatal("old end erased fresh readiness")
			}
		}
	}
	t.Log("3 real end/ready cycles: old Complete rejected; actual duplicate old GAME_OVER silently acknowledged as late, fresh peer readiness preserved")
}

// Exercise the real authenticated dispatcher on the same room executor as
// production. Network delivery follows outside both the actor and session lock.
func dispatchReadyReentry(t *testing.T, f matchStartDeliveryFixture, session *connectionSession, request []byte) tcpDispatchOutcome {
	t.Helper()
	session.notePacket(request)
	result, err := callRoomActor(f.server, session.RoomID, "ready-reentry-test-dispatch", func() (tcpDispatchOutcome, error) {
		session.mu.Lock()
		defer session.mu.Unlock()
		f.server.applyPendingSessionProfile(session)
		session.applyPendingProjections()
		return f.server.dispatchTCPMessage(f.config, session, "ready-reentry-test", "local", "synthetic", request), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func deliverReadyReentry(t *testing.T, f matchStartDeliveryFixture, session *connectionSession, request []byte, result tcpDispatchOutcome) {
	t.Helper()
	if !f.server.deliverTCPSequence(tcpSequenceDelivery{
		connection: session.connection, session: session, config: f.config, connectionID: "ready-reentry-test",
		request: request, matchStart: result.matchStart, beforeResponse: result.beforeResponse, beforeResponseResult: result.beforeResponseResult,
		response: result.response, result: result.result, followUp: result.followUp, followUpResult: result.followUpResult,
		additionalFollowUps: result.additionalFollowUps, startFollowUp: result.startFollowUp, startFollowUpResult: result.startFollowUpResult,
		postResponse: result.postResponse, afterFollowUp: result.afterFollowUp, afterStartFollowUp: result.afterStartFollowUp,
		completeAdventure: result.completeAdventureAfterSend, adventureRoomSettlement: result.adventureRoomSettlement,
		completeCompetitive: result.completeCompetitiveAfterSend, competitiveRoomSettlement: result.competitiveRoomSettlement,
		adventureSettlement: result.adventureSettlement, finalVictory: result.finalVictorySchedule,
	}) {
		t.Fatal("real ordered delivery failed")
	}
}

func startReadyReentryAdventure(t *testing.T, f matchStartDeliveryFixture) {
	t.Helper()
	request := readyReentryPacket(t, f.peer, game.ReadyCommand)
	ready := dispatchReadyReentry(t, f, f.peer, request)
	if !strings.HasSuffix(ready.result, "_ready_true") {
		t.Fatal(ready.result)
	}
	deliverReadyReentry(t, f, f.peer, request, ready)
	request = readyReentryPacket(t, f.owner, game.StartGameCommand)
	result := dispatchReadyReentry(t, f, f.owner, request)
	if result.result != "qqt_start_game_success" {
		t.Fatal(result.result)
	}
	deliverReadyReentry(t, f, f.owner, request, result)
}

func captureReadyReentryForTest(t *testing.T, f matchStartDeliveryFixture, recipient *connectionSession) *roomReadyReentryProjection {
	t.Helper()
	template := readyReentryPacket(t, recipient, game.ReadyCommand)
	recipient.notePacket(template)
	target, err := callRoomActor(f.server, recipient.RoomID, "capture-ready-reentry-test", func() (*roomReadyReentryProjection, error) {
		recipient.mu.Lock()
		defer recipient.mu.Unlock()
		return f.server.captureRoomReadyReentry(recipient, recipient.RoomID, template), nil
	})
	if err != nil || target == nil {
		t.Fatalf("capture original recipient: target=%v err=%v", target, err)
	}
	return target
}

// A direct FIFO fence also works after a test deliberately revokes the
// registry/account binding. It does not re-register the obsolete recipient.
func readyReentryFence(t *testing.T, sender *tcpSender, written *roundDispatchWrittenConn, template []byte) []game.LocalPacketInspection {
	t.Helper()
	barrier, err := game.BuildLocalRoomChatNotification(template, game.RoomChatNotification{SourcePlayerID: game.RoomChatSystemSourcePlayerID,
		DestinationPlayerID: 1, Content: "ready projection fixture fence"})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan bool, 1)
	if !sender.enqueue(barrier, "fixture-fence", done) {
		t.Fatal("fixture fence refused")
	}
	select {
	case ok := <-done:
		if !ok {
			t.Fatal("fixture fence transport failed")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("fixture fence blocked")
	}
	stream, _ := written.snapshot()
	var packets []game.LocalPacketInspection
	for len(stream) > 0 {
		if len(stream) < 4 {
			t.Fatal("truncated frame after FIFO fence")
		}
		size := int(binary.BigEndian.Uint32(stream))
		if size < 4 || size > len(stream) {
			t.Fatal("invalid frame after FIFO fence")
		}
		packet, err := game.InspectLocalPacket(stream[:size])
		if err != nil {
			t.Fatal(err)
		}
		packets = append(packets, packet)
		stream = stream[size:]
	}
	return packets
}

func readyReentryNotifications(t *testing.T, packets []game.LocalPacketInspection, recipient uint32, roomID uint16) map[uint16]game.ReadyStateNotification {
	t.Helper()
	result := make(map[uint16]game.ReadyStateNotification)
	for _, packet := range packets {
		if packet.Command != game.ReadyStateNotifyCommand {
			continue
		}
		if packet.EnvelopeUIN != recipient || packet.Route != 3 || packet.SectionID != roomID || len(packet.Payload) != 7 || packet.Payload[6] > 1 {
			t.Fatalf("wrong native READY recipient/layout: %+v", packet)
		}
		value := game.ReadyStateNotification{PlayerUIN: binary.BigEndian.Uint32(packet.Payload), PlayerID: binary.BigEndian.Uint16(packet.Payload[4:]), Ready: packet.Payload[6] == 1}
		if _, duplicate := result[value.PlayerID]; duplicate {
			t.Fatal("one-time projection duplicated a member")
		}
		result[value.PlayerID] = value
	}
	return result
}

func TestRoomReadyReentryOnlyOriginalRecipientAndNoMutation(t *testing.T) {
	f := newMatchStartDeliveryFixtureForMode(t, room.GameTypeAdventure, 1601)
	if _, err := f.server.worldState().SetReady(f.peer.UIN, true); err != nil {
		t.Fatal(err)
	}
	ownerWire := recordMatchStartDelivery(t, f.server, f.owner)
	peerWire := recordMatchStartDelivery(t, f.server, f.peer)
	target := captureReadyReentryForTest(t, f, f.owner)
	f.peer.notePacket(readyReentryPacket(t, f.peer, game.ReadyCommand))
	before := target.room.Snapshot()
	f.server.projectRoomReadyAfterReentry(target)
	got := readyReentryNotifications(t, matchStartDeliveredPackets(t, f.server, f.owner, ownerWire), f.owner.UIN, f.owner.RoomID)
	want := map[uint16]game.ReadyStateNotification{
		1: {PlayerUIN: f.owner.UIN, PlayerID: 1, Ready: false},
		2: {PlayerUIN: f.peer.UIN, PlayerID: 2, Ready: true},
	}
	if !reflect.DeepEqual(got, want) || !reflect.DeepEqual(before, target.room.Snapshot()) {
		t.Fatal("projection changed authoritative state or encoded incorrect native notifications", got)
	}
	if got := readyReentryNotifications(t, matchStartDeliveredPackets(t, f.server, f.peer, peerWire), f.peer.UIN, f.peer.RoomID); len(got) != 0 {
		t.Fatal("reentry projection was broadcast to another member", got)
	}
}

func TestRoomReadyReentryOwnershipChangesUseCurrentCanonicalState(t *testing.T) {
	for _, departure := range []bool{false, true} {
		t.Run(fmt.Sprintf("owner-departure-%v", departure), func(t *testing.T) {
			f := newMatchStartDeliveryFixtureForMode(t, room.GameTypeAdventure, 1601)
			wire := recordMatchStartDelivery(t, f.server, f.peer)
			target := captureReadyReentryForTest(t, f, f.peer)
			if _, err := f.server.worldState().SetReady(f.peer.UIN, true); err != nil {
				t.Fatal(err)
			}
			if err := runRoomActor(f.server, target.roomID, "ready-reentry-owner-change", func() error {
				if departure {
					_, err := f.server.leaveSessionRoom(f.owner, room.LeaveVoluntary)
					return err
				}
				s := target.room.Snapshot()
				_, err := f.server.worldState().TransferNextRoomOwner(f.owner.UIN, s.Signup.Instance, s.Revision)
				if err == nil {
					_, err = f.server.worldState().SetReady(f.owner.UIN, true)
				}
				return err
			}); err != nil {
				t.Fatal(err)
			}
			before := target.room.Snapshot()
			f.server.projectRoomReadyAfterReentry(target)
			got := readyReentryNotifications(t, matchStartDeliveredPackets(t, f.server, f.peer, wire), f.peer.UIN, target.roomID)
			want := map[uint16]game.ReadyStateNotification{2: {PlayerUIN: f.peer.UIN, PlayerID: 2, Ready: false}}
			if !departure {
				want[1] = game.ReadyStateNotification{PlayerUIN: f.owner.UIN, PlayerID: 1, Ready: true}
			}
			if before.OwnerID != f.peer.Profile.PlayerID || !reflect.DeepEqual(got, want) || !reflect.DeepEqual(before, target.room.Snapshot()) {
				t.Fatal("stale member readiness restored across host transfer/departure", got, before)
			}
		})
	}
}

func TestRoomReadyReentryRejectsObsoleteRecipient(t *testing.T) {
	for _, change := range []string{"account", "closed", "kicked", "unregistered", "replacement-session", "replacement-connection", "player", "leave", "membership-with-stale-routing", "leave-rejoin-same-room", "another-room", "destroy-rebuild-same-id", "instance", "in-match"} {
		t.Run(change, func(t *testing.T) {
			f := newMatchStartDeliveryFixtureForMode(t, room.GameTypeAdventure, 1601)
			wire := recordMatchStartDelivery(t, f.server, f.owner)
			target := captureReadyReentryForTest(t, f, f.owner)
			sender := f.server.tcpSenderFor(target.connection, "test", "local", "synthetic")
			switch change {
			case "account":
				f.owner.setUIN(f.owner.UIN + 100)
			case "closed":
				f.owner.transportClosed.Store(true)
			case "kicked":
				f.owner.moderationKicked.Store(true)
			case "unregistered", "replacement-session", "replacement-connection":
				f.server.liveMu.Lock()
				delete(f.server.liveSessions, target.connection)
				if change == "replacement-session" {
					f.server.liveSessions[target.connection] = &connectionSession{}
				} else if change == "replacement-connection" {
					f.owner.connection = &roundDispatchWrittenConn{Conn: target.connection}
					f.server.liveSessions[f.owner.connection] = f.owner
				}
				f.server.liveMu.Unlock()
			case "player":
				f.owner.livePlayerID.Store(99)
			case "leave", "another-room", "destroy-rebuild-same-id", "leave-rejoin-same-room":
				if _, err := f.server.leaveSessionRoom(f.owner, room.LeaveVoluntary); err != nil {
					t.Fatal(err)
				}
				if change == "destroy-rebuild-same-id" {
					if _, err := f.server.leaveSessionRoom(f.peer, room.LeaveVoluntary); err != nil {
						t.Fatal(err)
					}
				}
				if change == "leave-rejoin-same-room" {
					_, joined, err := f.server.enterSessionRoom(f.owner, game.EnterRoomRequest{UIN: target.uin, RoomID: target.roomID, RoleID: f.owner.selectedRoleID()})
					if err != nil || !joined || target.room.Snapshot().Signup.Instance != target.instance {
						t.Fatal("fixture did not rejoin same surviving room instance", joined, err)
					}
				} else if change != "leave" {
					roomID := uint16(8)
					if change == "destroy-rebuild-same-id" {
						roomID = target.roomID
					}
					if err := f.server.createSessionRoom(f.owner, roomID, byte(room.GameTypeAdventure)); err != nil {
						t.Fatal(err)
					}
				}
			case "membership-with-stale-routing":
				if _, err := f.server.worldState().LeaveRoom(f.owner.UIN, room.LeaveVoluntary); err != nil {
					t.Fatal(err)
				}
			case "instance":
				target.instance++
			case "in-match":
				if _, err := f.server.worldState().SetReady(f.peer.UIN, true); err != nil {
					t.Fatal(err)
				}
				if _, err := f.server.worldState().StartMatchWithID(f.owner.UIN, 99); err != nil {
					t.Fatal(err)
				}
			}
			before := target.room.Snapshot()
			if _, valid := target.current(f.server); valid {
				t.Fatal("obsolete target remained current")
			}
			f.server.projectRoomReadyAfterReentry(target)
			if got := readyReentryNotifications(t, readyReentryFence(t, sender, wire, target.template), target.uin, target.roomID); len(got) != 0 {
				t.Fatal("obsolete target received a correction", got)
			}
			if !reflect.DeepEqual(before, target.room.Snapshot()) {
				t.Fatal("obsolete callback mutated room authority")
			}
		})
	}
}

func TestRoomReadyReentryDoesNotWaitForRecipientSessionLock(t *testing.T) {
	f := newMatchStartDeliveryFixtureForMode(t, room.GameTypeAdventure, 1601)
	wire := recordMatchStartDelivery(t, f.server, f.owner)
	target := captureReadyReentryForTest(t, f, f.owner)
	f.owner.mu.Lock()
	defer f.owner.mu.Unlock()
	done := make(chan struct{})
	go func() { f.server.projectRoomReadyAfterReentry(target); close(done) }()
	awaitSenderSignal(t, done)
	if got := readyReentryNotifications(t, matchStartDeliveredPackets(t, f.server, f.owner, wire), target.uin, target.roomID); len(got) != 2 {
		t.Fatal("held recipient lock prevented FIFO write", got)
	}
}

func TestRoomReadyReentryQueuedCorrectionRevokedBeforeWrite(t *testing.T) {
	f := newMatchStartDeliveryFixtureForMode(t, room.GameTypeAdventure, 1601)
	left, right := net.Pipe()
	t.Cleanup(func() { _ = left.Close(); _ = right.Close() })
	blocked := &observedSendConn{Conn: left, entered: make(chan struct{})}
	wire := &roundDispatchWrittenConn{Conn: blocked}
	f.server.liveMu.Lock()
	delete(f.server.liveSessions, f.owner.connection)
	f.owner.connection = wire
	f.server.liveSessions[wire] = f.owner
	f.server.liveMu.Unlock()
	target := captureReadyReentryForTest(t, f, f.owner)
	sender := f.server.tcpSenderFor(wire, "blocked-original-recipient", "local", "synthetic")
	if !sender.enqueue(target.template, "fixture-first-write", nil) {
		t.Fatal("first enqueue failed")
	}
	awaitSenderSignal(t, blocked.entered)
	f.server.projectRoomReadyAfterReentry(target)
	if _, err := f.server.leaveSessionRoom(f.owner, room.LeaveVoluntary); err != nil {
		t.Fatal(err)
	}
	go io.Copy(io.Discard, right)
	if got := readyReentryNotifications(t, readyReentryFence(t, sender, wire, target.template), target.uin, target.roomID); len(got) != 0 {
		t.Fatal("queued correction survived original recipient departure", got)
	}
	if blocked.closes.Load() != 0 {
		t.Fatal("discarding obsolete correction closed healthy transport")
	}
}

func TestRoomReadyReentryConcurrentReadyCancelKeepsWireCurrent(t *testing.T) {
	f := newMatchStartDeliveryFixtureForMode(t, room.GameTypeAdventure, 1601)
	wire := recordMatchStartDelivery(t, f.server, f.owner)
	for n := 0; n < 32; n++ {
		target := captureReadyReentryForTest(t, f, f.owner)
		command := uint16(game.ReadyCommand)
		if n%2 != 0 {
			command = game.CancelReadyCommand
		}
		request := readyReentryPacket(t, f.peer, command)
		start, failures := make(chan struct{}), make(chan error, 1)
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			f.server.projectRoomReadyAfterReentry(target)
		}()
		go func() {
			defer wg.Done()
			<-start
			outcome, err := callRoomActor(f.server, target.roomID, "concurrent-native-ready", func() (tcpDispatchOutcome, error) {
				f.peer.mu.Lock()
				defer f.peer.mu.Unlock()
				f.peer.notePacket(request)
				return f.server.dispatchTCPMessage(f.config, f.peer, "native-ready", "local", "synthetic", request), nil
			})
			if err != nil {
				failures <- err
				return
			}
			if len(outcome.response) == 0 || !f.server.deliverTCPSequence(tcpSequenceDelivery{connection: f.peer.connection, session: f.peer, config: f.config,
				response: outcome.response, result: outcome.result, followUp: outcome.followUp, followUpResult: outcome.followUpResult, postResponse: outcome.postResponse}) {
				failures <- fmt.Errorf("READY/CANCEL rejected: %s", outcome.result)
			}
		}()
		close(start)
		done := make(chan struct{})
		go func() { wg.Wait(); close(done) }()
		awaitSenderSignal(t, done)
		select {
		case err := <-failures:
			t.Fatal(err)
		default:
		}
		value, found := byte(0), false
		for _, packet := range matchStartDeliveredPackets(t, f.server, f.owner, wire) {
			if packet.Command == game.ReadyStateNotifyCommand && len(packet.Payload) == 7 && binary.BigEndian.Uint16(packet.Payload[4:]) == f.peer.Profile.PlayerID {
				value, found = packet.Payload[6], true
			}
		}
		if !found || (value == 1) != (n%2 == 0) {
			t.Fatalf("concurrent round %d left obsolete READY bit %d", n, value)
		}
	}
}
