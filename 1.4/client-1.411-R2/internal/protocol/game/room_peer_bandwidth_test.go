package game

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func bandwidthTestPacket(tb testing.TB, targets int, payload []byte) []byte {
	tb.Helper()
	packet := LegacyUDPControlPacket{
		Header: LegacyUDPControlHeader{Type: LegacyUDPMulticastType, Flags: 0,
			PacketNumber: 0xfffffff1, PlayerID: 1, UIN: 1_000_001},
		Multicast: &LegacyUDPMulticastPayload{Data: payload},
	}
	for i := 0; i < targets; i++ {
		packet.Multicast.Targets = append(packet.Multicast.Targets, LegacyUDPMulticastTarget{PlayerID: uint16(i + 2), UIN: uint32(1_000_002 + i)})
	}
	data, err := packet.Encode()
	if err != nil {
		tb.Fatal(err)
	}
	return data
}

func TestRoomPeerCompactionPreservesCiphertextAndNativeIdentity(t *testing.T) {
	for _, count := range []int{1, 2, 3, 7, 8} {
		for _, size := range []int{1, 2, 17, 88, 511, 958} {
			t.Run(fmt.Sprintf("targets_%d_payload_%d", count, size), func(t *testing.T) {
				payload := make([]byte, size)
				for i := range payload {
					payload[i] = byte(i*37 + 5)
				}
				original := bandwidthTestPacket(t, count, payload)
				unchanged := append([]byte(nil), original...)
				scratch := make([]byte, LegacyUDPMaxDatagramSize)
				for player := uint16(2); player < uint16(count+2); player++ {
					got := CompactLegacyUDPMulticastForTarget(scratch, original, player)
					packet, err := DecodeLegacyUDPControlPacket(got)
					if err != nil {
						t.Fatal(err)
					}
					if packet.Header.UIN != 1_000_001 || packet.Header.PlayerID != 1 ||
						packet.Header.PacketNumber != 0xfffffff1 || packet.Header.Flags != 0 ||
						len(packet.Multicast.Targets) != 1 || packet.Multicast.Targets[0] != (LegacyUDPMulticastTarget{PlayerID: player, UIN: 1_000_000 + uint32(player)}) ||
						!bytes.Equal(packet.Multicast.Data, payload) || len(original)-len(got) != 6*(count-1) {
						t.Fatalf("changed event, ACK, identity or size: %+v", packet)
					}
					if count == 1 && &got[0] != &original[0] {
						t.Fatal("single-recipient fast path allocated/rewrote the datagram")
					}
				}
				if !bytes.Equal(original, unchanged) {
					t.Fatal("rewriting a recipient corrupted the input for subsequent peers")
				}
			})
		}
	}
}

func TestRoomPeerCompactionFallsBackWithoutDropping(t *testing.T) {
	original := bandwidthTestPacket(t, 3, []byte{1, 2, 3, 4})
	for _, scenario := range []string{"short", "declared_size", "wrong_type", "routes", "checksum", "missing_target", "zero_player", "duplicate_player", "zero_uin", "scratch_short"} {
		t.Run(scenario, func(t *testing.T) {
			data := append([]byte(nil), original...)
			scratch := make([]byte, 1024)
			player := uint16(2)
			switch scenario {
			case "short":
				data = data[:17]
			case "declared_size":
				data[1]--
			case "wrong_type":
				data[14] = 3
			case "routes":
				data[17] = 7
			case "checksum":
				data[len(data)-1] ^= 1
			case "missing_target":
				player = 7
			case "zero_player":
				player = 0
			case "duplicate_player":
				copy(data[24:26], data[18:20])
				data[15], data[16] = 0, 0
				binary.BigEndian.PutUint16(data[15:17], legacyUDPChecksum(data))
			case "zero_uin":
				clear(data[20:24])
				data[15], data[16] = 0, 0
				binary.BigEndian.PutUint16(data[15:17], legacyUDPChecksum(data))
			case "scratch_short":
				scratch = scratch[:1]
			}
			got := CompactLegacyUDPMulticastForTarget(scratch, data, player)
			if &got[0] != &data[0] || !bytes.Equal(got, data) {
				t.Fatal("optimization dropped or rewrote fallback input")
			}
		})
	}
}

func TestRoomPeerCompactionNativeFixtures(t *testing.T) {
	payload, err := hex.DecodeString(nativeMovementBatchHex)
	if err != nil {
		t.Fatal(err)
	}
	compact := hex.EncodeToString(nativeMovementBatchPlaintext(t)[11:])
	type fixture struct {
		Name      string `json:"name"`
		GameID    uint32 `json:"game_id"`
		Datagram  string `json:"datagram"`
		Compact   string `json:"compact"`
		Recipient uint16 `json:"recipient"`
	}
	var fixtures []fixture
	for _, count := range []int{1, 2, 3, 7} {
		original := bandwidthTestPacket(t, count, payload)
		for player := uint16(2); player < uint16(count+2); player++ {
			for _, mode := range []string{"original", "compacted"} {
				data := original
				if mode == "compacted" {
					data = CompactLegacyUDPMulticastForTarget(make([]byte, 1024), original, player)
				}
				fixtures = append(fixtures, fixture{fmt.Sprintf("routes_%d_player_%d_%s", count, player, mode), 16, hex.EncodeToString(data), compact, player})
			}
		}
	}
	if directory := os.Getenv("QQT_NATIVE_PEER_FIXTURES"); directory != "" {
		if err := os.MkdirAll(directory, 0755); err != nil {
			t.Fatal(err)
		}
		encoded, err := json.MarshalIndent(fixtures, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(directory, "bandwidth-fixtures.json"), encoded, 0644); err != nil {
			t.Fatal(err)
		}
	}
}

func BenchmarkRoomPeerCompaction(b *testing.B) {
	for _, targets := range []int{1, 3, 7} {
		for _, size := range []int{16, 88, 512} {
			b.Run(fmt.Sprintf("targets_%d_payload_%d", targets, size), func(b *testing.B) {
				data := bandwidthTestPacket(b, targets, make([]byte, size))
				scratch := make([]byte, 1024)
				b.ReportAllocs()
				b.SetBytes(int64(len(data)))
				b.ResetTimer()
				for b.Loop() {
					if got := CompactLegacyUDPMulticastForTarget(scratch, data, 2); len(got) != 24+size {
						b.Fatal("invalid output")
					}
				}
				b.ReportMetric(float64(6*(targets-1)), "saved_bytes/copy")
				b.ReportMetric(100*float64(6*(targets-1))/float64(len(data)+28), "IPv4_saved_pct")
			})
		}
	}
}
