package clientpatch

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
)

func staffRoomEntryFixture() []byte {
	const raw, rva, size = 0x200, 0x1000, 0xA000
	b := make([]byte, raw+size)
	copy(b, "MZ")
	binary.LittleEndian.PutUint32(b[0x3c:], 0x80)
	copy(b[0x80:], "PE\x00\x00")
	binary.LittleEndian.PutUint16(b[0x84:], 0x14c)
	binary.LittleEndian.PutUint16(b[0x86:], 1)
	binary.LittleEndian.PutUint16(b[0x94:], 224)
	op := 0x98
	binary.LittleEndian.PutUint16(b[op:], 0x10b)
	binary.LittleEndian.PutUint32(b[op+28:], 0x10000000)
	binary.LittleEndian.PutUint32(b[op+32:], 0x1000)
	binary.LittleEndian.PutUint32(b[op+36:], 0x200)
	binary.LittleEndian.PutUint32(b[op+56:], 0xB000)
	binary.LittleEndian.PutUint32(b[op+60:], raw)
	binary.LittleEndian.PutUint32(b[op+92:], 16)
	h := op + 224
	copy(b[h:], ".text")
	binary.LittleEndian.PutUint32(b[h+8:], size)
	binary.LittleEndian.PutUint32(b[h+12:], rva)
	binary.LittleEndian.PutUint32(b[h+16:], size)
	binary.LittleEndian.PutUint32(b[h+20:], raw)
	binary.LittleEndian.PutUint32(b[h+36:], 0x60000020)
	copy(b[raw+staffRoomEntryHookRVA-rva:], staffRoomEntryOriginal)
	for _, g := range staffRoomEntryGuards {
		code, _ := hex.DecodeString(g.hex)
		copy(b[raw+g.rva-rva:], code)
	}
	return append(b, []byte("KEEP-UNRELATED-PATCHES-AND-OVERLAY")...)
}

func TestStaffRoomEntryUpgradeRepeatAndPreserveOtherBytes(t *testing.T) {
	before := staffRoomEntryFixture()
	path := filepath.Join(t.TempDir(), "QQTSection.dll")
	if err := os.WriteFile(path, before, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := CheckStaticStaffRoomEntry(path); err == nil {
		t.Fatal("original announcement accepted by check")
	}
	first, err := PatchStaticStaffRoomEntry(path)
	if err != nil || first.AlreadyPatched || first.BeforeSHA256 == first.AfterSHA256 {
		t.Fatalf("upgrade: %+v %v", first, err)
	}
	after, err := os.ReadFile(path)
	if err != nil || len(after) != len(before) {
		t.Fatal("size/overlay changed", err)
	}
	const at = 0x200 + staffRoomEntryHookRVA - 0x1000
	if !bytes.Equal(after[:at], before[:at]) || !bytes.Equal(after[at+16:], before[at+16:]) {
		t.Fatal("changed bytes outside staff entry dispatch")
	}
	if _, err := CheckStaticStaffRoomEntry(path); err != nil {
		t.Fatal(err)
	}
	second, err := PatchStaticStaffRoomEntry(path)
	if err != nil || !second.AlreadyPatched || second.AfterSHA256 != first.AfterSHA256 {
		t.Fatalf("repeat: %+v %v", second, err)
	}
}

func TestStaffRoomEntryRejectUnknownWithoutWriting(t *testing.T) {
	for _, at := range []uint32{staffRoomEntryHookRVA, 0xA895, 0xA8DB, 0xA915, 0xA96C} {
		t.Run(hex.EncodeToString([]byte{byte(at >> 8), byte(at)}), func(t *testing.T) {
			before := staffRoomEntryFixture()
			before[0x200+at-0x1000] ^= 1
			path := filepath.Join(t.TempDir(), "QQTSection.dll")
			if err := os.WriteFile(path, before, 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := PatchStaticStaffRoomEntry(path); err == nil {
				t.Fatal("unknown dispatch/continuation accepted")
			}
			after, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(before, after) {
				t.Fatal("failed inspection changed file", err)
			}
		})
	}
}
