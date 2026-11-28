package probe

// Executed against fixed old152 and the two-file ACK fix; see the QA record.
// Run the identical source through the reviewed before/after Go overlays:
//   go test -tags=onnxruntime -count=1 -v -run '^TestDeliveryReviewFirstACKThroughUDPIngress$' ./internal/server/probe
// Keep vet enabled. The runner must also verify that both named subtests ran.
//
// Before: 63779afd966c5e64f8ee001b1d6ad00bc90ced8a. After: that Go baseline
// plus only the two production Go changes from
// 87918fe18b2dd25c1dbd8b51ccee219c2446d2a0. Do not import the newer firstAck*
// test helpers or change this source between runs. Root's frozen input manifest
// is first-ack-full-udp-20261019-inputs.json. Relevant shared Git blobs:
//   room_peer_udp_test.go        98d71fdb23ab39f90ac809de0eed3e1a95c51883
//   udp_ingress.go              b99277a7b2bd176089dbc371bc0347442856cb3f
//   room/state.go               b30dada5365b02a2e5958db475425a060eb96172
//   room_peer_udp_diagnostics.go 3d3f75f94fdfa00f429c4daf546b028d8dda9908
//
// Scope/assumptions: the existing common fixture provisions two authenticated
// in-memory sessions backed by drained net.Pipes and one competitive room. It
// does not exercise TCP login, the match-start/settlement dispatcher, a game
// client, a real account store, or any native/protected library. Ordinary room
// StartMatch/BeginSettlement/CompleteMatch and locked session projections supply
// two logical rounds; no battle is registered, so the existing session GameID
// fallback is used. Actual UDP sockets, serveUDP's default receive queue, Type-1
// authentication/presence, and the complete Type-2 handler/relay are exercised.
// Sessions, listener, client sockets, room membership, and presence are retained
// across both rounds. This test never writes production sequence state or calls
// an anchor inspector, presence initializer, or sequence normalizer directly.
//
// Complete gameplay packets use the shared encoder and deterministic QQ-TEA
// padding. The exact ACK is a seven-byte count-zero plaintext, with a low token
// shared by GameIDs 77 and 333. Actual send/receive and ingress callback counts
// are logged, not inferred from timeouts. A handler rejection counter increment
// is the explicit old-implementation failure witness. A missing witness, changed
// diagnostic window, socket error, or setup failure is FIXTURE_INCOMPLETE/ERROR,
// never the intended business red. No diagnostic counter is reset by this test.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"net"
	"reflect"
	"testing"
	"time"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
	"qqtang/internal/protocol/qqtea"
)

type deliveryACKIngressFixture struct {
	t                           *testing.T
	server                      *Server
	actor, peer                 *connectionSession
	listener, actorUDP, peerUDP *net.UDPConn
	sent, actorReads, peerReads uint64
}

type deliveryACKIngressOutcome struct {
	wire     []byte
	rejected bool
	kind     int
	first    bool
	sample   logEvent
}

