package game

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"qqtang/internal/protocol/qqtea"
)

func relayCodecFixture(t testing.TB, plain []byte, targets int) []byte {
	t.Helper()
	cipher, err := qqtea.EncryptWithReader(plain, qqtpppGameplayKey, bytes.NewReader(bytes.Repeat([]byte{0xf3, 0x97, 0x6d}, 4)))
	if err != nil {
		t.Fatal(err)
	}
	return relayCodecCipherFixture(t, cipher, targets)
}

func relayCodecCipherFixture(t testing.TB, cipher []byte, targets int) []byte {
	t.Helper()
	routes := make([]LegacyUDPMulticastTarget, targets)
	for i := range routes {
		routes[i] = LegacyUDPMulticastTarget{PlayerID: uint16(i + 2), UIN: uint32(1000002 + i)}
	}
	packet, err := (LegacyUDPControlPacket{
		Header:    LegacyUDPControlHeader{Flags: 0xa3, PacketNumber: 0xfffffff1, PlayerID: 1, UIN: 1000001, Type: LegacyUDPMulticastType},
		Multicast: &LegacyUDPMulticastPayload{Targets: routes, Data: cipher},
	}).Encode()
	if err != nil {
		t.Fatal(err)
	}
	return packet
}

func TestRelayCodecRoundTripOpaqueACKAndPadding(t *testing.T) {
	for targets := 1; targets <= 8; targets++ {
		for n := 0; n < 136; n++ {
			// Opaque bytes, including count=0 ACK and unsupported event tags.
			plain := bytes.Repeat([]byte{0, 0xff, 0, 0, 0x33, 0, 0}, n/7+1)[:n]
			packet := relayCodecFixture(t, plain, targets)
			before := append([]byte(nil), packet...)
			packed, ok := EncodeRelayCodec(packet)
			if !ok {
				t.Fatal("compressible fixture rejected")
			}
			decoded, err := DecodeRelayCodec(packed, len(packet))
			if err != nil || !bytes.Equal(decoded, packet) || !bytes.Equal(before, packet) {
				t.Fatalf("targets=%d size=%d: %v", targets, n, err)
			}
		}
	}
	large := relayCodecFixture(t, bytes.Repeat([]byte{0x31}, 990), 1)
	if len(large) != RelayCodecMaxSize {
		t.Fatal("missing 1KiB boundary")
	}
	packed, ok := EncodeRelayCodec(large)
	if !ok {
		t.Fatal("max size rejected")
	}
	got, err := DecodeRelayCodec(packed, len(large))
	if err != nil || !bytes.Equal(got, large) {
		t.Fatal("max size round trip", err)
	}
}

func TestRelayCodecRejectsMalformedAndUnprofitable(t *testing.T) {
	packet := relayCodecFixture(t, bytes.Repeat([]byte{0}, 128), 1)
	for _, n := range []int{0, 1, 17, 24, 39, 1025} {
		if _, ok := EncodeRelayCodec(make([]byte, n)); ok {
			t.Fatalf("accepted size %d", n)
		}
	}
	for _, offset := range []int{0, 7, 9, 13, 15, 17, 18, 20, len(packet) - 1} {
		bad := append([]byte(nil), packet...)
		bad[offset] ^= 0x80
		if _, ok := EncodeRelayCodec(bad); ok {
			t.Fatalf("accepted damaged packet at %d", offset)
		}
	}
	packed, _ := EncodeRelayCodec(packet)
	for n := 0; n < len(packed); n++ {
		if _, err := DecodeRelayCodec(packed[:n], len(packet)); err == nil {
			t.Fatalf("accepted truncation at %d", n)
		}
	}
	for _, length := range []int{-1, 0, 39, 1025, int(^uint(0) >> 1)} {
		if _, err := DecodeRelayCodec(packed, length); err == nil {
			t.Fatalf("accepted output size %d", length)
		}
	}
	if _, err := DecodeRelayCodec(append(append([]byte(nil), packed...), 0, 1), len(packet)); err == nil {
		t.Fatal("accepted trailing literal")
	}
	transformed, err := relayCodecUnpack(packed, len(packet))
	if err != nil {
		t.Fatal(err)
	}
	for _, offset := range []int{0, 7, 9, 13, 15, 17, 18, 20, len(transformed) - 1} {
		bad := append([]byte(nil), transformed...)
		bad[offset] ^= 0x80
		if _, err := DecodeRelayCodec(relayCodecPack(bad), len(packet)); err == nil {
			t.Fatalf("accepted corrupt transformed byte %d", offset)
		}
	}
	random := make([]byte, 990)
	rand.New(rand.NewSource(112)).Read(random)
	if packed, ok := EncodeRelayCodec(relayCodecFixture(t, random, 1)); ok || packed != nil {
		t.Fatal("unprofitable input selected")
	}
}

