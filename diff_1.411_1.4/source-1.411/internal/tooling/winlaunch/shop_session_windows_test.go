package winlaunch

import (
	"bytes"
	"encoding/binary"
	"qqtang/internal/accountauth"
	"testing"
)

func TestShopMaterialLayout(t *testing.T) {
	key := bytes.Repeat([]byte{0x37}, 32)
	m, err := shopSessionMaterial(42, key, 1700000000)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(m)
	other, err := shopSessionMaterial(42, key, 1700000000)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(other)
	if bytes.Equal(m[64:], other[64:]) {
		t.Fatal("transaction ticket reused")
	}
	finish := shopFinishMaterial(m, true)
	if len(finish) != 32 || binary.LittleEndian.Uint32(finish) != 0x31534651 || binary.LittleEndian.Uint32(finish[4:]) != 1 || !bytes.Equal(finish[8:24], m[40:56]) || !bytes.Equal(finish[24:], m[64:72]) {
		t.Fatal("finish ABI mismatch")
	}
	id, _ := accountauth.AdventureSessionID(key)
	if len(m) != 72 || binary.LittleEndian.Uint32(m) != 0x31534851 || binary.LittleEndian.Uint32(m[4:]) != 42 || !bytes.Equal(m[8:40], key) || !bytes.Equal(m[40:56], id[:]) || binary.LittleEndian.Uint64(m[56:64]) != 1700000000 || binary.LittleEndian.Uint64(m[64:]) == 0 {
		t.Fatal("invalid material layout")
	}
	clear(m)
	if !bytes.Equal(key, bytes.Repeat([]byte{0x37}, 32)) {
		t.Fatal("material aliases key")
	}
}
func TestShopMaterialRejectsInvalidMetadata(t *testing.T) {
	for _, c := range []struct {
		u  uint32
		k  []byte
		ts int64
	}{{0, make([]byte, 32), 1}, {1, make([]byte, 31), 1}, {1, make([]byte, 32), 0}, {1, make([]byte, 32), -1}} {
		if m, e := shopSessionMaterial(c.u, c.k, c.ts); e == nil || m != nil {
			t.Fatal("invalid material accepted")
		}
	}
}