func TestDeliveryReviewFirstACKThroughUDPIngress(t *testing.T) {
	for _, oldControl := range []bool{false, true} {
		name := "ack_current_data_retry"
		if oldControl {
			name = "ack_old_full_game_rejected_current_data_retry"
		}
		t.Run(name, func(t *testing.T) {
			f := newDeliveryACKIngressFixture(t)
			room, ok := f.server.worldState().Room(7)
			if !ok {
				t.Fatal("FIXTURE_ERROR: shared fixture has no room 7")
			}
			f.register(f.peer, f.peerUDP)
			f.register(f.actor, f.actorUDP)
			if _, err := room.StartMatch(77); err != nil {
				t.Fatalf("FIXTURE_ERROR: start first logical round: %v", err)
			}
			f.projectGame(77)
			previousBody := deliveryACKGameplay(t, f.actor.routingPlayerID(), 77)
			currentBody := deliveryACKGameplay(t, f.actor.routingPlayerID(), 333)
			ack := deliveryACKEncrypt(t, []byte{0, 77, 0x12, 0x34, 0x13, 0x57, 0xa5})
			t.Logf("FIXED_PAYLOADS old=%x current=%x exact_ack=%x", sha256.Sum256(previousBody), sha256.Sum256(currentBody), sha256.Sum256(ack))

			// Warm up by real first-round ingress, never by seeding a sequence map.
			warm := f.exchange("first_round_data", f.packet(500, previousBody))
			if warm.rejected || !bytes.Equal(warm.wire, f.packet(500, previousBody)) {
				t.Fatalf("FIXTURE_ERROR: ordinary first-round relay failed: rejected=%t kind=%d wire=%x", warm.rejected, warm.kind, warm.wire)
			}
			before := f.sequence()
			if !before.Active || !before.HasOutput || !before.NativeInitialized || before.GameID != 77 ||
				before.Generation == 0 || before.NativePacket != 500 || before.OutputPacket != 500 ||
				before.OutputHighWater != 500 || len(before.Recent) != 1 || before.Recent[500] != 500 {
				t.Fatalf("FIXTURE_ERROR: first real input did not establish expected anchor: %+v", before)
			}
			if _, err := room.BeginSettlement(77); err != nil {
				t.Fatalf("FIXTURE_ERROR: begin settlement: %v", err)
			}
			if _, err := room.CompleteMatch(77); err != nil {
				t.Fatalf("FIXTURE_ERROR: complete first logical round: %v", err)
			}
			f.projectGame(0)
			if _, err := room.StartMatch(333); err != nil {
				t.Fatalf("FIXTURE_ERROR: start second logical round: %v", err)
			}
			f.projectGame(333)
			if !reflect.DeepEqual(before, f.sequence()) {
				t.Fatal("FIXTURE_ERROR: round projection changed sequence state before any second-round input")
			}

			ackResult := f.exchange("second_round_exact_ack", f.packet(1, ack))
			f.expectRelay("second_round_exact_ack", ackResult, f.packet(501, ack))
			if ackResult.rejected && ackResult.kind == roomPeerUDPRejectStaleMatch && ackResult.first {
				if ackResult.sample.Result != "stale_match_sequence" || ackResult.sample.GameID != 333 || ackResult.sample.OuterSequence != 1 {
					t.Errorf("BUSINESS_FAIL: ACK rejection witness has unexpected identity: %+v", ackResult.sample)
				}
			}
			afterACK := f.sequence()
			wantACK := before
			wantACK.OutputHighWater = 501 // Expected snapshot only; never written back.
			if !reflect.DeepEqual(wantACK, afterACK) {
				t.Errorf("BUSINESS_FAIL: exact ACK must only reserve output 501; before=%+v after=%+v", before, afterACK)
			}

			if oldControl {
				// Both full IDs have the same low byte. This valid old batch must
				// still be rejected while the current round remains unanchored.
				old := f.exchange("old_full_game_control", f.packet(2, previousBody))
				if !old.rejected || old.kind != roomPeerUDPRejectStaleMatch {
					t.Errorf("BUSINESS_FAIL: full GameID 77 crossed current GameID 333 boundary: rejected=%t kind=%d wire=%x", old.rejected, old.kind, old.wire)
				}
				if !reflect.DeepEqual(afterACK, f.sequence()) {
					t.Error("BUSINESS_FAIL: rejected old full GameID changed anchor/high-water/recent mapping")
				}
			}

			// Deliberately reuse the ACK's outer number: ACK metadata must not
			// have occupied the new round's native data mapping for number 1.
			currentWire := f.packet(1, currentBody)
			current := f.exchange("second_round_current_data", currentWire)
			f.expectRelay("second_round_current_data", current, f.packet(502, currentBody))
			anchored := f.sequence()
			if anchored.GameID != 333 || anchored.Generation != before.Generation+1 || !anchored.NativeInitialized ||
				anchored.NativePacket != 1 || anchored.OutputPacket != 502 || anchored.OutputHighWater != 502 ||
				len(anchored.Recent) != 1 || anchored.Recent[1] != 502 ||
				!reflect.DeepEqual(anchored.RecentOrder, []uint32{1}) {
				t.Errorf("BUSINESS_FAIL: current full GameID did not establish sole new data anchor: %+v", anchored)
			}
			retry := f.exchange("second_round_identical_retransmission", currentWire)
			f.expectRelay("second_round_identical_retransmission", retry, f.packet(502, currentBody))
			if !reflect.DeepEqual(anchored, f.sequence()) {
				t.Error("BUSINESS_FAIL: identical retransmission changed data mapping/high-water")
			}
			if !current.rejected && !retry.rejected && !bytes.Equal(current.wire, retry.wire) {
				t.Error("BUSINESS_FAIL: retry was not delivered with identical ciphertext and mapped outer number")
			}

			wantSent := uint64(6) // Two Type-1 + warm data + ACK + data + retry.
			if oldControl {
				wantSent++
			}
			if f.sent != wantSent || f.server.connection.Load() != wantSent {
				t.Errorf("FIXTURE_INCOMPLETE: sent=%d ingress_callbacks=%d want=%d", f.sent, f.server.connection.Load(), wantSent)
			}
			if f.actorReads != 1 || f.peerReads != 5 {
				t.Errorf("BUSINESS_FAIL: actual client datagram reads actor=%d peer=%d; want 1 presence and 1 presence+4 relays", f.actorReads, f.peerReads)
			}
		})
	}
}

