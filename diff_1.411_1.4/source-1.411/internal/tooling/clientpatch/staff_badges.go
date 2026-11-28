package clientpatch

import (
	"bytes"
	"debug/pe"
	"encoding/binary"
	"fmt"
	"os"
)

// Rich-text display tokens only: never an account's competitive score.
// The callbacks resolve these to independent DIMG badges, including in PVE.
const staffBadgeSection = ".qqtrole"
const staffBadgeTitleOffset = uint32(0x20)
const staffBadgeBugleOffset = uint32(0x180)
const staffBadgeSelectorOffset = uint32(0x280)
const staffBadgeFormatsOffset = uint32(0x300)
const staffBadgeLiteralsOffset = uint32(0x3a0)

// The captain reuses the same one-token prefix as every other staff role, so a
// captain identity that also carries its default 巡查 bit paints exactly one
// badge. Its layout shares the existing format/literal tables: formats 0..5
// occupy 0x300..0x3bf, literals 1..5 occupy 0x3c0..0x45f, and the numbered-name
// format moves from 0x440 to 0x460 (literal 5 now owns 0x440).
const (
	staffBadgeCaptainOffset       = uint32(0x480)
	staffBadgeNumberedFormatOld   = uint32(0x440)
	staffBadgeNumberedFormatNew   = uint32(0x460)
	staffBadgeCaptainIdentity     = uint32(0x100000)
	staffBadgeCaptainToken        = uint32(1700000105)
	staffBadgeCaptainColor        = uint32(0x00B45CFF)
	staffBadgeCaptainColorSiteRVA = uint32(0x1f8e9) // native 巡查 branch: mov ecx,0x20000
	staffBadgeColorGuardRVA       = uint32(0x1f8d8) // admin/patrol dispatch context
	staffBadgeColorGuardAfterRVA  = uint32(0x1f8ee)
)

// staffBadgeHooks are the native entry points owned by the badge section. The
// captain colour hook shares the section and keeps the native colour chain
// for every non-captain identity.
var staffBadgeHooks = []staffBadgeHook{
	{rva: 0x1f94b, original: []byte{0x55, 0x8b, 0xec, 0x8b, 0x4d, 0x14}, target: staffBadgeTitleOffset},
	{rva: 0x8ab4, original: []byte{0xf7, 0x81, 0xc8, 0x01, 0, 0, 6, 0, 7, 0, 0x75, 0x1d}, target: staffBadgeBugleOffset},
	{rva: staffBadgeCaptainColorSiteRVA, original: []byte{0xb9, 0x00, 0x00, 0x02, 0x00}, target: staffBadgeCaptainOffset},
}

type staffBadgeHook struct {
	rva      uint32
	original []byte
	target   uint32
}

// The unchanged retail selector bytes around the 巡查 branch. They prove the
// hook sits in the same-version colour chain before any byte is written. The
// hooked instruction itself is excluded so the guard also holds after install.
var staffBadgeColorGuard = []byte{
	0x8b, 0x44, 0x24, 0x04, 0xba, 0x00, 0x00, 0x04, 0x00, 0x85, 0xc2, 0x74, 0x04, 0x8b, 0xc2, 0xeb, 0x25,
}
var staffBadgeColorGuardAfter = []byte{
	0x85, 0xc1, 0x74, 0x04, 0x8b, 0xc1, 0xeb, 0x18,
}

func badgeDword(b *x86Builder, op []byte, value uint32) {
	b.emit(op...)
	var v [4]byte
	binary.LittleEndian.PutUint32(v[:], value)
	b.emit(v[:]...)
}
func badgeBase(b *x86Builder, reg byte) {
	b.emit(0xe8, 0, 0, 0, 0)
	at := b.base + uint32(len(b.code))
	b.emit(0x58 + reg)
	badgeDword(b, []byte{0x81, 0xe8 + reg}, at) // sub reg, return RVA -> loaded base
}

// buildStaffBadgeCaptainColorCave replaces the native "mov ecx,0x20000" in
// the colour selector after the native administrator test. A captain who
// also holds a patrol or streamer title still has a purple nickname.
func buildStaffBadgeCaptainColorCave(rva uint32) []byte {
	b := newX86Builder(rva + staffBadgeCaptainOffset)
	badgeDword(b, []byte{0xf7, 0xc0}, staffBadgeCaptainIdentity)
	b.short(0x75, "captain")
	b.emit(0xb9, 0x00, 0x00, 0x02, 0x00) // mov ecx,0x20000, as the native branch
	b.near(0xe9, 0x0001f8ee)             // resume "test ecx,eax"
	b.mark("captain")
	badgeDword(b, []byte{0xb8}, staffBadgeCaptainColor)
	b.emit(0xc3)
	return b.finish()
}

