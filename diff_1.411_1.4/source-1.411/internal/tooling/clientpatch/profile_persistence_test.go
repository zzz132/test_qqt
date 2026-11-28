package clientpatch

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func TestProfilePersistencePayloadFitsReservedCave(t *testing.T) {
	payload := buildProfilePersistencePayload()
	if len(payload) != int(profileCaveSize) {
		t.Fatalf("payload size = 0x%X, want 0x%X", len(payload), profileCaveSize)
	}
	if !bytes.Equal(payload[:len(profileMagic)], profileMagic) {
		t.Fatalf("payload magic = %X, want %X", payload[:len(profileMagic)], profileMagic)
	}
	if allZero(payload[profileEntryStubOffset:]) {
		t.Fatal("profile persistence payload has no executable stubs")
	}
}

func TestProfilePatchSitesTargetReservedStubs(t *testing.T) {
	wants := map[uint32]uint32{
		profileSerializerEntryHook: profileCaveRVA + profileEntryStubOffset,
		profileDestructorCallHook:  profileCaveRVA + profileDestructorStubOffset,
		profileIntegerSetterExit:   profileCaveRVA + profileIntegerSetterStubOffset,
		profileStringSetterExit:    profileCaveRVA + profileStringSetterStubOffset,
		profileBufferSetterExit:    profileCaveRVA + profileBufferSetterStubOffset,
		profileBuffer2SetterExit:   profileCaveRVA + profileBuffer2SetterStubOffset,
		profileDelete1Call:         profileCaveRVA + profileDeleteStubOffset,
		profileStringFreeCall:      profileCaveRVA + profileStringFreeStubOffset,
		profileDelete2Call:         profileCaveRVA + profileDeleteStubOffset,
		profileDelete3Call:         profileCaveRVA + profileDeleteStubOffset,
		profileDelete4Call:         profileCaveRVA + profileDeleteStubOffset,
		profileClearIntegerCall:    profileCaveRVA + profileClearIntegerStubOffset,
		profileClearStringCall:     profileCaveRVA + profileClearStringStubOffset,
		profileClearBufferCall:     profileCaveRVA + profileClearBufferStubOffset,
		profileClearBuffer2Call:    profileCaveRVA + profileClearBuffer2StubOffset,
		profileFinalizeCall:        profileCaveRVA + profileFinalizeStubOffset,
	}
	sites := buildProfilePatchSites()
	if len(sites) != len(wants) {
		t.Fatalf("patch site count = %d, want %d", len(sites), len(wants))
	}
	for _, site := range sites {
		if len(site.patched) < 5 || (site.patched[0] != 0xE8 && site.patched[0] != 0xE9) {
			t.Fatalf("%s patch is not a near call/jump: %X", site.name, site.patched)
		}
		displacement := int32(binary.LittleEndian.Uint32(site.patched[1:5]))
		got := uint32(int64(site.rva+5) + int64(displacement))
		if got != wants[site.rva] {
			t.Fatalf("%s target = 0x%X, want 0x%X", site.name, got, wants[site.rva])
		}
	}
}

func TestProfileFlushModeIsStackLocalAndSettersRequestIt(t *testing.T) {
	payload := buildProfilePersistencePayload()
	entry := payload[profileEntryStubOffset:profileDestructorStubOffset]
	marker := make([]byte, 4)
	binary.LittleEndian.PutUint32(marker, profileFlushMarker)
	if !bytes.Contains(entry, append([]byte{0x81, 0x7D, 0x08}, marker...)) ||
		!bytes.Contains(entry, []byte{0x88, 0x45, profileModeDisplacement}) {
		t.Fatalf("serializer entry does not derive its stack-local mode from its argument: %X", entry)
	}
	for _, offset := range []uint32{
		profileIntegerSetterStubOffset,
		profileStringSetterStubOffset,
		profileBufferSetterStubOffset,
		profileBuffer2SetterStubOffset,
	} {
		stub := payload[offset : offset+0x40]
		if !bytes.Contains(stub, append([]byte{0x68}, marker...)) {
			t.Fatalf("setter stub at +0x%X does not push flush marker: %X", offset, stub)
		}
	}
	destructor := payload[profileDestructorStubOffset:profileDeleteStubOffset]
	if !bytes.Contains(destructor, []byte{0x6A, 0x00}) {
		t.Fatalf("manager destructor does not request destructive mode: %X", destructor)
	}
}

func TestProfileConditionalCleanupReturnsOnlyInFlushMode(t *testing.T) {
	payload := buildProfilePersistencePayload()
	for _, offset := range []uint32{
		profileDeleteStubOffset,
		profileStringFreeStubOffset,
		profileClearIntegerStubOffset,
		profileClearStringStubOffset,
		profileClearBufferStubOffset,
		profileClearBuffer2StubOffset,
	} {
		stub := payload[offset : offset+0x20]
		if !bytes.HasPrefix(stub, []byte{0x80, 0x7D, profileModeDisplacement, 0x00, 0x74}) || !bytes.Contains(stub, []byte{0xC3, 0xE9}) {
			t.Fatalf("conditional cleanup stub at +0x%X is malformed: %X", offset, stub)
		}
	}
}

