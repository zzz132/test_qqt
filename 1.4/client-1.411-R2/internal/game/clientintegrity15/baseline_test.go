package clientintegrity15

import (
	"crypto/sha256"
	"debug/pe"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
)

func originalReadings(t *testing.T) ([]ModuleIdentity, []Observation) {
	t.Helper()
	b := Baseline()
	var modules []ModuleIdentity
	for _, m := range b.Modules {
		modules = append(modules, ModuleIdentity{m.ID, m.SHA256, m.Timestamp, m.ImageSize})
	}
	var readings []Observation
	for _, p := range b.Points {
		value, err := hex.DecodeString(p.Expected)
		if err != nil || len(value) != 1 {
			t.Fatal("malformed real point baseline")
		}
		readings = append(readings, Observation{p.ID, value[0], true})
	}
	return modules, readings
}

func TestRequestedSingleByteScopeIsExactlyFifteenUniquePoints(t *testing.T) {
	want := []uint32{0x6113a5, 0x5b7e25, 0x5b7e4e, 0x610c45, 0x5ad1c0, 0x60c1aa, 0x5bc949, 0x8071bc, 0x5a3cb0, 0x42ed61, 0x5aa0e5, 0x60468f, 0x5cccf6, 0x610cdf}
	b := Baseline()
	if len(b.Points) != 15 || len(b.Modules) != 2 {
		t.Fatal("incorrect module/point scope")
	}
	seen := map[uint64]bool{}
	for i, p := range b.Points {
		key := uint64(p.Module)<<32 | uint64(p.RVA)
		if seen[key] || p.Width != 1 || p.ID != uint8(i+1) {
			t.Fatal("widened or duplicate monitoring point", p)
		}
		seen[key] = true
		if i < 14 && (p.Module != 1 || p.RVA+b.Modules[0].PreferredBase != want[i]) {
			t.Fatal("client point moved", p)
		}
		if i == 14 && (p.Module != 2 || p.RVA != 0xaa6e) {
			t.Fatal("DLL offset was mistaken for a Client.exe VA")
		}
	}
}

func TestExactPointBytesMatchBothActualApprovedPEs(t *testing.T) {
	root := os.Getenv("QQT_TEST_CLIENT_ROOT")
	if root == "" {
		t.Skip("explicit actual approved resource directory required")
	}
	for _, module := range Baseline().Modules {
		path := filepath.Join(root, module.Name)
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(raw)
		if hex.EncodeToString(sum[:]) != module.SHA256 {
			t.Fatal("unreviewed module input", module.Name)
		}
		file, err := pe.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		header, ok := file.OptionalHeader.(*pe.OptionalHeader32)
		if !ok || header.ImageBase != module.PreferredBase || header.SizeOfImage != module.ImageSize || file.TimeDateStamp != module.Timestamp {
			t.Fatal("module layout/version identity changed", module.Name)
		}
		for _, p := range Baseline().Points {
			if p.Module != module.ID {
				continue
			}
			found := false
			for _, section := range file.Sections {
				if p.RVA < section.VirtualAddress || p.RVA-section.VirtualAddress >= section.Size {
					continue
				}
				at := section.Offset + p.RVA - section.VirtualAddress
				if uint64(at) >= uint64(len(raw)) || hex.EncodeToString(raw[at:at+1]) != p.Expected {
					t.Fatal("point byte differs from exact actual PE", p.ID)
				}
				found = true
			}
			if !found {
				t.Fatal("point not backed by the approved file", p.ID)
			}
		}
	}
}

func TestASLRNormalizesOnlyRequestedRVAAndRejectsAddressOverflow(t *testing.T) {
	for _, p := range Baseline().Points {
		module := Baseline().Modules[p.Module-1]
		for _, base := range []uint64{0x400000, 0x19000000, 0x50000000} {
			address, err := RuntimeAddress(p, module, base)
			if err != nil || uint64(address) != base+uint64(p.RVA) {
				t.Fatal("ASLR changed comparison scope", p, err)
			}
		}
		for _, base := range []uint64{0, 0xffffffff, 1 << 32} {
			if _, err := RuntimeAddress(p, module, base); err == nil {
				t.Fatal("out-of-module read allowed", base)
			}
		}
	}
}

func TestOnlySupportedOnlineReadableConfirmedBytesCanBeModificationEvidence(t *testing.T) {
	modules, readings := originalReadings(t)
	for i := 0; i < PointCount; i++ {
		altered := append([]Observation(nil), readings...)
		altered[i].Actual ^= 1
		result, err := Evaluate(true, ManifestSHA256(), modules, altered)
		if err != nil {
			t.Fatal(err)
		}
		for j, entry := range result {
			want := Unchanged
			if j == i {
				want = ConfirmedByteChange
			}
			if !Baseline().Points[j].PunitiveBaselineVerified {
				want = UnverifiedData
			}
			if entry.Verdict != want {
				t.Fatal("changed byte affected a different point", i, j, entry)
			}
		}
		altered[i].Readable = false
		result, _ = Evaluate(true, ManifestSHA256(), modules, altered)
		if result[i].Verdict != Unreadable {
			t.Fatal("unread bytes became proof")
		}
		result, _ = Evaluate(false, ManifestSHA256(), modules, altered)
		for _, entry := range result {
			if entry.Verdict != Offline {
				t.Fatal("offline replay/unbound reading entered online evidence")
			}
		}
	}
}

func TestWritablePointStaysUnverifiedEvenWhenItsByteMatchesDiskZero(t *testing.T) {
	modules, readings := originalReadings(t)
	for _, value := range []byte{0, 1, 255} {
		readings[7].Actual = value
		result, err := Evaluate(true, ManifestSHA256(), modules, readings)
		if err != nil || result[7].Verdict != UnverifiedData {
			t.Fatal("matching file zero must not imply a runtime invariant", result, err)
		}
	}
}

func TestUnknownVersionAndInvalidSampleCannotAccuseAccount(t *testing.T) {
	modules, readings := originalReadings(t)
	readings[0].Actual ^= 1
	for _, change := range []func([]ModuleIdentity){
		func(m []ModuleIdentity) { m[0].SHA256 = "unknown" },
		func(m []ModuleIdentity) { m[1].Timestamp++ },
		func(m []ModuleIdentity) { m[0].ImageSize++ },
		func(m []ModuleIdentity) { m[1] = m[0] },
	} {
		altered := append([]ModuleIdentity(nil), modules...)
		change(altered)
		result, err := Evaluate(true, ManifestSHA256(), altered, readings)
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range result {
			if entry.Verdict != UnsupportedVersion {
				t.Fatal("unknown version was mistaken for modification")
			}
		}
	}
	if _, err := Evaluate(true, ManifestSHA256(), modules, readings[:14]); err == nil {
		t.Fatal("missing point accepted")
	}
	readings[14].PointID = 1
	if _, err := Evaluate(true, ManifestSHA256(), modules, readings); err == nil {
		t.Fatal("duplicate point accepted")
	}
}
