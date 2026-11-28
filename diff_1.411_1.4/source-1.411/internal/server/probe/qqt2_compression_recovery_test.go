package probe

// Independent composition of the ordinary target selector, sequence helpers,
// compression negotiation and UDP relay. No game process, scene callback,
// pickup observer, database, automatic sanction or protected native provider.

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"reflect"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
)

type qqt2CompressionDelivery struct {
	Phase      string `json:"phase"`
	Sender     int    `json:"sender"`
	Recipient  int    `json:"recipient"`
	Compressed bool   `json:"compressed"`
	Wire       string `json:"wire"`
	Native     string `json:"native"`
	Key        string `json:"synthetic_key,omitempty"`
	Context    string `json:"signed_hello,omitempty"`
}

type qqt2CompressionMatrix struct {
	f                peerProbeFixture
	contexts         map[int]game.RelayCompressionControl
	acks             map[int]game.RelayCompressionControl
	deliveries       []qqt2CompressionDelivery
	allowRawFallback bool // opt-in real-clock lease-expiry soak only
}

func qqt2NewCompressionMatrix(t *testing.T, count int, mixed bool) *qqt2CompressionMatrix {
	t.Helper()
	m := &qqt2CompressionMatrix{f: compressionTestFixture(t, count),
		contexts: make(map[int]game.RelayCompressionControl), acks: make(map[int]game.RelayCompressionControl)}
	for i := range m.f.players {
		if mixed && i%2 == 0 {
			continue
		}
		p := compressionTestContext(m.f, i, 1)
		m.acks[i] = compressionTestHello(t, m.f, i, p)
		m.contexts[i] = p
	}
	return m
}

// All three payload types share the same complete encrypted native batch, with
// real encoders and fixed ACK fields. Actor existence/gameplay execution is not
// asserted; the acceptance contract is exact opaque native bytes in every lane.
func (m *qqt2CompressionMatrix) packet(t *testing.T, sender int, sequence, stage uint32) []byte {
	t.Helper()
	p := m.f.players[sender]
	actor := p.routingPlayerID()
	move := game.PlayerMoveSequence{Sequence: uint16(sequence), TimeStamp: sequence * 20,
		CurrentPosX: 100, CurrentPosY: 100, EndPosX: 120, EndPosY: 100, Speed: 5}
	player, err := (game.PlayerMove{PlayerID: actor, Entries: []game.PlayerMoveEntry{{PlayerID: actor, Move: move}}}).MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	npcs := make([]game.PlayerMoveEntry, 16)
	for i := range npcs {
		npcs[i] = game.PlayerMoveEntry{PlayerID: uint16(20001 + i), Move: move}
	}
	npc, err := (game.PlayerMove{PlayerID: actor, Entries: npcs}).MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	bubble, err := (game.PlayerUseBombEvent{PlayerID: actor, ClientTime: sequence * 20,
		BombID: sequence + 1000, Row: 3, Column: 4, Power: 2}).MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	pkg := game.GameplayDataPackage{PlayerID: actor, GameID: stage, Time: sequence * 20,
		MessageIndexes: []uint32{sequence * 3, sequence*3 + 1, sequence*3 + 2}}
	for i, body := range [][]byte{player, npc, bubble} {
		schema := uint32(game.PlayerMoveSchema)
		if i == 2 {
			schema = uint32(game.PlayerUseBomb)
		}
		pkg.Messages = append(pkg.Messages, game.BattleMessageData{Time: sequence * 20, DataID: schema,
			Sequence: sequence*3 + uint32(i), GameTime: sequence * 20, Data: body})
	}
	cipher, err := game.EncodeQQTPPPGameplayBatch(game.GameplayBatch{GameID: stage, AckFirstIndex: 1,
		AckLastIndex: 13, AckMask: 0x55, Entries: []game.GameplayBatchEntry{{Index: uint16(sequence), Package: pkg}}})
	if err != nil {
		t.Fatal(err)
	}
	packet := game.LegacyUDPControlPacket{Header: game.LegacyUDPControlHeader{Type: 2, UIN: p.UIN,
		PlayerID: actor, PacketNumber: sequence + 1000}, Multicast: &game.LegacyUDPMulticastPayload{Data: cipher}}
	for i, peer := range m.f.players {
		if i != sender {
			packet.Multicast.Targets = append(packet.Multicast.Targets,
				game.LegacyUDPMulticastTarget{PlayerID: peer.routingPlayerID(), UIN: peer.UIN})
		}
	}
	wire, err := packet.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if len(wire) > game.LegacyUDPMaxDatagramSize {
		t.Fatal("oversized transport fixture")
	}
	return wire
}

