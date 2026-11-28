package probe

import (
	"bytes"
	"fmt"
	"net"
	"testing"
	"time"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

func compressionTestFixture(t *testing.T, count int) peerProbeFixture {
	t.Helper()
	mode := roomstate.GameTypeAdventure
	if count > int(roomstate.AdventureMaxSeats) {
		mode = roomstate.GameTypeCompetitiveNoItem
	}
	f := newPeerProbeFixture(t, count, mode)
	f.server.config.EnableRoomPeerDirectProbe = false
	return f
}

func compressionTestContext(f peerProbeFixture, index int, counter uint64) game.RelayCompressionControl {
	return game.RelayCompressionControl{Kind: game.RelayCompressionHello, Identity: f.ids[index], UIN: f.players[index].UIN,
		PlayerID: f.players[index].routingPlayerID(), GameID: 77, Counter: counter, Nonce: [16]byte{1, byte(index + 1), 3}}
}

func compressionTestChallenge(t *testing.T, f peerProbeFixture, index int, p game.RelayCompressionControl) game.RelayCompressionControl {
	t.Helper()
	wire, err := game.SealRelayCompressionControl(p, f.keys[index])
	if err != nil {
		t.Fatal(err)
	}
	f.server.handleLegacyUDPControl(f.listener, "codec", "hello", f.listener.LocalAddr().String(), f.sockets[index].LocalAddr().(*net.UDPAddr), wire)
	ack, err := game.OpenRelayCompressionControl(recoveryTestRead(t, f.sockets[index]), f.keys[index])
	expected := p
	expected.Kind, expected.Nonce = game.RelayCompressionAck, ack.Nonce
	if err != nil || ack != expected || ack.Nonce == ([16]byte{}) || ack.Nonce == p.Nonce {
		t.Fatalf("ACK %+v %v", ack, err)
	}
	return ack
}

func compressionTestConfirm(t *testing.T, f peerProbeFixture, index int, ack game.RelayCompressionControl) {
	t.Helper()
	ack.Kind = game.RelayCompressionConfirm
	wire, err := game.SealRelayCompressionControl(ack, f.keys[index])
	if err != nil {
		t.Fatal(err)
	}
	f.server.handleLegacyUDPControl(f.listener, "codec", "confirm", f.listener.LocalAddr().String(), f.sockets[index].LocalAddr().(*net.UDPAddr), wire)
}

func compressionTestHello(t *testing.T, f peerProbeFixture, index int, p game.RelayCompressionControl) game.RelayCompressionControl {
	t.Helper()
	ack := compressionTestChallenge(t, f, index, p)
	compressionTestConfirm(t, f, index, ack)
	return ack
}

func compressionTestPacket(t *testing.T, f peerProbeFixture, sequence uint32, npcs int) []byte {
	t.Helper()
	actor := f.players[0]
	moves := make([]game.PlayerMoveEntry, npcs)
	for i := range moves {
		moves[i] = game.PlayerMoveEntry{PlayerID: uint16(20001 + i), Move: game.PlayerMoveSequence{Sequence: uint16(sequence), TimeStamp: sequence * 20, CurrentPosX: 100, CurrentPosY: 100, EndPosX: 120, EndPosY: 100, Speed: 5}}
	}
	body, err := (game.PlayerMove{PlayerID: actor.routingPlayerID(), Entries: moves}).MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	pkg := game.GameplayDataPackage{PlayerID: actor.routingPlayerID(), GameID: 77, Time: sequence * 20, MessageIndexes: []uint32{sequence},
		Messages: []game.BattleMessageData{{Time: sequence * 20, DataID: uint32(game.PlayerMoveSchema), Sequence: sequence, GameTime: sequence * 20, Data: body}}}
	cipher, err := game.EncodeQQTPPPGameplayBatch(game.GameplayBatch{GameID: 77, AckFirstIndex: 1, AckLastIndex: 3, AckMask: 5, Entries: []game.GameplayBatchEntry{{Index: uint16(sequence), Package: pkg}}})
	if err != nil {
		t.Fatal(err)
	}
	packet := game.LegacyUDPControlPacket{Header: game.LegacyUDPControlHeader{Type: 2, UIN: actor.UIN, PlayerID: actor.routingPlayerID(), PacketNumber: sequence + 100}, Multicast: &game.LegacyUDPMulticastPayload{Data: cipher}}
	for _, p := range f.players[1:] {
		packet.Multicast.Targets = append(packet.Multicast.Targets, game.LegacyUDPMulticastTarget{PlayerID: p.routingPlayerID(), UIN: p.UIN})
	}
	raw, err := packet.Encode()
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func compressionTestTargets(f peerProbeFixture) []roomPeerUDPEndpoint {
	f.server.roomPeerUDPMu.Lock()
	defer f.server.roomPeerUDPMu.Unlock()
	var targets []roomPeerUDPEndpoint
	for _, p := range f.players[1:] {
		targets = append(targets, f.server.roomPeerUDPPresence[p.UIN])
	}
	return targets
}

func compressionTestNative(t *testing.T, f peerProbeFixture, index int, p game.RelayCompressionControl, wire []byte) []byte {
	t.Helper()
	if !game.IsRelayCompressedData(wire) {
		return wire
	}
	encoded, n, err := game.OpenRelayCompressedData(p, f.keys[index], wire)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := game.DecodeRelayCodec(encoded, n)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// Real loopback relay writes; deterministic input ordering includes delayed
// first frames and retransmitted/duplicate/out-of-order frames. This asserts
// transport equivalence, not complete gameplay/NPC simulation or net capacity.
func TestRoomPeerCompressionMixedClientsActualUDP(t *testing.T) {
	for _, count := range []int{2, 3, 4, 8} {
		t.Run(fmt.Sprintf("players_%d", count), func(t *testing.T) {
			f := compressionTestFixture(t, count)
			contexts := make(map[int]game.RelayCompressionControl)
			for i := 1; i < count; i += 2 {
				p := compressionTestContext(f, i, 1)
				compressionTestHello(t, f, i, p)
				contexts[i] = p
			}
			targets := compressionTestTargets(f)
			var rawTotal, wireTotal, compressedPackets uint64
			order := []uint32{2, 3, 1, 3, 5, 4, 8, 6, 7, 8, 10, 9, 12, 11, 15, 13, 14, 16}
			for _, sequence := range order {
				raw := compressionTestPacket(t, f, sequence, 16)
				delivered := f.server.relayLegacyUDPMulticastPayload(f.listener, "codec-test", f.listener.LocalAddr().String(), f.players[0].UIN, 7, raw, targets, "current")
				if len(delivered) != count-1 {
					t.Fatalf("delivered %d", len(delivered))
				}
				for i := 1; i < count; i++ {
					wire := recoveryTestRead(t, f.sockets[i])
					expected := game.CompactLegacyUDPMulticastForTarget(make([]byte, len(raw)), raw, f.players[i].routingPlayerID())
					p, capable := contexts[i]
					if game.IsRelayCompressedData(wire) != capable {
						t.Fatalf("client %d capable=%t compressed=%t", i, capable, game.IsRelayCompressedData(wire))
					}
					got := compressionTestNative(t, f, i, p, wire)
					if !bytes.Equal(got, expected) {
						t.Fatalf("player %d sequence %d native bytes changed", i, sequence)
					}
					rawTotal += uint64(len(expected))
					wireTotal += uint64(len(wire))
					if capable {
						compressedPackets++
					}
				}
			}
			stats := f.server.roomPeerBandwidth.totals
			if stats.PayloadBytes != wireTotal || stats.CompressedDatagrams != compressedPackets || stats.CompressionBytesSaved != rawTotal-wireTotal {
				t.Fatalf("counter mismatch: %+v raw=%d wire=%d", stats, rawTotal, wireTotal)
			}
			controls := uint64(len(contexts) * 3 * game.RelayCompressionControlSize)
			if wireTotal+controls >= rawTotal {
				t.Fatal("fixture did not save including initial negotiation")
			}
			t.Logf("players=%d original_compacted_bytes=%d compressed_wire_bytes=%d control_bytes=%d compressed_packets=%d exact=%d", count, rawTotal, wireTotal, controls, compressedPackets, len(order)*(count-1))
		})
	}
}

func TestRoomPeerCompressionAuthenticationAndNoCounterBurn(t *testing.T) {
	for _, reason := range []string{"mac", "identity", "uin", "player", "stage", "port", "listener", "disabled", "preparing"} {
		t.Run(reason, func(t *testing.T) {
			f := compressionTestFixture(t, 2)
			p := compressionTestContext(f, 1, 1000)
			from := cloneUDPAddr(f.sockets[1].LocalAddr().(*net.UDPAddr))
			listener := f.listener
			switch reason {
			case "identity":
				p.Identity[0]++
			case "uin":
				p.UIN++
			case "player":
				p.PlayerID++
			case "stage":
				p.GameID = 333
			case "port":
				from.Port++
			case "listener":
				listener = listenRoomPeerUDPTest(t)
				defer listener.Close()
			case "disabled":
				f.server.config.DisableRoomPeerCompression = true
			case "preparing":
				f.players[1].mu.Lock()
				f.players[1].CurrentGameID = 0
				f.players[1].CurrentStageGameID = 0
				f.players[1].mu.Unlock()
			}
			wire, err := game.SealRelayCompressionControl(p, f.keys[1])
			if err != nil {
				t.Fatal(err)
			}
			if reason == "mac" {
				wire[len(wire)-1] ^= 1
			}
			f.server.handleLegacyUDPControl(listener, "codec", "bad-hello", listener.LocalAddr().String(), from, wire)
			if f.server.roomPeerCompression.count.Load() != 0 {
				t.Fatal("invalid HELLO installed capability")
			}
			f.server.config.DisableRoomPeerCompression = false
			f.players[1].mu.Lock()
			f.players[1].CurrentGameID = 77
			f.players[1].CurrentStageGameID = 77
			f.players[1].mu.Unlock()
			compressionTestHello(t, f, 1, compressionTestContext(f, 1, 1))
		})
	}
}

func TestRoomPeerCompressionLeaseAndResetFallback(t *testing.T) {
	for _, reason := range []string{"expiry", "closed", "login", "stage", "room", "presence", "same-port-new-socket", "new-port", "disabled"} {
		t.Run(reason, func(t *testing.T) {
			f := compressionTestFixture(t, 2)
			p := compressionTestContext(f, 1, 1)
			compressionTestHello(t, f, 1, p)
			target := compressionTestTargets(f)[0]
			raw := compressionTestPacket(t, f, 1, 16)
			if _, ok := f.server.compressRoomPeerPayload(target, 7, raw, time.Now()); !ok {
				t.Fatal("fixture never compressed")
			}
			when := time.Now()
			switch reason {
			case "expiry":
				when = when.Add(roomPeerCompressionLease)
			case "closed":
				f.players[1].transportClosed.Store(true)
			case "login":
				f.players[1].adventureSecurity.Store(nil)
			case "stage":
				f.players[1].mu.Lock()
				f.players[1].CurrentStageGameID = 333
				f.players[1].mu.Unlock()
			case "room":
				f.players[1].setRoomID(8)
			case "disabled":
				f.server.config.DisableRoomPeerCompression = true
			case "presence":
				wire, err := (game.LegacyUDPControlPacket{Header: game.LegacyUDPControlHeader{Type: 1, UIN: p.UIN, PlayerID: p.PlayerID}, Presence: &game.LegacyUDPEndpoint{Port: 12345}}).Encode()
				if err != nil {
					t.Fatal(err)
				}
				f.server.handleLegacyUDPControl(f.listener, "codec", "presence", f.listener.LocalAddr().String(), f.sockets[1].LocalAddr().(*net.UDPAddr), wire)
				recoveryTestRead(t, f.sockets[1])
			case "same-port-new-socket":
				recoveryTestExchange(t, f.server, f.listener, f.sockets[1], f.players[1], f.keys[1], f.ids[1], 1, 2)
			case "new-port":
				socket := listenRoomPeerUDPTest(t)
				defer socket.Close()
				recoveryTestExchange(t, f.server, f.listener, socket, f.players[1], f.keys[1], f.ids[1], 1, 1)
			}
			got, ok := f.server.compressRoomPeerPayload(target, 7, raw, when)
			if ok || !bytes.Equal(got, raw) {
				t.Fatal("stale/disabled capability did not fall back to exact raw")
			}
			if reason == "expiry" {
				f.server.flushRoomPeerCompressionControl(when)
				if f.server.roomPeerCompression.count.Load() != 0 {
					t.Fatal("idle expired cache retained hot path")
				}
			}
		})
	}
}

func TestRoomPeerCompressionBusyActorAndUnknownAccountNeverWait(t *testing.T) {
	f := compressionTestFixture(t, 2)
	p := compressionTestContext(f, 1, 1)
	wire, _ := game.SealRelayCompressionControl(p, f.keys[1])
	f.players[1].mu.Lock()
	done := make(chan struct{})
	go func() {
		f.server.handleLegacyUDPControl(f.listener, "codec", "locked", f.listener.LocalAddr().String(), f.sockets[1].LocalAddr().(*net.UDPAddr), wire)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		f.players[1].mu.Unlock()
		<-done
		t.Fatal("HELLO reversed TCP/logout lock order")
	}
	f.players[1].mu.Unlock()
	compressionTestHello(t, f, 1, p) // Failed lock acquisition must not consume counter.
	p.UIN++
	wire, _ = game.SealRelayCompressionControl(p, f.keys[1])
	f.server.liveMu.Lock() // Unknown extension must not enter O(all sessions) resolver.
	done = make(chan struct{})
	go func() {
		f.server.handleLegacyUDPControl(f.listener, "codec", "unknown", f.listener.LocalAddr().String(), f.sockets[1].LocalAddr().(*net.UDPAddr), wire)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		f.server.liveMu.Unlock()
		<-done
		t.Fatal("unknown HELLO entered full live-session scan")
	}
	f.server.liveMu.Unlock()
}

func TestRoomPeerCompressionSmallPacketsAndReplay(t *testing.T) {
	f := compressionTestFixture(t, 2)
	p := compressionTestContext(f, 1, 1)
	compressionTestHello(t, f, 1, p)
	target := compressionTestTargets(f)[0]
	raw := compressionTestPacket(t, f, 1, 1)
	got, ok := f.server.compressRoomPeerPayload(target, 7, raw, time.Now())
	if ok || !bytes.Equal(got, raw) {
		t.Fatal("small packet did not take raw fast path")
	}
	cap := f.server.roomPeerCompression.caps[p.UIN]
	p.Nonce[0]++ // Replay with another context must not rewind the installed one.
	wire, _ := game.SealRelayCompressionControl(p, f.keys[1])
	f.server.handleLegacyUDPControl(f.listener, "codec", "replay", f.listener.LocalAddr().String(), target.Address, wire)
	if f.server.roomPeerCompression.caps[p.UIN] != cap {
		t.Fatal("replay replaced capability")
	}
}

func TestRoomPeerCompressionDelayedOldHelloMustNotReactivate(t *testing.T) {
	f := compressionTestFixture(t, 2)
	p := compressionTestContext(f, 1, 1)
	oldAck := compressionTestHello(t, f, 1, p)
	target := compressionTestTargets(f)[0]
	// An authenticated renewal was sent before close but has not reached the
	// server. A fresh socket reuses the same observed endpoint and native ID.
	p.Counter++
	delayed, err := game.SealRelayCompressionControl(p, f.keys[1])
	if err != nil {
		t.Fatal(err)
	}
	recoveryTestExchange(t, f.server, f.listener, f.sockets[1], f.players[1], f.keys[1], f.ids[1], 1, 2)
	f.server.handleLegacyUDPControl(f.listener, "codec", "delayed-old-context", f.listener.LocalAddr().String(), target.Address, delayed)
	challenge, err := game.OpenRelayCompressionControl(recoveryTestRead(t, f.sockets[1]), f.keys[1])
	if err != nil || challenge.Kind != game.RelayCompressionAck {
		t.Fatalf("challenge: %+v %v", challenge, err)
	}
	raw := compressionTestPacket(t, f, 1, 16)
	got, compressed := f.server.compressRoomPeerPayload(target, 7, raw, time.Now())
	if compressed || !bytes.Equal(got, raw) {
		t.Fatal("delayed old HELLO reactivated a decoder that the replacement socket no longer owns")
	}
	compressionTestConfirm(t, f, 1, oldAck)
	if f.server.roomPeerCompression.count.Load() != 0 {
		t.Fatal("old confirmation survived the fresh server challenge")
	}
	p.Counter++
	p.Nonce[0]++
	compressionTestHello(t, f, 1, p)
	got, compressed = f.server.compressRoomPeerPayload(target, 7, raw, time.Now())
	if !compressed || !bytes.Equal(compressionTestNative(t, f, 1, p, got), raw) {
		t.Fatal("current socket failed to confirm its own decoder")
	}
}

func TestRoomPeerCompressionChallengeLifecycle(t *testing.T) {
	for _, reason := range []string{"no-confirm", "wrong-challenge", "expired", "registration", "same-port-new-socket", "lease-origin-and-duplicate", "new-context-pending"} {
		t.Run(reason, func(t *testing.T) {
			f := compressionTestFixture(t, 2)
			p := compressionTestContext(f, 1, 1)
			ack := compressionTestChallenge(t, f, 1, p)
			if f.server.roomPeerCompression.count.Load() != 0 {
				t.Fatal("HELLO activated data before return challenge")
			}
			pending := f.server.roomPeerCompression.pending[p.UIN]
			if pending == nil {
				t.Fatal("missing pending challenge")
			}
			switch reason {
			case "no-confirm":
			case "wrong-challenge":
				ack.Nonce[0]++
				compressionTestConfirm(t, f, 1, ack)
			case "expired":
				pending.capability.touched = time.Now().Add(-roomPeerCompressionPending)
				compressionTestConfirm(t, f, 1, ack)
			case "registration":
				wire, err := (game.LegacyUDPControlPacket{Header: game.LegacyUDPControlHeader{Type: 1, UIN: p.UIN, PlayerID: p.PlayerID}, Presence: &game.LegacyUDPEndpoint{Port: 12345}}).Encode()
				if err != nil {
					t.Fatal(err)
				}
				f.server.handleLegacyUDPControl(f.listener, "codec", "presence", f.listener.LocalAddr().String(), f.sockets[1].LocalAddr().(*net.UDPAddr), wire)
				recoveryTestRead(t, f.sockets[1])
				compressionTestConfirm(t, f, 1, ack)
			case "same-port-new-socket":
				recoveryTestExchange(t, f.server, f.listener, f.sockets[1], f.players[1], f.keys[1], f.ids[1], 1, 2)
				compressionTestConfirm(t, f, 1, ack)
			case "lease-origin-and-duplicate":
				issued := time.Now().Add(-5 * time.Second)
				pending.capability.touched = issued
				compressionTestConfirm(t, f, 1, ack)
				cap := f.server.roomPeerCompression.caps[p.UIN]
				if cap == nil || !cap.touched.Equal(issued) {
					t.Fatal("confirm reset lease to its arrival")
				}
				compressionTestConfirm(t, f, 1, ack)
				if f.server.roomPeerCompression.caps[p.UIN] != cap || !cap.touched.Equal(issued) {
					t.Fatal("duplicate confirm refreshed lease")
				}
				raw := compressionTestPacket(t, f, 1, 16)
				if _, selected := f.server.compressRoomPeerPayload(compressionTestTargets(f)[0], 7, raw, issued.Add(roomPeerCompressionLease)); selected {
					t.Fatal("lease exceeded challenge deadline")
				}
				return
			case "new-context-pending":
				compressionTestConfirm(t, f, 1, ack)
				p.Counter++
				p.Nonce[0]++
				compressionTestChallenge(t, f, 1, p)
				compressionTestConfirm(t, f, 1, ack) // old signed return cannot activate the new pending context
			}
			if f.server.roomPeerCompression.count.Load() != 0 {
				t.Fatalf("%s installed an unconfirmed capability", reason)
			}
			raw := compressionTestPacket(t, f, 1, 16)
			if got, selected := f.server.compressRoomPeerPayload(compressionTestTargets(f)[0], 7, raw, time.Now()); selected || !bytes.Equal(got, raw) {
				t.Fatal("pending decoder changed ordinary data")
			}
		})
	}
}

func TestRoomPeerCompressionRotatingNonceChallengeBudget(t *testing.T) {
	f := compressionTestFixture(t, 2)
	p := compressionTestContext(f, 1, 0)
	for i := 0; i < 4; i++ {
		p.Counter++
		p.Nonce[0]++
		compressionTestHello(t, f, 1, p)
	}
	p.Counter++
	p.Nonce[0]++
	wire, err := game.SealRelayCompressionControl(p, f.keys[1])
	if err != nil {
		t.Fatal(err)
	}
	f.server.handleLegacyUDPControl(f.listener, "codec", "limited", f.listener.LocalAddr().String(), f.sockets[1].LocalAddr().(*net.UDPAddr), wire)
	r := &f.server.roomPeerCompression
	if r.count.Load() != 0 || len(r.pending) != 0 || r.controlOutput != 4 {
		t.Fatalf("changing nonce bypassed budget or kept wrong decoder: caps=%d pending=%d output=%d", r.count.Load(), len(r.pending), r.controlOutput)
	}
	f.server.revokeRoomPeerCompression(p.UIN)
	p.Counter++
	wire, _ = game.SealRelayCompressionControl(p, f.keys[1])
	f.server.handleLegacyUDPControl(f.listener, "codec", "limited-after-revoke", f.listener.LocalAddr().String(), f.sockets[1].LocalAddr().(*net.UDPAddr), wire)
	if r.controlOutput != 4 {
		t.Fatal("socket re-registration reset the login budget")
	}
	budget := r.helloBudget[p.UIN]
	budget.start = time.Now().Add(-time.Second)
	r.helloBudget[p.UIN] = budget
	p.Counter++
	compressionTestHello(t, f, 1, p)
	if r.count.Load() != 1 || r.controlOutput != 5 {
		t.Fatal("normal retry did not recover after rate limit")
	}
}

func TestRoomPeerCompressionFullPendingTableRevokesChangedContext(t *testing.T) {
	f := compressionTestFixture(t, 2)
	p := compressionTestContext(f, 1, 1)
	compressionTestHello(t, f, 1, p)
	r := &f.server.roomPeerCompression
	r.pruned = time.Now()
	for i := 0; i < roomPeerCompressionCapacity; i++ {
		r.pending[uint32(i+100)] = &roomPeerCompressionChallenge{capability: roomPeerCompressionCapability{
			owner: f.players[0], security: f.players[0].adventureSecurity.Load(), touched: time.Now(),
		}}
	}
	p.Counter++
	p.Nonce[0]++
	wire, err := game.SealRelayCompressionControl(p, f.keys[1])
	if err != nil {
		t.Fatal(err)
	}
	f.server.handleLegacyUDPControl(f.listener, "codec", "full-pending", f.listener.LocalAddr().String(), f.sockets[1].LocalAddr().(*net.UDPAddr), wire)
	if r.caps[p.UIN] != nil || r.count.Load() != 0 {
		t.Fatal("full pending table left the changed socket's old decoder active")
	}
	if len(r.pending) > roomPeerCompressionCapacity {
		t.Fatal("pending bound exceeded")
	}
	raw := compressionTestPacket(t, f, 1, 16)
	if got, selected := f.server.compressRoomPeerPayload(compressionTestTargets(f)[0], 7, raw, time.Now()); selected || !bytes.Equal(got, raw) {
		t.Fatal("capacity failure did not preserve raw relay")
	}
}