func buildStaffBadgePayload(rva uint32, captain bool) []byte {
	out := make([]byte, 0x500)
	copy(out, []byte("QQT-STAFF-BADGES-1\x00"))
	numberedFormat := staffBadgeNumberedFormatOld
	roleCount := uint32(4)
	if captain {
		numberedFormat = staffBadgeNumberedFormatNew
		roleCount = 5
	}
	// Full native title ABI. Preserve callee registers and use separate cleanup
	// for ordinary numbered names; the older title ladder shared an unsafe tail.
	b := newX86Builder(rva + staffBadgeTitleOffset)
	b.emit(0x55, 0x8b, 0xec, 0x53)
	badgeBase(b, 3) // ebx = loaded module base
	b.emit(0x8b, 0x4d, 0x14, 0x85, 0xc9)
	b.short(0x75, "hasname")
	b.emit(0x5b, 0x5d, 0xc3)
	b.mark("hasname")
	b.emit(0x83, 0x7d, 0x18, 0)
	b.short(0x75, "hasoutput")
	b.emit(0x5b, 0x5d, 0xc3)
	b.mark("hasoutput")
	b.emit(0x83, 0x7d, 0x1c, 1)
	b.short(0x76, "validmode")
	b.emit(0x5b, 0x5d, 0xc3)
	b.mark("validmode")
	b.emit(0x83, 0x7d, 0x1c, 1)
	b.short(0x75, "standard")
	b.emit(0x8b, 0x4d, 0x0c, 0xc1, 0xe9, 8, 0x83, 0xe1, 3)
	// League mode uses 0x100/0x200 for admin/referee, not the section role bits.
	b.emit(0x33, 0xd2, 0xf6, 0xc1, 1)
	b.short(0x74, "league_referee")
	b.emit(0xb2, 1)
	b.short(0xeb, "selected")
	b.mark("league_referee")
	b.emit(0xf6, 0xc1, 2)
	b.short(0x74, "selected")
	b.emit(0xb2, 4)
	b.short(0xeb, "selected")
	b.mark("standard")
	b.emit(0x8b, 0x4d, 0x0c)
	b.near(0xe8, rva+staffBadgeSelectorOffset)
	b.mark("selected")
	b.emit(0x85, 0xd2)
	b.short(0x74, "ordinary")
	b.emit(0xc1, 0xe2, 5)
	badgeDword(b, []byte{0x8d, 0x84, 0x13}, rva+staffBadgeFormatsOffset)
	b.emit(0xff, 0x75, 0x14, 0x50, 0xff, 0x75, 0x18)
	badgeDword(b, []byte{0xff, 0x93}, wsprintfAIATSlotRVA)
	b.emit(0x83, 0xc4, 12)
	b.short(0xeb, "done")
	b.mark("ordinary")
	b.emit(0xff, 0x75, 0x14, 0x8b, 0x45, 8)
	// Retail league permission uses bits 0x100/0x200.
	b.emit(0x83, 0x7d, 0x1c, 1)
	b.short(0x75, "standardviewer")
	badgeDword(b, []byte{0xa9}, 0x300)
	b.short(0x75, "numbered")
	b.short(0xeb, "plain")
	b.mark("standardviewer")
	badgeDword(b, []byte{0xa9}, 0x70006)
	b.short(0x75, "numbered")
	b.mark("plain")
	badgeDword(b, []byte{0x8d, 0x83}, rva+staffBadgeFormatsOffset)
	b.emit(0x50, 0xff, 0x75, 0x18)
	badgeDword(b, []byte{0xff, 0x93}, wsprintfAIATSlotRVA)
	b.emit(0x83, 0xc4, 12)
	b.short(0xeb, "done")
	b.mark("numbered")
	b.emit(0xff, 0x75, 0x10)
	badgeDword(b, []byte{0x8d, 0x83}, rva+numberedFormat)
	b.emit(0x50, 0xff, 0x75, 0x18)
	badgeDword(b, []byte{0xff, 0x93}, wsprintfAIATSlotRVA)
	b.emit(0x83, 0xc4, 16)
	b.mark("done")
	b.emit(0x5b, 0x5d, 0xc3)
	code := b.finish()
	if len(code) > int(staffBadgeBugleOffset-staffBadgeTitleOffset) {
		panic("staff title payload overlap")
	}
	copy(out[staffBadgeTitleOffset:], code)

	b = newX86Builder(rva + staffBadgeBugleOffset)
	// Original gate supplies ecx=sender object; its identity is authenticated by
	// the existing session, not copied from user-entered message text.
	b.emit(0x8b, 0x89, 0xc8, 1, 0, 0)
	b.near(0xe8, rva+staffBadgeSelectorOffset)
	b.emit(0x85, 0xd2)
	b.short(0x74, "ordinary")
	b.emit(0xc1, 0xe2, 5)
	badgeBase(b, 1)
	badgeDword(b, []byte{0x8d, 0x8c, 0x11}, rva+staffBadgeLiteralsOffset)
	b.emit(0x57, 0x8d, 0x85, 0xd8, 0xfe, 0xff, 0xff, 0x51, 0x50)
	badgeBase(b, 2)
	badgeDword(b, []byte{0xff, 0x92}, wsprintfAIATSlotRVA)
	b.near(0xe9, 0x8af0) // native formatter owns name and 24-byte cleanup
	b.mark("ordinary")
	b.emit(0x8b, 0x45, 0xf0, 0x8d, 0xbd, 0xec, 0xfe, 0xff, 0xff)
	b.near(0xe9, 0x8ac9)
	copy(out[staffBadgeBugleOffset:], b.finish())

	b = newX86Builder(rva + staffBadgeSelectorOffset)
	b.emit(0x33, 0xd2)
	// Keep retail priority: admin, then captain (its default 巡查 bit must not
	// paint a second badge), patrol, referee, streamer, and the legacy 0x2/0x4
	// role bits.
	roles := []struct {
		mask  uint32
		index byte
	}{{0x40000, 1}, {0x20000, 2}, {0x10000, 4}, {0x80000, 3}, {6, 2}}
	if captain {
		roles = []struct {
			mask  uint32
			index byte
		}{{0x40000, 1}, {staffBadgeCaptainIdentity, 5}, {0x20000, 2}, {0x10000, 4}, {0x80000, 3}, {6, 2}}
	}
	for i, role := range roles {
		badgeDword(b, []byte{0xf7, 0xc1}, role.mask)
		label := fmt.Sprintf("next%d", i)
		b.short(0x74, label)
		b.emit(0xb2, role.index, 0xc3)
		b.mark(label)
	}
	b.emit(0xc3)
	copy(out[staffBadgeSelectorOffset:], b.finish())
	if captain {
		cave := buildStaffBadgeCaptainColorCave(rva)
		if len(cave) > int(0x500-staffBadgeCaptainOffset) {
			panic("staff captain colour payload overlap")
		}
		copy(out[staffBadgeCaptainOffset:], cave)
	}
	copy(out[staffBadgeFormatsOffset:], []byte("%s\x00"))
	copy(out[numberedFormat:], []byte("[%u]%s\x00"))
	for i := uint32(1); i <= roleCount; i++ {
		tag := fmt.Sprintf("/<level=%d>", 1700000100+i)
		copy(out[staffBadgeFormatsOffset+i*32:], []byte(tag+"%s\x00"))
		copy(out[staffBadgeLiteralsOffset+i*32:], []byte(tag+"\x00"))
	}
	return out
}

