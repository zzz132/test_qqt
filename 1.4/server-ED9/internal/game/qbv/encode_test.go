package qbv

import (
	"bytes"
	"compress/zlib"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"qqtang/internal/protocol/game"
)

func nativeEncodingFixture() Recording {
	return Recording{
		Version: FormatVersion,
		Header:  HeaderWords{Opaque0: 0x11223344, LocalUIN: 1_000_001, Opaque2: 0xfffffffe, PlayerCount: 1},
		Bootstrap: []BootstrapRecord{
			{Schema: 0x0fa1, Data: []byte{0x10, 0x20}},
			{Schema: 0x0fbb, Data: []byte{0x30}},
			{Schema: 0x042a, Data: []byte{0x40, 0x50, 0x60}},
		},
		Events: []Event{
			{TimeMS: 0x01020304, Schema: 0xabcd, Data: []byte{0, 0xff, 0x80, 0x7f, 0x11, 0x22, 0x33, 0x44, 0x55}, Opaque: [3]uint32{0x10203040, 0x50607080, 0x90a0b0c0}},
			{TimeMS: 0x01020304, Schema: 0xface, Data: []byte{0x99}, Opaque: [3]uint32{7, 3, 0xffffffff}},
		},
	}
}

func TestEncodeMatchesIndependentNativeLayout(t *testing.T) {
	recording := nativeEncodingFixture()
	// Independent LE layout, including an unknown event and nonmonotonic
	// Sequence/GameTime/Flag. Only TimeMS orders records; equal times stay put.
	const wantHex = "76617171010000004433221141420f00feffffff01000000" +
		"02000000a10f0000102001000000bb0f000030030000002a040000405060" +
		"0200000004030201cdab090000ff807f11223344554030201080706050c0b0a090" +
		"04030201cefa0100990700000003000000ffffffff"
	want, err := hex.DecodeString(wantHex)
	if err != nil {
		t.Fatal(err)
	}
	var encoded bytes.Buffer
	if err := Encode(&encoded, recording); err != nil {
		t.Fatal(err)
	}
	stream, err := zlib.NewReader(bytes.NewReader(encoded.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	body, readErr := io.ReadAll(stream)
	closeErr := stream.Close()
	if readErr != nil || closeErr != nil || !bytes.Equal(body, want) {
		t.Fatalf("native layout differs: got %x want %x; read=%v close=%v", body, want, readErr, closeErr)
	}
	decoded, err := Decode(bytes.NewReader(encoded.Bytes()))
	if err != nil || !reflect.DeepEqual(decoded, recording) {
		t.Fatalf("exact fields/order changed: got %+v err=%v", decoded, err)
	}
}

func TestEventFromBattleMessageOwnsPayloadAndKeepsNativeFields(t *testing.T) {
	message := game.BattleMessageData{Time: 0x01020304, DataID: 0xabcd,
		Sequence: 0x10203040, Data: []byte{0, 0xff, 0x80}, GameTime: 0x50607080, Flag: 0x90a0b0c0}
	event, err := EventFromBattleMessage(message)
	if err != nil || event.TimeMS != message.Time || event.Schema != 0xabcd ||
		event.Opaque != [3]uint32{message.Sequence, message.GameTime, message.Flag} || !bytes.Equal(event.Data, message.Data) {
		t.Fatalf("wrong native field bridge: %+v %v", event, err)
	}
	message.Data[0] = 0x75
	if event.Data[0] != 0 {
		t.Fatal("journal event aliases transport scratch payload")
	}
	for _, invalid := range []game.BattleMessageData{
		{DataID: 0x10000}, {DataID: 0xffffffff}, {DataID: 0x0fa3, Data: make([]byte, 801)},
	} {
		if _, err := EventFromBattleMessage(invalid); err == nil {
			t.Fatalf("unsafe/truncated native event accepted: ID=%x length=%d", invalid.DataID, len(invalid.Data))
		}
	}
	if _, err := EventFromBattleMessage(game.BattleMessageData{DataID: 0xffff, Data: make([]byte, 800)}); err != nil {
		t.Fatal("native boundary rejected", err)
	}
}

func TestNativeLimitsRejectBeforeWriting(t *testing.T) {
	cases := []struct {
		name string
		edit func(*Recording)
	}{
		{"zero version", func(r *Recording) { r.Version = 0 }},
		{"future version", func(r *Recording) { r.Version++ }},
		{"zero players", func(r *Recording) { r.Header.PlayerCount = 0 }},
		{"too many players", func(r *Recording) { r.Header.PlayerCount = 9 }},
		{"missing bootstrap", func(r *Recording) { r.Bootstrap = r.Bootstrap[:2] }},
		{"extra bootstrap", func(r *Recording) { r.Bootstrap = append(r.Bootstrap, BootstrapRecord{}) }},
		{"bootstrap overflow", func(r *Recording) { r.Bootstrap[1].Data = make([]byte, 4097) }},
		{"zero events", func(r *Recording) { r.Events = nil }},
		{"event array overflow", func(r *Recording) { r.Events = make([]Event, MaxEvents+1) }},
		{"event payload overflow", func(r *Recording) { r.Events[1].Data = make([]byte, 801) }},
		{"backwards native clock", func(r *Recording) { r.Events[1].TimeMS-- }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := nativeEncodingFixture()
			tc.edit(&r)
			var output bytes.Buffer
			if err := ValidateNativeLimits(r); err == nil {
				t.Fatal("unsafe native limits accepted")
			}
			if err := Encode(&output, r); err == nil || output.Len() != 0 {
				t.Fatalf("invalid recording was written: error=%v bytes=%d", err, output.Len())
			}
		})
	}
}

func TestNativeLimitInclusiveBoundariesAndCurrentSizePolicy(t *testing.T) {
	r := nativeEncodingFixture()
	r.Header.PlayerCount = MaxPlayers
	r.Bootstrap = make([]BootstrapRecord, MaxPlayers+2)
	for i := range r.Bootstrap {
		r.Bootstrap[i].Data = make([]byte, 4096)
	}
	r.Events = make([]Event, MaxEvents)
	if err := ValidateNativeLimits(r); err != nil {
		t.Fatal("inclusive native capacities rejected", err)
	}
	// Exactly 4 MiB is the existing Go policy, not a newly asserted native
	// engine limit. Fill a structurally valid segment up to that exact budget.
	r = nativeEncodingFixture()
	r.Events = nil
	remaining := MaxDecodedSize - (28 + 3*8 + 6)
	for remaining >= 20 {
		size := min(800, remaining-20)
		r.Events = append(r.Events, Event{Data: make([]byte, size)})
		remaining -= 20 + size
	}
	if remaining != 0 {
		t.Fatalf("fixture does not reach exact policy boundary: %d", remaining)
	}
	if err := ValidateNativeLimits(r); err != nil {
		t.Fatal("exact policy boundary rejected", err)
	}
	var encoded bytes.Buffer
	if err := Encode(&encoded, r); err != nil {
		t.Fatal(err)
	}
	if _, err := Decode(bytes.NewReader(encoded.Bytes())); err != nil {
		t.Fatal("encoder emitted a file its paired decoder rejects", err)
	}
	r.Events = append(r.Events, Event{})
	var rejected bytes.Buffer
	if err := Encode(&rejected, r); err == nil || rejected.Len() != 0 {
		t.Fatalf("size policy bypassed: %v bytes=%d", err, rejected.Len())
	}
}

type faultRecordingWriter struct {
	left  int
	err   error
	short bool
}

func (w *faultRecordingWriter) Write(p []byte) (int, error) {
	if len(p) <= w.left {
		w.left -= len(p)
		return len(p), nil
	}
	n := max(w.left, 0)
	w.left = 0
	if w.short {
		return n, nil
	}
	return n, w.err
}

func TestEncodePropagatesHeaderBodyAndCloseWriteFailures(t *testing.T) {
	sentinel := errors.New("synthetic disk full")
	for _, left := range []int{0, 1, 2, 12} {
		for _, short := range []bool{false, true} {
			w := &faultRecordingWriter{left: left, err: sentinel, short: short}
			err := Encode(w, nativeEncodingFixture())
			want := sentinel
			if short {
				want = io.ErrShortWrite
			}
			if !errors.Is(err, want) {
				t.Fatalf("silent partial QBV: bytesUntilFault=%d short=%t error=%v", left, short, err)
			}
		}
	}
	if err := Encode(nil, nativeEncodingFixture()); err == nil {
		t.Fatal("nil writer accepted")
	}
}

func TestEncodeRetailTutorialCorpus(t *testing.T) {
	root := os.Getenv("QQT_QBV_TUTORIAL_ROOT")
	if root == "" {
		t.Skip("set QQT_QBV_TUTORIAL_ROOT to the existing read-only original tutorial directory")
	}
	for _, name := range []string{"Tutorial1.qbv", "Tutorial2.qbv", "Tutorial3.qbv"} {
		t.Run(name, func(t *testing.T) {
			original, err := os.ReadFile(filepath.Join(root, name))
			if err != nil {
				t.Fatal(err)
			}
			recording, err := Decode(bytes.NewReader(original))
			if err != nil {
				t.Fatal(err)
			}
			var candidate bytes.Buffer
			if err = Encode(&candidate, recording); err != nil {
				t.Fatal(err)
			}
			unpack := func(data []byte) []byte {
				t.Helper()
				r, err := zlib.NewReader(bytes.NewReader(data))
				if err != nil {
					t.Fatal(err)
				}
				body, err := io.ReadAll(r)
				closeErr := r.Close()
				if err != nil || closeErr != nil {
					t.Fatal(err, closeErr)
				}
				return body
			}
			if !bytes.Equal(unpack(original), unpack(candidate.Bytes())) {
				t.Fatal("original native body changed, including legacy bootstrap/opaque bytes")
			}
			again, err := Decode(bytes.NewReader(candidate.Bytes()))
			if err != nil || !reflect.DeepEqual(again, recording) {
				t.Fatal("retail recording fields changed", err)
			}
			// Modern result decoding can reject archived GAME_OVER. Encoding
			// must preserve that body rather than silently modernizing it.
			if _, err = ParseBootstrapGameOver(recording); err != nil && !strings.Contains(err.Error(), "GAME_OVER") {
				t.Fatal(err)
			}
			t.Logf("original decoded body %d bytes, players=%d events=%d; exact native body preserved", len(unpack(original)), recording.Header.PlayerCount, len(recording.Events))
		})
	}
}
