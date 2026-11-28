package clientpatch

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
)

func settlementWalletFixture() []byte {
	const raw, rva, size = 0x200, 0x1000, 0x1A3000
	b := make([]byte, raw+size)
	copy(b, "MZ")
	binary.LittleEndian.PutUint32(b[0x3c:], 0x80)
	copy(b[0x80:], "PE\x00\x00")
	binary.LittleEndian.PutUint16(b[0x84:], 0x14c)
	binary.LittleEndian.PutUint16(b[0x86:], 1)
	binary.LittleEndian.PutUint16(b[0x94:], 224)
	op := 0x98
	binary.LittleEndian.PutUint16(b[op:], 0x10b)
	binary.LittleEndian.PutUint32(b[op+28:], 0x00400000)
	binary.LittleEndian.PutUint32(b[op+32:], 0x1000)
	binary.LittleEndian.PutUint32(b[op+36:], 0x200)
	binary.LittleEndian.PutUint32(b[op+56:], 0x1A4000)
	binary.LittleEndian.PutUint32(b[op+60:], raw)
	binary.LittleEndian.PutUint32(b[op+92:], 16)
	h := op + 224
	copy(b[h:], ".text")
	binary.LittleEndian.PutUint32(b[h+8:], size)
	binary.LittleEndian.PutUint32(b[h+12:], rva)
	binary.LittleEndian.PutUint32(b[h+16:], size)
	binary.LittleEndian.PutUint32(b[h+20:], raw)
	binary.LittleEndian.PutUint32(b[h+36:], 0x60000020)
	copy(b[raw+settlementWalletHookRVA-rva:], settlementWalletOriginal)
	for _, g := range settlementWalletGuards {
		code, _ := hex.DecodeString(g.hex)
		copy(b[raw+g.rva-rva:], code)
	}
	return append(b, []byte("KEEP-UNRELATED-PATCHES-AND-OVERLAY")...)
}

func TestSettlementWalletUpgradeRepeatAndPreserveOtherBytes(t *testing.T) {
	before := settlementWalletFixture()
	path := filepath.Join(t.TempDir(), "Client.exe")
	if err := os.WriteFile(path, before, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := CheckStaticSettlementWallet(path); err == nil {
		t.Fatal("original local wallet addition accepted by check")
	}
	first, err := PatchStaticSettlementWallet(path)
	if err != nil || first.AlreadyPatched || first.BeforeSHA256 == first.AfterSHA256 {
		t.Fatalf("upgrade: %+v %v", first, err)
	}
	after, err := os.ReadFile(path)
	if err != nil || len(after) != len(before) {
		t.Fatal("size/overlay changed", err)
	}
	const at = 0x200 + settlementWalletHookRVA - 0x1000
	if !bytes.Equal(after[:at], before[:at]) || !bytes.Equal(after[at+3:], before[at+3:]) {
		t.Fatal("changed bytes outside settlement wallet call")
	}
	if _, err := CheckStaticSettlementWallet(path); err != nil {
		t.Fatal(err)
	}
	second, err := PatchStaticSettlementWallet(path)
	if err != nil || !second.AlreadyPatched || second.AfterSHA256 != first.AfterSHA256 {
		t.Fatalf("repeat: %+v %v", second, err)
	}
}

func TestSettlementWalletRejectUnknownWithoutWriting(t *testing.T) {
	for _, at := range []uint32{settlementWalletHookRVA, 0x1A2D53, 0x1A2D6D, 0x1A2D8A, 0x1A2D9B} {
		t.Run(hex.EncodeToString([]byte{byte(at >> 8), byte(at)}), func(t *testing.T) {
			before := settlementWalletFixture()
			before[0x200+at-0x1000] ^= 1
			path := filepath.Join(t.TempDir(), "Client.exe")
			if err := os.WriteFile(path, before, 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := PatchStaticSettlementWallet(path); err == nil {
				t.Fatal("unknown dispatch/continuation accepted")
			}
			after, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(before, after) {
				t.Fatal("failed inspection changed file", err)
			}
		})
	}
}