// Transform on an in-memory copy, preserving overlays, old title strings and
// all unrelated patches. Unknown hook bytes or a foreign section are rejected.
func staffBadgeBytes(data []byte, check bool) ([]byte, bool, error) {
	image, err := pe.NewFile(bytes.NewReader(data))
	if err != nil {
		return nil, false, err
	}
	defer image.Close()
	opt, ok := image.OptionalHeader.(*pe.OptionalHeader32)
	if !ok || opt.ImageBase != 0x10000000 {
		return nil, false, fmt.Errorf("staff badges require retail PE32 QQTSection")
	}
	if opt.SectionAlignment == 0 || opt.FileAlignment == 0 {
		return nil, false, fmt.Errorf("invalid staff badge PE alignment")
	}
	var rva, raw uint32
	var section *pe.Section
	end := uint32(0)
	for _, s := range image.Sections {
		if e := s.VirtualAddress + maxUint32(s.VirtualSize, s.Size); e > end {
			end = e
		}
		if s.Name == staffBadgeSection {
			if section != nil {
				return nil, false, fmt.Errorf("duplicate staff badge section")
			}
			section = s
		}
	}
	if section != nil {
		rva = section.VirtualAddress
		raw = section.Offset
	} else {
		rva = alignUint32(end, opt.SectionAlignment)
		raw = alignUint32(uint32(len(data)), opt.FileAlignment)
	}
	payload := buildStaffBadgePayload(rva, true)
	legacyPayload := buildStaffBadgePayload(rva, false)
	present := section != nil
	legacySection := false
	if present {
		if section.Characteristics != 0x60000020 || section.Size < uint32(len(payload)) || section.VirtualSize != uint32(len(payload)) ||
			rva%opt.SectionAlignment != 0 || uint64(rva)+uint64(len(payload)) > uint64(opt.SizeOfImage) ||
			uint64(raw)+uint64(len(payload)) > uint64(len(data)) {
			return nil, false, fmt.Errorf("staff badge section header differs from owned layout")
		}
		switch current := data[raw : raw+uint32(len(payload))]; {
		case bytes.Equal(current, payload):
		case bytes.Equal(current, legacyPayload):
			// The released four-role section is the one accepted pre-image; a
			// single changed byte is still rejected before any write.
			legacySection = true
		default:
			return nil, false, fmt.Errorf("staff badge section differs from owned payload")
		}
	}
	guardAt, err := peRVAFileOffset(image, "QQTSection", staffBadgeColorGuardRVA, uint32(len(staffBadgeColorGuard)))
	if err != nil {
		return nil, false, err
	}
	if !bytes.Equal(data[guardAt:guardAt+uint32(len(staffBadgeColorGuard))], staffBadgeColorGuard) {
		return nil, false, fmt.Errorf("staff badge colour selector signature mismatch at 0x%X", staffBadgeColorGuardRVA)
	}
	guardAfterAt, err := peRVAFileOffset(image, "QQTSection", staffBadgeColorGuardAfterRVA, uint32(len(staffBadgeColorGuardAfter)))
	if err != nil {
		return nil, false, err
	}
	if !bytes.Equal(data[guardAfterAt:guardAfterAt+uint32(len(staffBadgeColorGuardAfter))], staffBadgeColorGuardAfter) {
		return nil, false, fmt.Errorf("staff badge colour continuation signature mismatch at 0x%X", staffBadgeColorGuardAfterRVA)
	}
	offsets := make([]uint32, len(staffBadgeHooks))
	patches := make([][]byte, len(offsets))
	installed := make([]bool, len(offsets))
	for i, h := range staffBadgeHooks {
		at, e := peRVAFileOffset(image, "QQTSection", h.rva, uint32(len(h.original)))
		if e != nil {
			return nil, false, e
		}
		offsets[i] = at
		patch := relativeJump(h.rva, rva+h.target, len(h.original))
		patches[i] = patch
		current := data[at : at+uint32(len(h.original))]
		switch {
		case bytes.Equal(current, patch):
			installed[i] = true
		case bytes.Equal(current, h.original):
		default:
			return nil, false, fmt.Errorf("staff badge hook 0x%X mismatch", h.rva)
		}
	}
	if !present {
		for i, isInstalled := range installed {
			if isInstalled {
				return nil, false, fmt.Errorf("staff badge hook 0x%X is installed without the owned section", staffBadgeHooks[i].rva)
			}
		}
		if check {
			return nil, false, fmt.Errorf("staff badge patch missing")
		}
	} else {
		allInstalled := !legacySection
		for _, isInstalled := range installed {
			allInstalled = allInstalled && isInstalled
		}
		if allInstalled {
			return data, true, nil
		}
		if check {
			return nil, false, fmt.Errorf("staff badge patch is outdated or incomplete")
		}
		out := append([]byte{}, data...)
		if legacySection {
			copy(out[raw:raw+uint32(len(payload))], payload)
		}
		for i, at := range offsets {
			if !installed[i] {
				copy(out[at:], patches[i])
			}
		}
		return out, false, nil
	}
	peAt := binary.LittleEndian.Uint32(data[0x3c:0x40])
	opAt := peAt + 24
	table := opAt + uint32(image.FileHeader.SizeOfOptionalHeader)
	hdr := table + uint32(len(image.Sections))*40
	if hdr+40 > opt.SizeOfHeaders || hdr+40 > uint32(len(data)) || !allZero(data[hdr:hdr+40]) {
		return nil, false, fmt.Errorf("no empty staff badge section header")
	}
	out := append([]byte{}, data...)
	size := alignUint32(uint32(len(payload)), opt.FileAlignment)
	out = append(out, make([]byte, int(raw+size)-len(out))...)
	copy(out[raw:], payload)
	header := out[hdr : hdr+40]
	copy(header, []byte(staffBadgeSection))
	binary.LittleEndian.PutUint32(header[8:12], uint32(len(payload)))
	binary.LittleEndian.PutUint32(header[12:16], rva)
	binary.LittleEndian.PutUint32(header[16:20], size)
	binary.LittleEndian.PutUint32(header[20:24], raw)
	binary.LittleEndian.PutUint32(header[36:40], 0x60000020)
	binary.LittleEndian.PutUint16(out[peAt+6:peAt+8], image.FileHeader.NumberOfSections+1)
	binary.LittleEndian.PutUint32(out[opAt+56:opAt+60], alignUint32(rva+uint32(len(payload)), opt.SectionAlignment))
	binary.LittleEndian.PutUint32(out[opAt+64:opAt+68], 0)
	binary.LittleEndian.PutUint32(out[opAt+4:opAt+8], opt.SizeOfCode+size)
	for i, at := range offsets {
		copy(out[at:], patches[i])
	}
	return out, false, nil
}

