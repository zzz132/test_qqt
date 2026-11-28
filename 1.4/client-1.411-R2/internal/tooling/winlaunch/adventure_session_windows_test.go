package winlaunch

import (
	"bytes"
	"encoding/binary"
	"testing"

	"qqtang/internal/accountauth"
)

func TestAdventureSessionPrivateMaterial(t *testing.T) {
	key := bytes.Repeat([]byte{0x27}, 32)
	material, err := adventureSessionMaterial(1000001, key)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(material)
	identity, err := accountauth.AdventureSessionID(key)
	if err != nil {
		t.Fatal(err)
	}
	if len(material) != 56 || binary.LittleEndian.Uint32(material[:4]) != 0x31415351 || binary.LittleEndian.Uint32(material[4:8]) != 1000001 || !bytes.Equal(material[8:40], key) || !bytes.Equal(material[40:], identity[:]) {
		t.Fatal("native session bridge layout or key-derived identity changed")
	}
	material[8] ^= 1
	if key[0] != 0x27 {
		t.Fatal("local bridge must own its key copy")
	}
	for _, size := range []int{0, 31, 33} {
		if _, err := adventureSessionMaterial(1000001, make([]byte, size)); err == nil {
			t.Fatal("invalid key accepted")
		}
	}
	if _, err := adventureSessionMaterial(0, key); err == nil {
		t.Fatal("empty account accepted")
	}
}
