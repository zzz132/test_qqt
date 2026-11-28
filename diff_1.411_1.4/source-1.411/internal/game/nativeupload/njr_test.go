package nativeupload

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"hash/adler32"
	"testing"
)

// Independent Python struct.pack/zlib golden from the pinned A18 FileSink
// field order. This is synthetic bytes, not an execution of the native producer.
const syntheticNJRHex = "4e4a523101000000470000000000000000000000630000000000000017000000410600005100000003000000010000003412fffff003000009000000ffffffff020000000100000003000000ff0080d809f0db45000000010000000000000063000000000000001700000041060000510000000300000002000000a20f0000010000000000000002000000ffffffff0000000001000000511b06747744000000030000000000000063000000000000001700000041060000510000000400000002000000000000000000000000000000000000000000000000000000000000001c019e34"

func TestNJRExactRawFieldsAndRecorderEndNeverBecomeApply(t *testing.T) {
	raw, e := hex.DecodeString(syntheticNJRHex)
	if e != nil {
		t.Fatal(e)
	}
	var rows []Row
	var envelopes [][]byte
	scope := testScope()
	summary, e := ParseNJR(bytes.NewReader(raw), uint64(len(raw)), scope, func(row Row) error {
		copy := row
		copy.Body = append([]byte(nil), row.Body...)
		copy.Raw = append([]byte(nil), row.Raw...)
		rows = append(rows, copy)
		capture, e := row.SourceEvidence(scope, uint64(500+len(rows)))
		if e != nil {
			return e
		}
		if capture.Kind != "source-evidence" || capture.ApplyID != "" || capture.CaptureID != "" || capture.HasApplySequence || capture.ApplySequence != 0 || capture.CaptureClosed || len(capture.ApplyWitness) != 0 || len(capture.SourceEndWitness) != 0 || len(capture.ApplyEndWitness) != 0 {
			t.Fatal("archive ordinal/recorder end became native proof", capture)
		}
		if capture.Index == row.Ordinal || capture.Schema != row.Schema || !bytes.Equal(capture.SourceEnvelope, row.Raw) {
			t.Fatal("raw fields or receipt order rewritten")
		}
		envelopes = append(envelopes, append([]byte(nil), capture.SourceEnvelope...))
		return nil
	})
	if e != nil || summary.Rows != 3 || summary.RecorderEndRows != 1 || !summary.HasOrdinalGaps || summary.NativeDataComplete {
		t.Fatal(summary, e)
	}
	if len(rows) != 3 || rows[0].Schema != 0xffff1234 || rows[0].TimeMS != 1008 || rows[1].TimeMS != 1 || rows[0].Sequence != 9 || rows[1].Sequence != 0 || rows[0].GameTime != 0xffffffff || !rows[0].NativeRecorderAccepted || rows[1].NativeRecorderAccepted || !bytes.Equal(rows[0].Body, []byte{255, 0, 128}) {
		t.Fatal("native source order/DWORD/opaque bytes changed", rows)
	}
	if !bytes.Equal(bytes.Join(envelopes, nil), raw[8:]) {
		t.Fatal("exact original rows not recoverable")
	}
}

func TestNJRLengthScopeAndDamageRefusedBeforeBody(t *testing.T) {
	original, _ := hex.DecodeString(syntheticNJRHex)
	for _, change := range []func([]byte){
		func(b []byte) { binary.LittleEndian.PutUint32(b[8:12], ^uint32(0)) },
		func(b []byte) {
			binary.LittleEndian.PutUint32(b[8:12], 869)
			binary.LittleEndian.PutUint32(b[72:76], 801)
		},
		func(b []byte) { binary.LittleEndian.PutUint64(b[20:28], 100) },
	} {
		b := append([]byte(nil), original...)
		change(b)
		// Make enough trailing bytes available: refusal must come from policy,
		// not a short input accidentally preventing an oversized body read.
		b = append(b, bytes.Repeat([]byte{9}, 2000)...)
		r := &countedReader{r: bytes.NewReader(b)}
		if _, e := ParseNJR(r, uint64(len(b)), testScope(), func(Row) error { return nil }); e == nil || r.n > 76 {
			t.Fatal("invalid metadata reached body", r.n, e)
		}
	}
	bad := append([]byte(nil), original...)
	bad[78] ^= 1
	if _, e := ParseNJR(bytes.NewReader(bad), uint64(len(bad)), testScope(), func(Row) error { return nil }); !errors.Is(e, ErrProtocol) {
		t.Fatal("damaged native row accepted", e)
	}
	if _, e := ParseNJR(bytes.NewReader(original[:len(original)-1]), uint64(len(original)), testScope(), func(Row) error { return nil }); e == nil {
		t.Fatal("truncated accepted tail trusted")
	}
	wrong := testScope()
	wrong.NativeEpoch = wrong.StageEpoch
	if _, e := ParseNJR(bytes.NewReader(original), uint64(len(original)), wrong, func(Row) error { return nil }); !errors.Is(e, ErrScope) {
		t.Fatal("local native epoch guessed from server epoch", e)
	}
}

func TestNJRBodyLengthsCoverFrozenBootstrapRNGAndPetBounds(t *testing.T) {
	for _, tc := range []struct {
		kind  uint32
		n     int
		valid bool
	}{{1, 16, true}, {1, 15, false}, {2, 4096, true}, {2, 4097, false}, {3, 800, true}, {3, 801, false}, {4, 0, true}, {4, 1, false}, {5, 4, true}, {5, 3, false}, {6, 58, true}, {6, 57, false}} {
		// Explicit raw metadata variation around the frozen FileSink contract.
		body := make([]byte, tc.n)
		data := make([]byte, 64+len(body))
		scope := testScope()
		binary.LittleEndian.PutUint64(data[8:16], scope.NativeEpoch)
		binary.LittleEndian.PutUint32(data[16:20], scope.NativeGameID)
		binary.LittleEndian.PutUint32(data[20:24], scope.NativeMapID)
		binary.LittleEndian.PutUint32(data[24:28], scope.ItemSeed)
		binary.LittleEndian.PutUint32(data[28:32], tc.kind)
		binary.LittleEndian.PutUint32(data[60:64], uint32(len(body)))
		raw := append([]byte("NJR1\x01\x00\x00\x00"), make([]byte, 4)...)
		binary.LittleEndian.PutUint32(raw[8:12], uint32(len(data)+4))
		raw = append(raw, data...)
		var checksum [4]byte
		binary.LittleEndian.PutUint32(checksum[:], adler32.Checksum(data))
		raw = append(raw, checksum[:]...)
		_, e := ParseNJR(bytes.NewReader(raw), uint64(len(raw)), scope, func(Row) error { return nil })
		if (e == nil) != tc.valid {
			t.Fatalf("kind=%d size=%d valid=%v error=%v", tc.kind, tc.n, tc.valid, e)
		}
	}
}