// Legacy preparation runs on a temporary copy: signature failures never leave
// a half-upgraded user's DLL. The historical strings remain as rollback input.
func PatchStaticStaffTitleFormat(path string) (StaffTitleFormatPatchResult, error) {
	var result StaffTitleFormatPatchResult
	before, err := os.ReadFile(path)
	if err != nil {
		return result, err
	}
	if _, _, err = staffBadgeBytes(before, false); err != nil {
		return result, err
	}
	temp, err := os.CreateTemp("", "qqt-staff-badges-*.dll")
	if err != nil {
		return result, err
	}
	tmp := temp.Name()
	defer os.Remove(tmp)
	if _, err = temp.Write(before); err != nil {
		temp.Close()
		return result, err
	}
	if err = temp.Close(); err != nil {
		return result, err
	}
	result, err = patchLegacyStaticStaffTitleFormat(tmp)
	if err != nil {
		return result, err
	}
	prepared, err := os.ReadFile(tmp)
	if err != nil {
		return result, err
	}
	after, _, err := staffBadgeBytes(prepared, false)
	if err != nil {
		return result, err
	}
	result.Path = path
	result.BeforeSHA256 = sha256Hex(before)
	result.AfterSHA256 = sha256Hex(after)
	result.AlreadyPatched = bytes.Equal(before, after)
	staffBadgeReport(&result, after)
	if !result.AlreadyPatched {
		err = os.WriteFile(path, after, 0755)
	}
	return result, err
}
func CheckStaticStaffTitleFormat(path string) (StaffTitleFormatPatchResult, error) {
	result, err := checkLegacyStaticStaffTitleFormat(path)
	if err != nil {
		return result, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return result, err
	}
	_, _, err = staffBadgeBytes(data, true)
	if err == nil {
		staffBadgeReport(&result, data)
	}
	return result, err
}