func newDeliveryACKIngressFixture(t *testing.T) *deliveryACKIngressFixture {
	t.Helper()
	server, actor, peer := newRoomPeerUDPTestServerForMode(t, roomstate.GameTypeCompetitiveNoItem)
	server.config.MaxPacketSize = 4096
	server.config.EnableGameplayCompatibilityMode = true
	server.config.DisableUDPReceiveQueue = false
	f := &deliveryACKIngressFixture{t: t, server: server, actor: actor, peer: peer,
		listener: listenRoomPeerUDPTest(t), actorUDP: listenRoomPeerUDPTest(t), peerUDP: listenRoomPeerUDPTest(t)}
	ctx, cancel := context.WithCancel(t.Context())
	server.wg.Add(1)
	go server.serveUDP(ctx, f.listener, ListenerConfig{Name: "first-ack-full-ingress"})
	t.Cleanup(func() {
		cancel()
		_ = f.listener.Close()
		_ = f.actorUDP.Close()
		_ = f.peerUDP.Close()
		server.wg.Wait()
		t.Logf("ACTUAL_SOCKET_COUNTS sent=%d actor_read_datagrams=%d peer_read_datagrams=%d ingress_callbacks=%d rejection_buckets=%v",
			f.sent, f.actorReads, f.peerReads, server.connection.Load(), f.rejectionCounts())
	})
	t.Logf("OWN_LOOPBACK listener=%s actor=%s peer=%s mode=queued sessions=net.Pipe compatibility=true",
		f.listener.LocalAddr(), f.actorUDP.LocalAddr(), f.peerUDP.LocalAddr())
	return f
}

func (f *deliveryACKIngressFixture) send(socket *net.UDPConn, wire []byte) {
	f.t.Helper()
	n, err := socket.WriteToUDP(wire, f.listener.LocalAddr().(*net.UDPAddr))
	if err != nil || n != len(wire) {
		f.t.Fatalf("FIXTURE_ERROR: loopback WriteToUDP n=%d want=%d err=%v", n, len(wire), err)
	}
	f.sent++
}

func (f *deliveryACKIngressFixture) register(session *connectionSession, socket *net.UDPConn) {
	f.t.Helper()
	endpoint := &game.LegacyUDPEndpoint{IPv4: [4]byte{127, 0, 0, 1}, Port: uint16(socket.LocalAddr().(*net.UDPAddr).Port)}
	packet := game.LegacyUDPControlPacket{Header: game.LegacyUDPControlHeader{
		Type: game.LegacyUDPPresenceType, PlayerID: session.routingPlayerID(), UIN: session.UIN, PacketNumber: 45}, Presence: endpoint}
	wire, err := packet.Encode()
	if err != nil {
		f.t.Fatalf("FIXTURE_ERROR: encode Type-1: %v", err)
	}
	f.send(socket, wire)
	if err := socket.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		f.t.Fatalf("FIXTURE_ERROR: Type-1 deadline: %v", err)
	}
	buffer := make([]byte, 4096)
	n, from, err := socket.ReadFromUDP(buffer)
	if err != nil {
		f.t.Fatalf("FIXTURE_INCOMPLETE: Type-1 response: %v", err)
	}
	if socket == f.actorUDP {
		f.actorReads++
	} else {
		f.peerReads++
	}
	if !sameDeliveryACKEndpoint(from, f.listener.LocalAddr().(*net.UDPAddr)) || !bytes.Equal(buffer[:n], wire) {
		f.t.Fatalf("FIXTURE_ERROR: Type-1 did not return exact observed loopback endpoint/identity: from=%v wire=%x", from, buffer[:n])
	}
	if err := socket.SetReadDeadline(time.Time{}); err != nil {
		f.t.Fatalf("FIXTURE_ERROR: clear Type-1 deadline: %v", err)
	}
}

