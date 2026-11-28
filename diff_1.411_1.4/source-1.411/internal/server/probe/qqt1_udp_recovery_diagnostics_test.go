package probe

import (
	"bytes"
	"encoding/json"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
)

func TestQQT1QURDiagnosticsRealHandlerBranches(t *testing.T) {
	for _, scenario := range []string{"decode", "missing", "ambiguous", "bad-mac", "send-failed", "success"} {
		t.Run(scenario, func(t *testing.T) {
			s, actor, peer := newRoomPeerUDPTestServer(t)
			listener, source := qqt1SplitEgressSocket(t), qqt1SplitEgressSocket(t)
			local, remote := listener.LocalAddr().String(), source.LocalAddr().(*net.UDPAddr)
			key, identity := recoveryTestSecurity(t, actor)
			p := game.UDPRecoveryPacket{Kind: 1, Identity: identity, UIN: actor.UIN, PlayerID: actor.routingPlayerID(), Counter: 1, Nonce: [16]byte{7: 1}}
			want := qqt1QURDecodeReject
			switch scenario {
			case "missing":
				p.UIN++
				want = qqt1QUROwnerMissing
			case "ambiguous":
				peer.Profile = actor.Profile
				peer.setUIN(actor.UIN)
				peer.adventureSecurity.Store(actor.adventureSecurity.Load())
				want = qqt1QUROwnerAmbiguous
			case "bad-mac":
				want = qqt1QURReplayReject
			case "send-failed":
				listener.Close()
				want = qqt1QURSendFailed
			case "success":
				want = qqt1QURChallengeSent
			}
			wire, err := game.SealUDPRecovery(p, key)
			if err != nil {
				t.Fatal(err)
			}
			if scenario == "decode" {
				wire = []byte("QUR1")
			}
			if scenario == "bad-mac" {
				wire[len(wire)-1] ^= 1
			}
			s.handleLegacyUDPControl(listener, "diagnostic", "diagnostic", local, remote, wire)
			if s.qqt1UDPRecovery.counts[qqt1QURReceived].Load() != 1 || s.qqt1UDPRecovery.counts[want].Load() != 1 {
				t.Fatalf("wrong received/outcome counts: received=%d outcome=%d", s.qqt1UDPRecovery.counts[qqt1QURReceived].Load(), s.qqt1UDPRecovery.counts[want].Load())
			}
			if len(s.roomPeerUDPPresence) != 0 {
				t.Fatal("probe/rejection created presence")
			}
			if scenario != "success" {
				source.SetReadDeadline(time.Now().Add(10 * time.Millisecond))
				if _, _, err := source.ReadFromUDP(make([]byte, 128)); err == nil {
					t.Fatal("rejection returned data")
				}
				return
			}
			challenge, err := game.OpenUDPRecovery(recoveryTestRead(t, source), key)
			if err != nil || challenge.Kind != game.UDPRecoveryChallenge {
				t.Fatalf("challenge: %v", err)
			}
			challenge.Kind = game.UDPRecoveryConfirm
			confirm, err := game.SealUDPRecovery(challenge, key)
			if err != nil {
				t.Fatal(err)
			}
			s.handleLegacyUDPControl(listener, "diagnostic", "diagnostic", local, remote, confirm)
			ack, err := game.OpenUDPRecovery(recoveryTestRead(t, source), key)
			if err != nil || ack.Kind != game.UDPRecoveryAck {
				t.Fatalf("ACK: %v", err)
			}
			if s.qqt1UDPRecovery.counts[qqt1QURReceived].Load() != 2 || s.qqt1UDPRecovery.counts[qqt1QURConfirmCommitted].Load() != 1 || s.qqt1UDPRecovery.counts[qqt1QURAckSent].Load() != 1 || len(s.roomPeerUDPPresence) != 1 {
				t.Fatal("commit/ACK diagnostics changed exchange")
			}
		})
	}
}

func TestQQT1QURDiagnosticsNativeOnlyEmitsZeroWindow(t *testing.T) {
	s, actor, _ := newRoomPeerUDPTestServer(t)
	var output bytes.Buffer
	s.logWriter = &output
	listener, source := qqt1SplitEgressSocket(t), qqt1SplitEgressSocket(t)
	actor.remoteAddress = "192.0.2.99:10001"
	p := game.LegacyUDPControlPacket{Header: game.LegacyUDPControlHeader{Type: 1, UIN: actor.UIN, PlayerID: actor.routingPlayerID(), PacketNumber: 1}, Presence: &game.LegacyUDPEndpoint{Port: 12345}}
	wire, err := p.Encode()
	if err != nil {
		t.Fatal(err)
	}
	s.handleLegacyUDPControl(listener, "native", "native", listener.LocalAddr().String(), source.LocalAddr().(*net.UDPAddr), wire)
	last := time.Time{}
	s.reportUDPHealth(listener.LocalAddr().String(), &last)
	if !strings.Contains(output.String(), "qqt1_udp_recovery_summary") || !strings.Contains(output.String(), "received_0 decode_reject_0") {
		t.Fatal("native-only health omitted zero QUR window")
	}
	if len(s.roomPeerUDPPresence) != 0 {
		t.Fatal("unproved native sender acquired presence")
	}
}

func TestQQT1QURDiagnosticsConcurrentFlushBoundedAndPrivate(t *testing.T) {
	var output bytes.Buffer
	s := &Server{logWriter: &output}
	var wg sync.WaitGroup
	for k := 0; k < qqt1QURCounterCount; k++ {
		wg.Add(1)
		go func(k int) {
			defer wg.Done()
			for i := 0; i < 1000; i++ {
				s.qqt1UDPRecovery.counts[k].Add(1)
			}
		}(k)
	}
	wg.Wait()
	now := time.Now()
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); s.flushQQT1UDPRecovery(now) }()
	}
	wg.Wait()
	if strings.Count(output.String(), "\n") != 1 {
		t.Fatal("multiple listeners emitted duplicate summary")
	}
	var event logEvent
	if err := json.Unmarshal(bytes.TrimSpace(output.Bytes()), &event); err != nil {
		t.Fatal(err)
	}
	for _, name := range qqt1QURCounterNames {
		if !strings.Contains(event.Result, name+"_1000") {
			t.Fatalf("lost %s", name)
		}
	}
	if event.AccountID != "" || event.RemoteAddress != "" || event.ErrorContext != "" || event.AggregateScope != "all_listeners_all_senders_since_previous_flush" {
		t.Fatal("summary leaked identity or implies per-player scope")
	}
	s.flushQQT1UDPRecovery(now.Add(9 * time.Second))
	if strings.Count(output.String(), "\n") != 1 {
		t.Fatal("flushed early")
	}
	s.flushQQT1UDPRecovery(now.Add(10 * time.Second))
	if strings.Count(output.String(), "\n") != 2 || !strings.Contains(output.String(), "received_0 decode_reject_0") {
		t.Fatal("zero next window absent")
	}
}

func BenchmarkQQT1QURDiagnosticAtomicIncrement(b *testing.B) {
	var d qqt1UDPRecoveryDiagnostics
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		d.counts[qqt1QURReceived].Add(1)
	}
}

func BenchmarkQQT1QURDiagnosticRejectedFrame(b *testing.B) {
	s := &Server{}
	listener, remote, wire := &net.UDPConn{}, &net.UDPAddr{}, []byte("QUR1")
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		s.handleUDPRecovery(listener, "", "", "", remote, wire)
	}
}