func staffBadgeReport(result *StaffTitleFormatPatchResult, data []byte) {
	result.Behavior = "Staff display uses image badges and existing identity colors; no textual staff titles. 防挂大队长 (identity 0x100000) uses the independent 警灯 badge and #B45CFF name colour, while 网管 reports its pink line and 巡查/主播/裁判/新手 colours keep their existing priority. A captain that also carries the default 巡查 bit still emits one badge token. Ordinary viewers hide UIN; existing staff visibility retains UIN for ordinary speakers. Lobby, room and bugle paths use reserved display-only tokens."
	result.BadgeDisplayTokens = []uint32{1700000101, 1700000102, 1700000103, 1700000104, staffBadgeCaptainToken}
	image, err := pe.NewFile(bytes.NewReader(data))
	if err != nil {
		return
	}
	defer image.Close()
	for _, s := range image.Sections {
		if s.Name == staffBadgeSection {
			result.BadgeSectionRVA = fmt.Sprintf("0x%X", s.VirtualAddress)
		}
	}
	for _, h := range staffBadgeHooks {
		at, err := peRVAFileOffset(image, "QQTSection", h.rva, uint32(len(h.original)))
		if err != nil {
			continue
		}
		result.Sites = append(result.Sites, StaffTitleFormatPatchSiteResult{HookRVA: fmt.Sprintf("0x%X", h.rva), OriginalBytes: fmt.Sprintf("%x", h.original), PatchedBytes: fmt.Sprintf("%x", data[at:at+uint32(len(h.original))]), Patched: true})
	}
}