func (f *deliveryACKIngressFixture) exchange(label string, wire []byte) deliveryACKIngressOutcome {
	f.t.Helper()
	before := f.rejectionCounts()
	f.send(f.actorUDP, wire)
	deadline := time.Now().Add(2 * time.Second)
	buffer := make([]byte, 4096)
	for {
		f.server.roomPeerRejections.mu.Lock()
		counts, samples := f.server.roomPeerRejections.counts, f.server.roomPeerRejections.samples
		f.server.roomPeerRejections.mu.Unlock()
		changed := -1
		for kind, value := range counts {
			if value < before[kind] {
				f.t.Fatalf("FIXTURE_INCOMPLETE: %s crossed diagnostic flush window", label)
			}
			if value != before[kind] {
				if changed != -1 || value != before[kind]+1 {
					f.t.Fatalf("FIXTURE_INCOMPLETE: %s has non-single-flight rejection delta before=%v after=%v", label, before, counts)
				}
				changed = kind
			}
		}
		if changed >= 0 {
			f.t.Logf("HANDLER_REJECTION label=%s kind=%d before=%d after=%d first_sample_for_this_input=%t sample=%+v",
				label, changed, before[changed], counts[changed], before[changed] == 0, samples[changed])
			return deliveryACKIngressOutcome{rejected: true, kind: changed, first: before[changed] == 0, sample: samples[changed]}
		}
		if !time.Now().Before(deadline) {
			f.t.Fatalf("FIXTURE_INCOMPLETE: %s has neither actual target datagram nor explicit handler rejection; NOT a business-red witness", label)
		}
		// A short read deadline lets the same thread inspect an explicit reject.
		// A timeout alone is never classified as the expected regression.
		if err := f.peerUDP.SetReadDeadline(time.Now().Add(10 * time.Millisecond)); err != nil {
			f.t.Fatalf("FIXTURE_ERROR: %s read deadline: %v", label, err)
		}
		n, from, err := f.peerUDP.ReadFromUDP(buffer)
		if err != nil {
			if timeout, ok := err.(net.Error); ok && timeout.Timeout() {
				continue
			}
			f.t.Fatalf("FIXTURE_ERROR: %s ReadFromUDP: %v", label, err)
		}
		f.peerReads++
		if !sameDeliveryACKEndpoint(from, f.listener.LocalAddr().(*net.UDPAddr)) {
			f.t.Fatalf("FIXTURE_ERROR: %s unexpected receive source %v", label, from)
		}
		f.t.Logf("TARGET_DATAGRAM label=%s bytes=%d sha256=%x", label, n, sha256.Sum256(buffer[:n]))
		return deliveryACKIngressOutcome{wire: bytes.Clone(buffer[:n]), kind: -1}
	}
}

func (f *deliveryACKIngressFixture) expectRelay(label string, got deliveryACKIngressOutcome, want []byte) {
	f.t.Helper()
	if got.rejected {
		f.t.Errorf("BUSINESS_FAIL: %s explicitly rejected by complete UDP handler, bucket=%d", label, got.kind)
	} else if !bytes.Equal(got.wire, want) {
		f.t.Errorf("BUSINESS_FAIL: %s relay bytes differ; got=%x want=%x", label, got.wire, want)
	}
}

func (f *deliveryACKIngressFixture) rejectionCounts() [roomPeerUDPRejectKindCount]uint64 {
	f.server.roomPeerRejections.mu.Lock()
	defer f.server.roomPeerRejections.mu.Unlock()
	return f.server.roomPeerRejections.counts
}

func (f *deliveryACKIngressFixture) sequence() roomPeerUDPSequence {
	f.t.Helper()
	// Also wait for the last sender handler's post-relay work before projecting
	// the next room state. Neither lock is held across a network operation.
	mu := f.server.roomPeerUDPSenderMutex(f.actor.UIN)
	mu.Lock()
	defer mu.Unlock()
	f.server.roomPeerUDPMu.Lock()
	defer f.server.roomPeerUDPMu.Unlock()
	state := f.server.roomPeerUDPSequences[f.actor.UIN]
	if state == nil {
		f.t.Fatal("FIXTURE_ERROR: real Type-1/data path did not create sender sequence state")
	}
	copy := *state
	if state.Recent != nil {
		copy.Recent = make(map[uint32]uint32, len(state.Recent))
		for key, value := range state.Recent {
			copy.Recent[key] = value
		}
	}
	copy.RecentOrder = append([]uint32(nil), state.RecentOrder...)
	return copy
}

