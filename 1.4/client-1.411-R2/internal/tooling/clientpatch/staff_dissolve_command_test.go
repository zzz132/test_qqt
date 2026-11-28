package clientpatch

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

// A minimal x86 PE exercises real file inspection and migration. The native
// control-flow regression separately runs the retail DLL under Unicorn.
func staffCommandFixture(legacy bool) []byte {
	const raw, rva, size = 0x200, 0x1000, 0x26000
	b := make([]byte, raw+size)
	copy(b, "MZ")
	binary.LittleEndian.PutUint32(b[0x3c:], 0x40)
	copy(b[0x40:], "PE\x00\x00")
	binary.LittleEndian.PutUint16(b[0x44:], 0x14c)
	binary.LittleEndian.PutUint16(b[0x46:], 1)
	copy(b[0x58:], ".text")
	binary.LittleEndian.PutUint32(b[0x60:], size)
	binary.LittleEndian.PutUint32(b[0x64:], rva)
	binary.LittleEndian.PutUint32(b[0x68:], size)
	binary.LittleEndian.PutUint32(b[0x6c:], raw)
	binary.LittleEndian.PutUint32(b[0x7c:], 0x60000020)
	for _, site := range staffDissolveCommandSites {
		value := site.original
		if legacy {
			value = site.patched
			if len(site.legacy) != 0 {
				value = site.legacy
			}
		}
		copy(b[raw+site.rva-rva:], value)
	}
	return b
}

func TestStaffDissolveCommandMigratesOriginalAndReleasedPatch(t *testing.T) {
	var expected []byte
	for _, legacy := range []bool{false, true} {
		path := filepath.Join(t.TempDir(), "QQTSection.dll")
		if err := os.WriteFile(path, staffCommandFixture(legacy), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := CheckStaticStaffDissolveCommand(path); err == nil {
			t.Fatal("unsafe/unpatched DLL accepted by check")
		}
		first, err := PatchStaticStaffDissolveCommand(path)
		if err != nil || first.AlreadyPatched || first.BeforeSHA256 == first.AfterSHA256 {
			t.Fatalf("migration legacy=%t: %+v, %v", legacy, first, err)
		}
		if _, err := CheckStaticStaffDissolveCommand(path); err != nil {
			t.Fatal(err)
		}
		second, err := PatchStaticStaffDissolveCommand(path)
		if err != nil || !second.AlreadyPatched || second.BeforeSHA256 != first.AfterSHA256 || second.AfterSHA256 != first.AfterSHA256 {
			t.Fatalf("idempotency legacy=%t: %+v, %v", legacy, second, err)
		}
		actual, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if expected != nil && !bytes.Equal(expected, actual) {
			t.Fatal("original and released forms did not converge")
		}
		expected = actual
	}
}

func TestStaffDissolveCommandRejectsUnknownBytesWithoutPartialWrite(t *testing.T) {
	b := staffCommandFixture(false)
	b[0x200+0x24e6b-0x1000] ^= 1
	path := filepath.Join(t.TempDir(), "QQTSection.dll")
	if err := os.WriteFile(path, b, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := PatchStaticStaffDissolveCommand(path); err == nil {
		t.Fatal("unexpected adjacent instruction accepted")
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(b, after) {
		t.Fatal("failed inspection partially patched file", err)
	}
}