// A synthetic PE contains only the documented hook signatures; no original
// executable, account configuration or third-party client asset is embedded.
func profilePersistenceFixture(t *testing.T, version int) (string, []byte) {
	t.Helper()
	const rawOffset, textRVA, rawSize = uint32(0x200), uint32(0x1000), uint32(0x6B000)
	data := make([]byte, rawOffset+rawSize)
	copy(data, "MZ")
	binary.LittleEndian.PutUint32(data[0x3C:], 0x80)
	copy(data[0x80:], "PE\x00\x00")
	binary.LittleEndian.PutUint16(data[0x84:], 0x14C)
	binary.LittleEndian.PutUint16(data[0x86:], 1)
	binary.LittleEndian.PutUint16(data[0x94:], 0xE0)
	binary.LittleEndian.PutUint16(data[0x98:], 0x10B)
	binary.LittleEndian.PutUint32(data[0x98+28:], profileImageBase)
	binary.LittleEndian.PutUint32(data[0x98+32:], 0x1000)
	binary.LittleEndian.PutUint32(data[0x98+36:], 0x200)
	binary.LittleEndian.PutUint32(data[0x98+56:], 0x70000)
	binary.LittleEndian.PutUint32(data[0x98+60:], rawOffset)
	binary.LittleEndian.PutUint32(data[0x98+92:], 16)
	copy(data[0x178:], ".text")
	binary.LittleEndian.PutUint32(data[0x180:], profileCaveRVA-textRVA)
	binary.LittleEndian.PutUint32(data[0x184:], textRVA)
	binary.LittleEndian.PutUint32(data[0x188:], rawSize)
	binary.LittleEndian.PutUint32(data[0x18C:], rawOffset)
	binary.LittleEndian.PutUint32(data[0x19C:], 0x60000020)
	for _, site := range buildProfilePatchSites() {
		code := site.original
		if version != 0 {
			code = site.patched
		}
		copy(data[rawOffset+site.rva-textRVA:], code)
	}
	if version == 1 {
		copy(data[rawOffset+profileCaveRVA-textRVA:], buildProfilePersistencePayloadVersion([]byte("QQTPRF01"), 0xD8))
	} else if version == 2 {
		copy(data[rawOffset+profileCaveRVA-textRVA:], buildProfilePersistencePayload())
		binary.LittleEndian.PutUint32(data[0x180:], profileCaveRVA+profileCaveSize-textRVA)
	}
	path := filepath.Join(t.TempDir(), "QQTModules.dll")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path, data
}

func TestProfilePersistenceAppliesAndUpgradesCompleteVersions(t *testing.T) {
	for version, name := range []string{"original", "legacy_v1", "current_v2"} {
		t.Run(name, func(t *testing.T) {
			path, before := profilePersistenceFixture(t, version)
			result, err := PatchStaticProfilePersistence(path)
			if err != nil || result.AlreadyPatched != (version == 2) {
				t.Fatalf("apply version %d = %+v, %v", version, result, err)
			}
			if _, err := CheckStaticProfilePersistence(path); err != nil {
				t.Fatal(err)
			}
			checked, err := os.ReadFile(path)
			if err != nil || (version < 2 && bytes.Equal(before, checked)) {
				t.Fatalf("version %d was not upgraded: %v", version, err)
			}
			repeated, err := PatchStaticProfilePersistence(path)
			after, readErr := os.ReadFile(path)
			if err != nil || readErr != nil || !repeated.AlreadyPatched || !bytes.Equal(checked, after) {
				t.Fatalf("repeated patch changed bytes: %+v, %v, %v", repeated, err, readErr)
			}
		})
	}
}

func TestProfilePersistenceRejectsDamagedAndPartialLegacyWithoutWriting(t *testing.T) {
	for _, damage := range []string{"cave", "hook", "partial"} {
		t.Run(damage, func(t *testing.T) {
			path, data := profilePersistenceFixture(t, 1)
			switch damage {
			case "cave":
				data[0x200+profileCaveRVA-0x1000+20] = 1
			case "hook":
				data[0x200+profileBufferSetterExit-0x1000] = 0xCC
			case "partial":
				copy(data[0x200+profileBufferSetterExit-0x1000:], profileBufferSetterExitOriginal)
			}
			if err := os.WriteFile(path, data, 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := PatchStaticProfilePersistence(path); err == nil {
				t.Fatal("damaged legacy patch was accepted")
			}
			after, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(data, after) {
				t.Fatalf("rejection changed the DLL: %v", err)
			}
		})
	}
}