func (f *deliveryACKIngressFixture) projectGame(id uint32) {
	for _, session := range []*connectionSession{f.actor, f.peer} {
		session.mu.Lock()
		session.CurrentGameID, session.CurrentStageGameID = id, id
		session.mu.Unlock()
	}
}

func (f *deliveryACKIngressFixture) packet(outer uint32, payload []byte) []byte {
	f.t.Helper()
	wire, err := (game.LegacyUDPControlPacket{Header: game.LegacyUDPControlHeader{
		Type: game.LegacyUDPMulticastType, PlayerID: f.actor.routingPlayerID(), UIN: f.actor.UIN, PacketNumber: outer},
		Multicast: &game.LegacyUDPMulticastPayload{Targets: []game.LegacyUDPMulticastTarget{{
			PlayerID: f.peer.routingPlayerID(), UIN: f.peer.UIN}}, Data: payload}}).Encode()
	if err != nil {
		f.t.Fatalf("FIXTURE_ERROR: encode Type-2: %v", err)
	}
	return wire
}

func sameDeliveryACKEndpoint(a, b *net.UDPAddr) bool {
	return a != nil && b != nil && a.Port == b.Port && a.IP.Equal(b.IP)
}

func deliveryACKEncrypt(t *testing.T, plaintext []byte) []byte {
	t.Helper()
	ciphertext, err := qqtea.EncryptWithReader(plaintext, []byte("qqt is the best!"), bytes.NewReader(make([]byte, 16)))
	if err != nil {
		t.Fatalf("FIXTURE_ERROR: deterministic QQ-TEA encode: %v", err)
	}
	check, err := qqtea.Decrypt(ciphertext, []byte("qqt is the best!"))
	if err != nil || !bytes.Equal(check, plaintext) {
		t.Fatalf("FIXTURE_ERROR: deterministic payload roundtrip: %v", err)
	}
	return ciphertext
}

func deliveryACKGameplay(t *testing.T, playerID uint16, id uint32) []byte {
	t.Helper()
	move, err := (game.PlayerMove{PlayerID: playerID, Entries: []game.PlayerMoveEntry{{PlayerID: playerID,
		Move: game.PlayerMoveSequence{Sequence: 1, TimeStamp: 100, CurrentPosX: 40, CurrentPosY: 80,
			CornerPosX: 40, CornerPosY: 80, EndPosX: 40, EndPosY: 80, WalkAndDirection: 0x10, Speed: 5}}}}).MarshalNetworkBinary()
	if err != nil {
		t.Fatalf("FIXTURE_ERROR: encode movement: %v", err)
	}
	randomCiphertext, err := game.EncodeQQTPPPGameplayBatch(game.GameplayBatch{GameID: id,
		AckFirstIndex: 0x1234, AckLastIndex: 0x1357, AckMask: 0xa5,
		Entries: []game.GameplayBatchEntry{{Index: 1, Package: game.GameplayDataPackage{
			PlayerID: playerID, GameID: id, Time: 100, MessageIndexes: []uint32{1},
			Messages: []game.BattleMessageData{{Time: 100, DataID: uint32(game.PlayerMoveSchema), Sequence: 1, GameTime: 100, Data: move}},
		}}}})
	if err != nil {
		t.Fatalf("FIXTURE_ERROR: encode full gameplay: %v", err)
	}
	plaintext, err := qqtea.Decrypt(randomCiphertext, []byte("qqt is the best!"))
	if err != nil {
		t.Fatalf("FIXTURE_ERROR: canonicalize full gameplay: %v", err)
	}
	body := deliveryACKEncrypt(t, plaintext)
	decoded, err := game.DecodeQQTPPPGameplayBatch(body)
	if err != nil || decoded.GameID != id || len(decoded.Entries) != 1 {
		t.Fatalf("FIXTURE_ERROR: full GameID precondition want=%d decoded=%+v err=%v", id, decoded, err)
	}
	return body
}
