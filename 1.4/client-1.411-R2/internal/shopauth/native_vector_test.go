package shopauth

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"testing"
	"time"
)

func TestNativeFramerInteroperabilityVector(t *testing.T) {
	// Produced by the separately compiled x86 frame_native_test.cpp using the
	// production BCrypt implementation and the rel32 cdecl thunk.
	const native = "000f42410001e24000000001000000020000035051534831010203000000000000000000000000000000000000000001000000006b06878e0000035e3040d1f4463a05a750196562be244bc0d5e128d5b79b2bf4eae9f9b9950f06ab"
	wire, err := hex.DecodeString(native)
	if err != nil {
		t.Fatal(err)
	}
	payload, p, yes, err := Split(wire)
	if err != nil || !yes {
		t.Fatalf("native proof parse: %v", err)
	}
	master := bytes.Repeat([]byte{0x31}, 32)
	key, _ := DeriveKey(master)
	defer clear(key)
	inner := make([]byte, 14)
	binary.BigEndian.PutUint16(inner, 0x35e)
	binary.BigEndian.PutUint16(inner[2:], 0x1122)
	binary.BigEndian.PutUint32(inner[4:], 0x33445566)
	inner[9] = 1
	binary.BigEndian.PutUint16(inner[10:], 0xffff)
	binary.BigEndian.PutUint16(inner[12:], 1)
	if err = Verify(key, p, 1000001, 0x35e, 1, payload, time.Unix(1795590000, 0), inner); err != nil {
		t.Fatal(err)
	}
	sealed, err := Seal(master, p.Identity, p.Counter, p.Expires, 1000001, 0x35e, 1, p.Schema, payload, inner)
	if err != nil || !bytes.Equal(sealed, wire) {
		t.Fatalf("Go/native bytes differ: %v", err)
	}
	for index := range inner {
		copyHeader := append([]byte(nil), inner...)
		copyHeader[index] ^= 1
		if Verify(key, p, 1000001, 0x35e, 1, payload, time.Unix(1795590000, 0), copyHeader) == nil {
			t.Fatalf("native inner routing byte %d was not authenticated", index)
		}
	}
}