func (m *qqt2CompressionMatrix) relay(t *testing.T, sender int, raw []byte, phase string) {
	t.Helper()
	packet, err := game.DecodeLegacyUDPControlPacket(raw)
	if err != nil {
		t.Fatal(err)
	}
	roomID, owner, targets, virtual, err := m.f.server.resolveLegacyUDPMulticastTargets(packet,
		m.f.sockets[sender].LocalAddr().(*net.UDPAddr))
	if err != nil || virtual != 0 || len(targets) != len(m.f.players)-1 || owner != m.f.players[sender] {
		t.Fatalf("ordinary target selection: targets=%d virtual=%d err=%v", len(targets), virtual, err)
	}
	_, _, err = m.f.server.inspectRoomPeerUDPSequenceAnchor(owner.UIN, owner.gameplayGameID(), packet.Multicast.Data)
	if err != nil {
		t.Fatal(err)
	}
	rewrite, err := m.f.server.normalizeRoomPeerUDPPacketNumberForGame(owner.UIN, packet.Header.PacketNumber, owner.gameplayGameID())
	if err != nil {
		t.Fatal(err)
	}
	packet.Header.PacketNumber = rewrite.Normalized
	normalized, err := packet.Encode()
	if err != nil {
		t.Fatal(err)
	}
	delivered := m.f.server.relayLegacyUDPMulticastPayload(m.f.listener, "qqt2-combined", m.f.listener.LocalAddr().String(),
		owner.UIN, roomID, normalized, targets, "current")
	if len(delivered) != len(targets) {
		t.Fatal("relay failed to send every target")
	}
	for recipient := range m.f.players {
		if recipient == sender {
			continue
		}
		wire := recoveryTestRead(t, m.f.sockets[recipient])
		context, capable := m.contexts[recipient]
		compressed := game.IsRelayCompressedData(wire)
		if compressed != capable && !(m.allowRawFallback && capable && !compressed) {
			t.Fatalf("%s sender=%d recipient=%d capable=%t compressed=%t", phase, sender, recipient, capable, compressed)
		}
		native := compressionTestNative(t, m.f, recipient, context, wire)
		assertRoomPeerRelayCopy(t, native, normalized, m.f.players[recipient].routingPlayerID(), false)
		decoded, err := game.DecodeLegacyUDPControlPacket(native)
		if err != nil || !bytes.Equal(decoded.Multicast.Data, packet.Multicast.Data) {
			t.Fatal("ACK, native encryption padding, ciphertext or event ordering changed")
		}
		delivery := qqt2CompressionDelivery{Phase: phase, Sender: sender + 1, Recipient: recipient + 1,
			Compressed: compressed, Wire: hex.EncodeToString(wire), Native: hex.EncodeToString(native)}
		if compressed {
			hello, e := game.SealRelayCompressionControl(context, m.f.keys[recipient])
			if e != nil {
				t.Fatal(e)
			}
			delivery.Context, delivery.Key = hex.EncodeToString(hello), hex.EncodeToString(m.f.keys[recipient])
		}
		m.deliveries = append(m.deliveries, delivery)
	}
}

func (m *qqt2CompressionMatrix) round(t *testing.T, sequence, stage uint32, phase string) {
	t.Helper()
	for sender := range m.f.players {
		m.relay(t, sender, m.packet(t, sender, sequence, stage), phase)
	}
}

func qqt2NoDatagram(t *testing.T, socket *net.UDPConn) {
	t.Helper()
	socket.SetReadDeadline(time.Now().Add(3 * time.Millisecond))
	if _, _, err := socket.ReadFromUDP(make([]byte, 2048)); err == nil {
		t.Fatal("retired endpoint received traffic")
	} else if netErr, ok := err.(net.Error); !ok || !netErr.Timeout() {
		t.Fatal(err)
	}
}

