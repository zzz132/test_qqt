package clientpatch

import (
	"bytes"
	"debug/pe"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func staffBadgeFixture(legacy bool) []byte {
	b := make([]byte, 0x55000)
	copy(b, "MZ")
	binary.LittleEndian.PutUint32(b[0x3c:], 0x80)
	copy(b[0x80:], "PE\x00\x00")
	binary.LittleEndian.PutUint16(b[0x84:], 0x14c)
	binary.LittleEndian.PutUint16(b[0x86:], 2)
	binary.LittleEndian.PutUint16(b[0x94:], 224)
	op := 0x98
	binary.LittleEndian.PutUint16(b[op:], 0x10b)
	binary.LittleEndian.PutUint32(b[op+28:], 0x10000000)
	binary.LittleEndian.PutUint32(b[op+32:], 0x1000)
	binary.LittleEndian.PutUint32(b[op+36:], 0x200)
	binary.LittleEndian.PutUint32(b[op+56:], 0x55000)
	binary.LittleEndian.PutUint32(b[op+60:], 0x1000)
	binary.LittleEndian.PutUint32(b[op+92:], 16)
	hdr := op + 224
	for i, s := range []struct {
		name             string
		rva, size, flags uint32
	}{{".text", 0x1000, 0x53000, 0x60000020}, {".reloc", 0x54000, 0x1000, 0x42000040}} {
		h := b[hdr+i*40 : hdr+(i+1)*40]
		copy(h, []byte(s.name))
		binary.LittleEndian.PutUint32(h[8:], s.size)
		binary.LittleEndian.PutUint32(h[12:], s.rva)
		binary.LittleEndian.PutUint32(h[16:], s.size)
		binary.LittleEndian.PutUint32(h[20:], s.rva)
		binary.LittleEndian.PutUint32(h[36:], s.flags)
	}
	for _, group := range [][]staffTitleFormatPatchSite{staffTitleFormatSites, staffTitleColorSites, staffChatSpeakerSites} {
		for _, site := range group {
			code := site.original
			if legacy && len(site.patched) > 0 {
				code = site.patched
			}
			copy(b[site.rva:], code)
		}
	}
	for _, hook := range staffBadgeHooks {
		copy(b[hook.rva:], hook.original)
	}
	copy(b[staffBadgeColorGuardRVA:], staffBadgeColorGuard)
	copy(b[staffBadgeColorGuardAfterRVA:], staffBadgeColorGuardAfter)
	if legacy {
		copy(b[staffRefereeTitleCaveRVA:], staffRefereeTitleCave)
		copy(b[staffPatrolTitleCaveRVA:], staffPatrolTitleCave)
		copy(b[staffStreamerTitleFormatRVA:], staffStreamerTitleString)
		copy(b[staffStreamerColorDispRVA:], staffStreamerColorDispatcherLegacy)
		copy(b[staffBugleTitleCaveRVA:], staffBugleTitleCave)
	}
	binary.LittleEndian.PutUint32(b[0x54000:], 0x1f000)
	binary.LittleEndian.PutUint32(b[0x54004:], 12)
	for i, rva := range []uint32{staffPatrolTitleHookRelocRVA, staffRefereeTitleHookRelocRVA} {
		entry := uint16(0x3000 | (rva & 0xfff))
		if legacy {
			entry &= 0xfff
		}
		binary.LittleEndian.PutUint16(b[0x54008+i*2:], entry)
	}
	return append(b, []byte("KEEP-ORIGINAL-OVERLAY")...)
}

func TestStaffBadgeUpgradeOriginalReleasedAndRepeat(t *testing.T) {
	var expected []byte
	for _, legacy := range []bool{false, true} {
		before := staffBadgeFixture(legacy)
		path := filepath.Join(t.TempDir(), "QQTSection.dll")
		os.WriteFile(path, before, 0600)
		if _, err := CheckStaticStaffTitleFormat(path); err == nil {
			t.Fatal("unpatched badges accepted")
		}
		first, err := PatchStaticStaffTitleFormat(path)
		if err != nil || first.AlreadyPatched {
			t.Fatalf("upgrade legacy=%v: %v", legacy, err)
		}
		after, _ := os.ReadFile(path)
		if !bytes.Equal(after[0x55000:len(before)], before[0x55000:]) {
			t.Fatal("overlay moved/changed")
		}
		if expected != nil && !bytes.Equal(expected, after) {
			t.Fatal("original and released patches did not converge")
		}
		expected = after
		if _, err = CheckStaticStaffTitleFormat(path); err != nil {
			t.Fatal(err)
		}
		repeat, err := PatchStaticStaffTitleFormat(path)
		if err != nil || !repeat.AlreadyPatched || repeat.AfterSHA256 != first.AfterSHA256 {
			t.Fatalf("repeat: %+v %v", repeat, err)
		}
	}
}

func TestStaffBadgeCaptainLayoutAndSingleSelection(t *testing.T) {
	payload := buildStaffBadgePayload(0x80000, true)
	if got := string(payload[staffBadgeFormatsOffset+5*32 : staffBadgeFormatsOffset+5*32+21]); got != "/<level=1700000105>%s" {
		t.Fatalf("captain format = %q", got)
	}
	if got := string(payload[staffBadgeLiteralsOffset+5*32 : staffBadgeLiteralsOffset+5*32+19]); got != "/<level=1700000105>" {
		t.Fatalf("captain literal = %q", got)
	}
	if got := string(payload[staffBadgeNumberedFormatNew : staffBadgeNumberedFormatNew+6]); got != "[%u]%s" {
		t.Fatalf("numbered format = %q", got)
	}
	// The captain test must precede the 巡查 test: its default identity also
	// carries 0x20000, and one token is the whole point.
	selector := payload[staffBadgeSelectorOffset:staffBadgeFormatsOffset]
	captain := bytes.Index(selector, []byte{0xf7, 0xc1, 0x00, 0x00, 0x10, 0x00})
	patrol := bytes.Index(selector, []byte{0xf7, 0xc1, 0x00, 0x00, 0x02, 0x00})
	if captain < 0 || patrol < 0 || captain > patrol {
		t.Fatalf("captain/patrol selector order: captain=%d patrol=%d", captain, patrol)
	}
	if len(selector) > int(staffBadgeFormatsOffset-staffBadgeSelectorOffset) {
		t.Fatal("selector overlaps formats")
	}
}

func TestStaffBadgeReleasedSectionUpgradesInPlace(t *testing.T) {
	stock := staffBadgeFixture(true)
	patched, present, err := staffBadgeBytes(stock, false)
	if err != nil || present {
		t.Fatalf("install: present=%v err=%v", present, err)
	}
	image, err := pe.NewFile(bytes.NewReader(patched))
	if err != nil {
		t.Fatal(err)
	}
	defer image.Close()
	var section *pe.Section
	for _, s := range image.Sections {
		if s.Name == staffBadgeSection {
			section = s
		}
	}
	if section == nil {
		t.Fatal("section missing")
	}
	// Recreate the exact released four-role pre-image: its payload and the
	// three hooks it shipped (the captain colour hook did not exist).
	legacy := append([]byte{}, patched...)
	copy(legacy[section.Offset:section.Offset+0x500], buildStaffBadgePayload(section.VirtualAddress, false))
	copy(legacy[staffBadgeCaptainColorSiteRVA:], staffBadgeHooks[2].original)
	if _, _, err = staffBadgeBytes(legacy, true); err == nil {
		t.Fatal("legacy section accepted as current")
	}
	upgraded, already, err := staffBadgeBytes(legacy, false)
	if err != nil || already {
		t.Fatalf("upgrade: already=%v err=%v", already, err)
	}
	want := buildStaffBadgePayload(section.VirtualAddress, true)
	if !bytes.Equal(upgraded[section.Offset:section.Offset+0x500], want) {
		t.Fatal("captain payload not written in place")
	}
	if !bytes.Equal(upgraded[staffBadgeCaptainColorSiteRVA:staffBadgeCaptainColorSiteRVA+5], relativeJump(staffBadgeCaptainColorSiteRVA, section.VirtualAddress+staffBadgeCaptainOffset, 5)) {
		t.Fatal("captain colour hook not installed")
	}
	again, already, err := staffBadgeBytes(upgraded, false)
	if err != nil || !already || !bytes.Equal(again, upgraded) {
		t.Fatalf("repeat: already=%v err=%v", already, err)
	}
	corrupt := append([]byte{}, legacy...)
	corrupt[section.Offset+0x10] ^= 1
	if _, _, err = staffBadgeBytes(corrupt, false); err == nil {
		t.Fatal("corrupt legacy payload accepted")
	}
	corrupt = append([]byte{}, legacy...)
	corrupt[staffBadgeColorGuardRVA] ^= 1
	if _, _, err = staffBadgeBytes(corrupt, false); err == nil {
		t.Fatal("unknown colour selector accepted")
	}
}

func TestStaffBadgeReleasedDLLPreimage(t *testing.T) {
	path := os.Getenv("QQT_STAFF_BADGE_FIXED_DLL")
	if path == "" {
		t.Skip("QQT_STAFF_BADGE_FIXED_DLL not set")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	image, err := pe.NewFile(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	defer image.Close()
	var section *pe.Section
	for _, s := range image.Sections {
		if s.Name == staffBadgeSection {
			section = s
		}
	}
	if section == nil {
		t.Fatal("fixed DLL has no released staff badge section")
	}
	want := buildStaffBadgePayload(section.VirtualAddress, false)
	if !bytes.Equal(data[section.Offset:section.Offset+0x500], want) {
		t.Fatal("fixed DLL payload is not the expected four-role pre-image")
	}
	if _, _, err = staffBadgeBytes(data, true); err == nil {
		t.Fatal("fixed DLL accepted as current")
	}
	upgraded, already, err := staffBadgeBytes(data, false)
	if err != nil || already {
		t.Fatalf("fixed DLL upgrade: already=%v err=%v", already, err)
	}
	if !bytes.Equal(upgraded[section.Offset:section.Offset+0x500], buildStaffBadgePayload(section.VirtualAddress, true)) {
		t.Fatal("fixed DLL payload was not upgraded")
	}
	if again, already, err := staffBadgeBytes(upgraded, false); err != nil || !already || !bytes.Equal(again, upgraded) {
		t.Fatalf("fixed DLL repeat: already=%v err=%v", already, err)
	}
}

func TestStaffBadgeRejectUnknownHooksAndPayloadWithoutMutation(t *testing.T) {
	for _, kind := range []string{"title", "bugle", "payload", "legacy-color"} {
		path := filepath.Join(t.TempDir(), "QQTSection.dll")
		raw := staffBadgeFixture(true)
		if kind == "payload" {
			var err error
			raw, _, err = staffBadgeBytes(raw, false)
			if err != nil {
				t.Fatal(err)
			}
			raw[len(raw)-0x200] ^= 1
		} else if kind == "legacy-color" {
			raw[staffStreamerColorDispRVA+5] ^= 1
		} else {
			hook := staffBadgeHooks[0]
			if kind == "bugle" {
				hook = staffBadgeHooks[1]
			}
			raw[hook.rva] ^= 1
		}
		os.WriteFile(path, raw, 0600)
		if _, err := PatchStaticStaffTitleFormat(path); err == nil {
			t.Fatalf("accepted unknown %s", kind)
		}
		after, _ := os.ReadFile(path)
		if !bytes.Equal(raw, after) {
			t.Fatalf("partially wrote %s", kind)
		}
	}
}
