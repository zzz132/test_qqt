package probe

import (
	"fmt"
	"net"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
)

// Exercise only authenticated transport control, target resolution and relay
// writes. Native gameplay consumers and persistent player data are not invoked.
func TestQQT2RelayRecipientListener(t *testing.T) {
	for _, compactDisabled := range []bool{false, true} {
		for _, compressed := range []bool{false, true} {
			t.Run(fmt.Sprintf("full_routes_%t_compression_%t", compactDisabled, compressed), func(t *testing.T) {
				f := compressionTestFixture(t, 3)
				f.server.config.DisableRoomPeerRouteCompaction = compactDisabled
				alternate := listenRoomPeerUDPTest(t)
				t.Cleanup(func() { alternate.Close() })
				listeners := []*net.UDPConn{f.listener, alternate, f.listener}
				// Only one secondary changes server listener. Its observed client
				// endpoint stays the same and must be authenticated again.
				recoveryTestExchange(t, f.server, alternate, f.sockets[1], f.players[1], f.keys[1], f.ids[1], 1)
				contexts := make([]game.RelayCompressionControl, len(f.players))
				if compressed {
					for i := range f.players {
						contexts[i] = compressionTestContext(f, i, 1)
						negotiation := f
						negotiation.listener = listeners[i]
						compressionTestHello(t, negotiation, i, contexts[i])
					}
				}
				m := qqt2CompressionMatrix{f: f}
				for sender := range f.players {
					raw := m.packet(t, sender, 1, 77)
					packet, err := game.DecodeLegacyUDPControlPacket(raw)
					if err != nil {
						t.Fatal(err)
					}
					room, owner, targets, virtual, err := f.server.resolveLegacyUDPMulticastTargets(packet, f.sockets[sender].LocalAddr().(*net.UDPAddr))
					if err != nil || owner != f.players[sender] || len(targets) != 2 || virtual != 0 {
						t.Fatalf("target resolution: targets=%d virtual=%d err=%v", len(targets), virtual, err)
					}
					delivered := f.server.relayLegacyUDPMulticastPayload(listeners[sender], "recipient-listener", listeners[sender].LocalAddr().String(), owner.UIN, room, raw, targets, "current")
					if len(delivered) != 2 {
						t.Fatal("relay did not write both recipients")
					}
					for recipient, socket := range f.sockets {
						if recipient == sender {
							continue
						}
						socket.SetReadDeadline(time.Now().Add(time.Second))
						wire := make([]byte, 2048)
						n, source, err := socket.ReadFromUDP(wire)
						if err != nil {
							t.Fatal(err)
						}
						if want := listeners[recipient].LocalAddr().String(); source.String() != want {
							t.Errorf("sender=%d recipient=%d source=%s, authenticated recipient listener=%s", sender, recipient, source, want)
						}
						wire = wire[:n]
						if game.IsRelayCompressedData(wire) != compressed {
							t.Fatal("negotiated receiver compression was not preserved")
						}
						native := compressionTestNative(t, f, recipient, contexts[recipient], wire)
						assertRoomPeerRelayCopy(t, native, raw, f.players[recipient].routingPlayerID(), compactDisabled)
					}
				}
			})
		}
	}
}

func TestQQT2RelayRecipientListenerFailureIsIsolated(t *testing.T) {
	f := compressionTestFixture(t, 3)
	alternate := listenRoomPeerUDPTest(t)
	t.Cleanup(func() { alternate.Close() })
	recoveryTestExchange(t, f.server, alternate, f.sockets[1], f.players[1], f.keys[1], f.ids[1], 1)
	alternate.Close()
	raw := compressionTestPacket(t, f, 1, 16)
	packet, err := game.DecodeLegacyUDPControlPacket(raw)
	if err != nil {
		t.Fatal(err)
	}
	room, owner, targets, virtual, err := f.server.resolveLegacyUDPMulticastTargets(packet, f.sockets[0].LocalAddr().(*net.UDPAddr))
	if err != nil || len(targets) != 2 || virtual != 0 {
		t.Fatalf("target resolution failed: %v", err)
	}
	delivered := f.server.relayLegacyUDPMulticastPayload(f.listener, "recipient-failure", f.listener.LocalAddr().String(), owner.UIN, room, raw, targets, "current")
	if _, ok := delivered[f.players[2].routingPlayerID()]; !ok || len(delivered) != 1 {
		t.Errorf("closed recipient listener must fail independently: delivered=%v", delivered)
	}
	assertRoomPeerRelayCopy(t, recoveryTestRead(t, f.sockets[2]), raw, f.players[2].routingPlayerID(), false)
	qqt2NoDatagram(t, f.sockets[1])
	report, ok := f.server.roomPeerBandwidth.take(time.Now().Add(11 * time.Second))
	if !ok || report.WriteErrors != 1 || report.Datagrams != 1 {
		t.Fatalf("failed recipient counted as delivery: %+v", report)
	}
}