func TestQQT2CompressionIndependentRecoveryMatrix(t *testing.T) {
	var captures []qqt2CompressionDelivery
	for _, count := range []int{2, 3, 4, 8} {
		for _, mixed := range []bool{false, true} {
			t.Run(fmt.Sprintf("players_%d_mixed_%t", count, mixed), func(t *testing.T) {
				m := qqt2NewCompressionMatrix(t, count, mixed)
				m.round(t, 1, 77, "initial")
				for migrating := range m.f.players {
					before, err := json.Marshal(m.f.server.roomPeerUDPSequences)
					if err != nil {
						t.Fatal(err)
					}
					endpoints := make(map[uint32]roomPeerUDPEndpoint)
					for uin, e := range m.f.server.roomPeerUDPPresence {
						endpoints[uin] = e
					}
					caps := make(map[uint32]*roomPeerCompressionCapability)
					for uin, c := range m.f.server.roomPeerCompression.caps {
						caps[uin] = c
					}
					old := m.f.sockets[migrating]
					replacement := listenRoomPeerUDPTest(t)
					t.Cleanup(func() { replacement.Close() })
					confirm := recoveryTestExchange(t, m.f.server, m.f.listener, replacement, m.f.players[migrating],
						m.f.keys[migrating], m.f.ids[migrating], 1, 1)
					recoveredAt := time.Now()
					m.f.sockets[migrating] = replacement
					after, err := json.Marshal(m.f.server.roomPeerUDPSequences)
					if err != nil || !bytes.Equal(before, after) {
						t.Fatal("NAT migration changed a sequence namespace")
					}
					for i, peer := range m.f.players {
						if i == migrating {
							continue
						}
						if !reflect.DeepEqual(endpoints[peer.UIN], m.f.server.roomPeerUDPPresence[peer.UIN]) ||
							caps[peer.UIN] != m.f.server.roomPeerCompression.caps[peer.UIN] {
							t.Fatal("one recovery changed another peer endpoint or decoder")
						}
					}
					context, wasCapable := m.contexts[migrating]
					delete(m.contexts, migrating)
					if m.f.server.roomPeerCompression.caps[m.f.players[migrating].UIN] != nil {
						t.Fatal("old decoder survived migration")
					}
					m.round(t, uint32(10+migrating), 77, "migrated_raw_fallback")
					qqt2NoDatagram(t, old)
					// Old signed endpoint confirmation cannot move it back. A stale
					// compression confirmation cannot restore its old decoder either.
					m.f.server.handleLegacyUDPControl(m.f.listener, "qqt2", "old-recovery", m.f.listener.LocalAddr().String(),
						old.LocalAddr().(*net.UDPAddr), confirm)
					if wasCapable {
						compressionTestConfirm(t, m.f, migrating, m.acks[migrating])
						if m.f.server.roomPeerCompression.caps[m.f.players[migrating].UIN] != nil {
							t.Fatal("old confirm restored decoder")
						}
						context.Counter++
						context.Nonce[15]++
						m.acks[migrating] = compressionTestHello(t, m.f, migrating, context)
						m.contexts[migrating] = context
					}
					if m.f.server.roomPeerUDPPresence[m.f.players[migrating].UIN].Address.String() != replacement.LocalAddr().String() {
						t.Fatal("old endpoint was restored")
					}
					m.round(t, uint32(30+migrating), 77, "renegotiated")
					qqt2NoDatagram(t, old)
					// A new socket epoch can reuse the same externally observed port.
					// Exercise this immediately after NAT migration while all peers
					// are active, without discarding anyone else's receive namespace.
					peerSequences := make(map[uint32][]byte)
					for i, peer := range m.f.players {
						if i != migrating {
							peerSequences[peer.UIN], err = json.Marshal(m.f.server.roomPeerUDPSequences[peer.UIN])
							if err != nil {
								t.Fatal(err)
							}
						}
					}
					// The authenticated recovery protocol intentionally permits at
					// most one probe/confirmation cycle per second. Honor that real
					// clock; the earlier unpaced fixture timed out at this boundary.
					if delay := time.Until(recoveredAt.Add(time.Second + 10*time.Millisecond)); delay > 0 {
						time.Sleep(delay)
					}
					recoveryTestExchange(t, m.f.server, m.f.listener, replacement, m.f.players[migrating],
						m.f.keys[migrating], m.f.ids[migrating], 2, 2)
					for uin, previous := range peerSequences {
						current, e := json.Marshal(m.f.server.roomPeerUDPSequences[uin])
						if e != nil || !bytes.Equal(previous, current) || caps[uin] != m.f.server.roomPeerCompression.caps[uin] {
							t.Fatal("same-port socket reset changed another peer sequence or decoder")
						}
					}
					delete(m.contexts, migrating)
					m.round(t, uint32(50+migrating), 77, "same_port_epoch_raw")
					if wasCapable {
						compressionTestConfirm(t, m.f, migrating, m.acks[migrating])
						if m.f.server.roomPeerCompression.caps[m.f.players[migrating].UIN] != nil {
							t.Fatal("old epoch decoder restored")
						}
						context.Counter++
						context.Nonce[15]++
						m.acks[migrating] = compressionTestHello(t, m.f, migrating, context)
						m.contexts[migrating] = context
					}
					m.round(t, uint32(70+migrating), 77, "same_port_epoch_renegotiated")
				}
				if m.f.server.config.EnableRoomPeerDirectProbe {
					t.Fatal("DIRECT must remain disabled")
				}
				var wireBytes uint64
				for _, d := range m.deliveries {
					wireBytes += uint64(len(d.Wire) / 2)
				}
				stats := m.f.server.roomPeerBandwidth.totals
				if stats.Datagrams != uint64(len(m.deliveries)) || stats.PayloadBytes != wireBytes {
					t.Fatalf("wire counters disagree: %+v copies=%d bytes=%d", stats, len(m.deliveries), wireBytes)
				}
				t.Logf("players=%d mixed=%t migrations=%d same_port_resets=%d actual_udp_copies=%d actual_udp_payload_bytes=%d", count, mixed, count, count, len(m.deliveries), wireBytes)
				captures = append(captures, m.deliveries...)
			})
		}
	}
	data, err := json.Marshal(captures)
	if err != nil {
		t.Fatal(err)
	}
	qqt2MatrixWrite(t, "compression-recovery-final-datagrams.json", data)
}

