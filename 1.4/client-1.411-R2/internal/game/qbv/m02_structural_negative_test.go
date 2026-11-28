package qbv_test

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"io"
	"testing"

	"qqtang/internal/game/qbv"
)

// Supplement the already executed native-vector, corpus and sink-fault tests
// with corrupt persisted counts/lengths/tails. This test does not authorize
// malformed or unknown-schema inputs for original-engine playback.
func TestM02CorruptSerializedCountsLengthsAndTail(t *testing.T) {
	r := qbv.Recording{
		Version: 1, Header: qbv.HeaderWords{PlayerCount: 1},
		Bootstrap: make([]qbv.BootstrapRecord, 3),
		Events: []qbv.Event{
			{TimeMS: 7, Schema: 0xffff, Data: []byte{1}},
			{TimeMS: 8, Schema: 0xfffe, Data: []byte{2}},
		},
	}
	var good bytes.Buffer
	if err := qbv.Encode(&good, r); err != nil {
		t.Fatal(err)
	}
	z, err := zlib.NewReader(bytes.NewReader(good.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(z)
	if err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	if len(body) != 94 {
		t.Fatalf("unexpected fixture size %d", len(body))
	}
	for _, tc := range []struct {
		name string
		edit func([]byte) []byte
	}{
		{"event-count-larger-than-body", func(b []byte) []byte { binary.LittleEndian.PutUint32(b[48:52], 3); return b }},
		{"event-count-zero-with-tail", func(b []byte) []byte { binary.LittleEndian.PutUint32(b[48:52], 0); return b }},
		{"event-count-over-native", func(b []byte) []byte { binary.LittleEndian.PutUint32(b[48:52], 120001); return b }},
		{"event-length-over-remaining", func(b []byte) []byte { binary.LittleEndian.PutUint16(b[58:60], 800); return b }},
		{"bootstrap-u32-length-overflow", func(b []byte) []byte { binary.LittleEndian.PutUint32(b[24:28], ^uint32(0)); return b }},
		{"second-time-descends", func(b []byte) []byte { binary.LittleEndian.PutUint32(b[73:77], 6); return b }},
		{"missing-last-opaque-byte", func(b []byte) []byte { return b[:len(b)-1] }},
		{"unexpected-decompressed-tail", func(b []byte) []byte { return append(b, 0) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bad := tc.edit(append([]byte(nil), body...))
			var compressed bytes.Buffer
			w := zlib.NewWriter(&compressed)
			if _, err := w.Write(bad); err != nil {
				t.Fatal(err)
			}
			if err := w.Close(); err != nil {
				t.Fatal(err)
			}
			if _, err := qbv.Decode(bytes.NewReader(compressed.Bytes())); err == nil {
				t.Fatal("corrupt persisted body accepted")
			}
		})
	}
}