func TestRelayCodecLZBounds(t *testing.T) {
	for _, bad := range [][]byte{{}, {128}, {128, 0}, {128, 1}, {0}, {127, 1}, {0, 1, 255, 1}} {
		if _, err := relayCodecUnpack(bad, 40); err == nil {
			t.Fatalf("accepted %x", bad)
		}
	}
	valid := []byte{0, 7, 128, 1}
	out, err := relayCodecUnpack(valid, 4)
	if err != nil || !bytes.Equal(out, []byte{7, 7, 7, 7}) {
		t.Fatal("overlap copy failed", err)
	}
	if _, err := relayCodecUnpack(valid, 3); err == nil {
		t.Fatal("over-expansion accepted")
	}
	for n := 1; n <= RelayCodecMaxSize; n++ {
		data := make([]byte, n)
		rand.New(rand.NewSource(int64(n))).Read(data)
		packed := relayCodecPack(data)
		if len(packed) > RelayCodecMaxSize {
			continue
		} // encoder public API falls back.
		got, err := relayCodecUnpack(packed, n)
		if err != nil || !bytes.Equal(got, data) {
			t.Fatalf("LZ size=%d: %v", n, err)
		}
	}
}

type relayCodecCase struct {
	Name     string
	Original []byte
}

func relayCodecExternalCases(t *testing.T) []relayCodecCase {
	t.Helper()
	var cases []relayCodecCase
	if filename := os.Getenv("QQT_RELAY_CODEC_MATRIX"); filename != "" {
		data, err := os.ReadFile(filename)
		if err != nil {
			t.Fatal(err)
		}
		var fixture struct {
			Cases []struct {
				Players int
				Profile string
				Streams []struct {
					Packets []struct{ Kind, Datagram string }
				}
			}
		}
		if err = json.Unmarshal(data, &fixture); err != nil {
			t.Fatal(err)
		}
		if len(fixture.Cases) == 0 {
			t.Fatal("empty matrix cases")
		}
		for _, c := range fixture.Cases {
			if c.Players != 2 && c.Players != 3 && c.Players != 4 && c.Players != 8 {
				t.Fatal("unsupported player count")
			}
			if len(c.Streams) != c.Players*(c.Players-1) {
				t.Fatal("incomplete matrix streams")
			}
			for _, s := range c.Streams {
				if len(s.Packets) == 0 {
					t.Fatal("empty matrix packets")
				}
				for _, p := range s.Packets {
					wire, err := hex.DecodeString(p.Datagram)
					if err != nil || len(wire) == 0 {
						t.Fatal("invalid matrix datagram")
					}
					at, err := relayCodecBatchOffset(wire, true)
					if err != nil {
						t.Fatal("invalid frozen native packet", err)
					}
					if _, err = qqtea.DecryptFormatted(wire[at:], qqtpppGameplayKey); err != nil {
						t.Fatal("invalid frozen QQ-TEA", err)
					}
					cases = append(cases, relayCodecCase{fmt.Sprintf("%dp/%s/%s", c.Players, c.Profile, p.Kind), wire})
				}
			}
		}
	}
	if filename := os.Getenv("QQT_RELAY_CODEC_NPC"); filename != "" {
		data, err := os.ReadFile(filename)
		if err != nil {
			t.Fatal(err)
		}
		var fixture []struct{ Name, Batch string }
		if err = json.Unmarshal(data, &fixture); err != nil || len(fixture) == 0 {
			t.Fatal("empty/invalid NPC fixture")
		}
		for _, c := range fixture {
			cipher, err := hex.DecodeString(c.Batch)
			if err != nil {
				t.Fatal(err)
			}
			cases = append(cases, relayCodecCase{"npc_codec_fixture/" + c.Name, relayCodecCipherFixture(t, cipher, 1)})
		}
	}
	return cases
}