func TestQQT2CompressionStageAndDuplicateMatrix(t *testing.T) {
	for _, count := range []int{2, 3, 4, 8} {
		for _, next := range []uint32{78, 333} {
			t.Run(fmt.Sprintf("players_%d_next_%d", count, next), func(t *testing.T) {
				m := qqt2NewCompressionMatrix(t, count, false)
				m.round(t, 1, 77, "old_stage")
				for _, p := range m.f.players {
					p.CurrentStageGameID = next
				}
				for sender, p := range m.f.players {
					old, err := game.DecodeLegacyUDPControlPacket(m.packet(t, sender, 50, 77))
					if err != nil {
						t.Fatal(err)
					}
					_, _, err = m.f.server.inspectRoomPeerUDPSequenceAnchor(p.UIN, next, old.Multicast.Data)
					if err == nil {
						t.Fatal("old first packet accepted before new-stage anchor")
					}
				}
				oldContexts := m.contexts
				m.contexts = make(map[int]game.RelayCompressionControl)
				// Index 1 is omitted. The first received current-stage frame must
				// remain raw until that recipient has confirmed its new decoder.
				m.round(t, 2, next, "first_current_raw")
				for i, p := range oldContexts {
					p.GameID, p.Counter = next, p.Counter+1
					p.Nonce[14]++
					m.acks[i] = compressionTestHello(t, m.f, i, p)
					m.contexts[i] = p
				}
				for _, seq := range []uint32{4, 3, 4, 7, 6, 5, 7} {
					m.round(t, seq, next, "reorder_duplicate")
				}
				t.Logf("players=%d stage=%d actual_udp_copies=%d old_first_rejections=%d omitted_first_frame=not_recovered", count, next, len(m.deliveries), count)
			})
		}
	}
}
