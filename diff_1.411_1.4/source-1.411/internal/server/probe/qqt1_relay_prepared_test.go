package probe

import (
	"bytes"
	"fmt"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
)

func TestQQT1PreparedCompressionRecipientRevalidation(t *testing.T) {
	for _, reason := range []string{"expiry", "closed", "login", "stage", "room", "disabled", "presence", "busy", "revoke"} {
		t.Run(reason, func(t *testing.T) {
			f := compressionTestFixture(t, 2)
			p := compressionTestContext(f, 1, 1)
			compressionTestHello(t, f, 1, p)
			target := compressionTestTargets(f)[0]
			raw := compressionTestPacket(t, f, 1, 16)
			var batch qqt1RelayEncodeBatch
			if _, selected := f.server.compressRoomPeerPayloadPrepared(target, 7, raw, time.Now(), &batch); !selected || batch.prepared == nil {
				t.Fatal("never prepared")
			}
			now := time.Now()
			switch reason {
			case "expiry":
				now = now.Add(roomPeerCompressionLease)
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
				f.server.roomPeerUDPMu.Lock()
				delete(f.server.roomPeerUDPPresence, f.players[1].UIN)
				f.server.roomPeerUDPMu.Unlock()
			case "busy":
				f.players[1].mu.Lock()
				defer f.players[1].mu.Unlock()
			case "revoke":
				f.server.revokeRoomPeerCompression(f.players[1].UIN)
			}
			got, selected := f.server.compressRoomPeerPayloadPrepared(target, 7, raw, now, &batch)
			if selected || !bytes.Equal(got, raw) {
				t.Fatal("prepared body bypassed current authorization/lease")
			}
		})
	}
}

func TestQQT1PreparedCompressionBatchLazyAndDifferentBody(t *testing.T) {
	f := compressionTestFixture(t, 3)
	raw := compressionTestPacket(t, f, 1, 16)
	targets := compressionTestTargets(f)
	var batch qqt1RelayEncodeBatch
	for _, target := range targets {
		got, selected := f.server.compressRoomPeerPayloadPrepared(target, 7, raw, time.Now(), &batch)
		if selected || !bytes.Equal(got, raw) || batch.attempted {
			t.Fatal("unnegotiated raw path did encoding work")
		}
	}
	for i := 1; i < 3; i++ {
		compressionTestHello(t, f, i, compressionTestContext(f, i, 1))
	}
	for i, packet := range [][]byte{raw, compressionTestPacket(t, f, 2, 16), raw} {
		wire, selected := f.server.compressRoomPeerPayloadPrepared(targets[0], 7, packet, time.Now(), &batch)
		if !selected {
			t.Fatal("compressible independent body rejected", i)
		}
		got := compressionTestNative(t, f, 1, compressionTestContext(f, 1, 1), wire)
		if !bytes.Equal(got, packet) {
			t.Fatal("different body's encoding was reused")
		}
	}
}

func TestQQT1PreparedCompressionWireLengthAndFreshSealing(t *testing.T) {
	for _, count := range []int{2, 3, 4, 8} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			f := compressionTestFixture(t, count)
			for i := 1; i < count; i++ {
				compressionTestHello(t, f, i, compressionTestContext(f, i, 1))
			}
			raw := compressionTestPacket(t, f, 1, 16)
			var batch qqt1RelayEncodeBatch
			seen := make(map[string]bool)
			for repeat := 0; repeat < 2; repeat++ {
				for i, target := range compressionTestTargets(f) {
					packet := game.CompactLegacyUDPMulticastForTarget(make([]byte, len(raw)), raw, target.PlayerID)
					old, _ := game.EncodeRelayCodec(packet)
					wire, selected := f.server.compressRoomPeerPayloadPrepared(target, 7, packet, time.Now(), &batch)
					if !selected || len(wire) != len(old)+game.RelayCompressionOverhead {
						t.Fatal("wire size changed")
					}
					if seen[string(wire)] {
						t.Fatal("sealed envelope reused")
					}
					seen[string(wire)] = true
					got := compressionTestNative(t, f, i+1, compressionTestContext(f, i+1, 1), wire)
					if !bytes.Equal(got, packet) {
						t.Fatal("recipient plaintext changed")
					}
					for j := 1; j < count; j++ {
						if j == i+1 {
							continue
						}
						if _, _, err := game.OpenRelayCompressedData(compressionTestContext(f, j, 1), f.keys[j], wire); err == nil {
							t.Fatal("envelope authenticated for another recipient")
						}
					}
				}
			}
		})
	}
}