func TestRelayCodecCrossLanguageAndFrozenTrace(t *testing.T) {
	executable := os.Getenv("QQT_RELAY_CODEC_NATIVE")
	if executable == "" {
		t.Skip("set QQT_RELAY_CODEC_NATIVE to the standalone x86 codec test")
	}
	cases := relayCodecExternalCases(t)
	for targets := 1; targets <= 8; targets++ {
		for n := 0; n < 16; n++ {
			cases = append(cases, relayCodecCase{fmt.Sprintf("opaque/%d/%d", targets, n), relayCodecFixture(t, bytes.Repeat([]byte{0, 0, 0xff, 0, 0x27}, n+1), targets)})
		}
	}
	cases = append(cases, relayCodecCase{"limit_1024", relayCodecFixture(t, bytes.Repeat([]byte{0}, 990), 1)})
	type totals struct {
		Packets, OriginalBytes, PackedBytes, ExactRestored, Fallbacks int
		WithOverhead                                                  map[int]int
	}
	reports := map[string]*totals{}
	benchmarkFixtures := map[string]map[string]string{}
	var input bytes.Buffer
	started := time.Now()
	for _, c := range cases {
		packed, ok := EncodeRelayCodec(c.Original)
		if ok {
			got, err := DecodeRelayCodec(packed, len(c.Original))
			if err != nil || !bytes.Equal(got, c.Original) {
				t.Fatal(c.Name, err)
			}
		}
		word := "-"
		if ok {
			word = hex.EncodeToString(packed)
		}
		if strings.HasPrefix(c.Name, "npc_codec_fixture/") {
			benchmarkFixtures[c.Name] = map[string]string{"native": hex.EncodeToString(c.Original), "packed": word}
		}
		fmt.Fprintf(&input, "%x %s\n", c.Original, word)
		s := reports[c.Name]
		if s == nil {
			s = &totals{WithOverhead: map[int]int{}}
			reports[c.Name] = s
		}
		s.Packets++
		s.OriginalBytes += len(c.Original)
		s.ExactRestored++
		if ok {
			s.PackedBytes += len(packed)
		} else {
			s.PackedBytes += len(c.Original)
			s.Fallbacks++
		}
		for _, extra := range []int{24, 32, 40, 48} {
			chosen := len(c.Original)
			if ok && len(packed)+extra < chosen {
				chosen = len(packed) + extra
			}
			s.WithOverhead[extra] += chosen
		}
	}
	goElapsed := time.Since(started)
	command := exec.Command(executable)
	command.Stdin = &input
	var output, diagnostic bytes.Buffer
	command.Stdout = &output
	command.Stderr = &diagnostic
	started = time.Now()
	if err := command.Run(); err != nil {
		t.Fatalf("native: %v\n%s", err, diagnostic.String())
	}
	nativeElapsed := time.Since(started)
	scanner := bufio.NewScanner(&output)
	index := 0
	for scanner.Scan() {
		if index >= len(cases) {
			t.Fatal("extra native result")
		}
		line := scanner.Text()
		c := cases[index]
		index++
		if line == "-" {
			if _, ok := EncodeRelayCodec(c.Original); ok {
				t.Fatal("native fallback disagreement")
			}
			continue
		}
		packed, err := hex.DecodeString(line)
		if err != nil {
			t.Fatal(err)
		}
		got, err := DecodeRelayCodec(packed, len(c.Original))
		if err != nil || !bytes.Equal(got, c.Original) {
			t.Fatal("C++ to Go mismatch", c.Name, err)
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	if index != len(cases) || index == 0 {
		t.Fatal("native result count mismatch")
	}
	if dir := os.Getenv("QQT_RELAY_CODEC_OUTPUT"); dir != "" {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		report := map[string]any{"cases": len(cases), "totals": reports, "benchmark_fixtures": benchmarkFixtures, "go_codec_and_fixture_wall_seconds": goElapsed.Seconds(), "native_codec_and_rejection_wall_seconds": nativeElapsed.Seconds(), "native_diagnostic": diagnostic.String(), "cross_output_sha256": fmt.Sprintf("%x", sha256.Sum256(output.Bytes())), "scope": "codec only; NPC ciphertext frozen but enclosing header generated by production Encode for this test; no transport negotiation/socket delivery; timing includes comparisons and fixtures"}
		encoded, err := json.MarshalIndent(report, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(dir, "cross-language.json"), encoded, 0600); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("Go/C++ both directions exact: %d fixtures; %s", index, strings.TrimSpace(diagnostic.String()))
}

func FuzzRelayCodecDecode(f *testing.F) {
	f.Add([]byte{0, 7, 128, 1}, uint16(40))
	for _, plain := range [][]byte{{0, 77, 0xff, 0xff, 0, 1, 0x81}, bytes.Repeat([]byte{0}, 990)} {
		native := relayCodecFixture(f, plain, 1)
		packed, ok := EncodeRelayCodec(native)
		if !ok {
			f.Fatal("fuzz seed failed to encode")
		}
		f.Add(packed, uint16(len(native)))
	}
	f.Fuzz(func(t *testing.T, data []byte, length uint16) {
		got, err := DecodeRelayCodec(data, int(length))
		if err == nil {
			if len(got) != int(length) || len(got) > RelayCodecMaxSize {
				t.Fatal("length contract")
			}
			if _, err = DecodeLegacyUDPControlPacket(got); err != nil {
				t.Fatal(err)
			}
			if binary.BigEndian.Uint16(got[13:15]) != 2 {
				t.Fatal("not Type-2")
			}
		}
	})
}

// This vector exercises codec + authenticated wire; it is separate from the
// transport-only vector whose opaque payload intentionally is not LZ data.
func TestRelayCodecAuthenticatedWireVectors(t *testing.T) {
	out := os.Getenv("QQT_RELAY_VECTOR_OUT")
	if out == "" {
		t.Skip("set QQT_RELAY_VECTOR_OUT and QQT_RELAY_CODEC_NPC")
	}
	var native []byte
	for _, c := range relayCodecExternalCases(t) {
		if c.Name == "npc_codec_fixture/npc_count_16" {
			native = c.Original
			break
		}
	}
	if len(native) == 0 {
		t.Fatal("missing frozen npc_count_16 fixture")
	}
	encoded, ok := EncodeRelayCodec(native)
	if !ok {
		t.Fatal("NPC16 codec did not select")
	}
	p, key := relayCompressionFixture()
	hello, err := SealRelayCompressionControl(p, key)
	if err != nil {
		t.Fatal(err)
	}
	ackContext := p
	ackContext.Kind = RelayCompressionAck
	// Reproducible test challenge, distinct from Hello's client data nonce.
	for i := range ackContext.Nonce {
		ackContext.Nonce[i] = byte(0xc0 + i)
	}
	ack, err := SealRelayCompressionControl(ackContext, key)
	if err != nil {
		t.Fatal(err)
	}
	confirmContext := ackContext
	confirmContext.Kind = RelayCompressionConfirm
	confirm, err := SealRelayCompressionControl(confirmContext, key)
	if err != nil {
		t.Fatal(err)
	}
	openedConfirm, err := OpenRelayCompressionControl(confirm, key)
	if err != nil || openedConfirm != confirmContext || openedConfirm.Nonce == p.Nonce {
		t.Fatal("challenge/confirm binding failed", err)
	}
	data, selected, err := SealRelayCompressedData(p, key, encoded, len(native))
	if err != nil || !selected {
		t.Fatal("authenticated data not selected", err)
	}
	if _, _, err := OpenRelayCompressedData(ackContext, key, data); err == nil {
		t.Fatal("server challenge accepted as data context")
	}
	opened, length, err := OpenRelayCompressedData(p, key, data)
	if err != nil {
		t.Fatal(err)
	}
	restored, err := DecodeRelayCodec(opened, length)
	if err != nil || !bytes.Equal(restored, native) {
		t.Fatal("wire/codec exact restoration failed", err)
	}
	vector := map[string]any{"key": hex.EncodeToString(key), "hello": hex.EncodeToString(hello), "ack": hex.EncodeToString(ack), "confirm": hex.EncodeToString(confirm), "data": hex.EncodeToString(data), "encoded": hex.EncodeToString(encoded), "raw": hex.EncodeToString(native), "original_length": len(native), "encoded_length": len(encoded), "wire_length": len(data), "scope": "frozen NPC16 ciphertext with production-generated enclosing native header; Hello client data nonce distinct from fixed test server challenge in ACK/Confirm; complete authenticated codec fixture, not a socket test"}
	if err = os.MkdirAll(out, 0700); err != nil {
		t.Fatal(err)
	}
	content, err := json.MarshalIndent(vector, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(out, "go-codec-wire-vectors.json"), content, 0600); err != nil {
		t.Fatal(err)
	}
}
