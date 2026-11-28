package clientpatch

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func staffTitleSiteByRVA(t *testing.T, rva uint32) staffTitleFormatPatchSite {
	t.Helper()
	for _, site := range staffTitleFormatSites {
		if site.rva == rva {
			return site
		}
	}
	t.Fatalf("staff title format site 0x%X is missing", rva)
	return staffTitleFormatPatchSite{}
}

// TestStaffTitleFormatSitesReusePlainFormats locks the chat title ladder
// surgery: both staff branches must drop their UIN push, the 网管 branch must
// repoint its wsprintfA format at the DLL's own unnumbered string, the shared
// stack cleanup must shrink from four arguments to three, and both 巡查 format
// pushes must be rerouted through the 裁判 cave.
func TestStaffTitleFormatSitesReusePlainFormats(t *testing.T) {
	dropUINNet := staffTitleSiteByRVA(t, 0x0001FA82)
	netFmt := staffTitleSiteByRVA(t, 0x0001FA85)
	dropUINPatrol := staffTitleSiteByRVA(t, 0x0001FA95)
	patrolFmt := staffTitleSiteByRVA(t, 0x0001FA9A)
	cleanup := staffTitleSiteByRVA(t, 0x0001FAAF)

	if len(staffTitleFormatSites) != 9 {
		t.Fatalf("site count = %d, want 9", len(staffTitleFormatSites))
	}

	// Both UIN pushes must be the same 3-byte push [ebp+0x10] and become NOPs.
	for _, site := range []staffTitleFormatPatchSite{dropUINNet, dropUINPatrol} {
		if !bytes.Equal(site.original, []byte{0xFF, 0x75, 0x10}) {
			t.Fatalf("site 0x%X: original % X, want push [ebp+0x10]", site.rva, site.original)
		}
		if !bytes.Equal(site.patched, []byte{0x90, 0x90, 0x90}) {
			t.Fatalf("site 0x%X: patched % X, want three NOPs", site.rva, site.patched)
		}
	}

	// The 网管 format push must repoint at the plain string while keeping the
	// push opcode and image-base bytes intact.
	if !bytes.Equal(netFmt.original, []byte{0x68, 0x6C, 0x13, 0x06, 0x10}) ||
		!bytes.Equal(netFmt.patched, []byte{0x68, 0x88, 0x13, 0x06, 0x10}) {
		t.Fatalf("net format site = % X -> % X, want push 0x1006136C -> push 0x10061388", netFmt.original, netFmt.patched)
	}

	// The 巡查 format push must become a jump into the 裁判 cave, and it must
	// still accept the first released form of the site (plain "[巡查]%s").
	if !bytes.Equal(patrolFmt.original, []byte{0x68, 0x38, 0x13, 0x06, 0x10}) {
		t.Fatalf("patrol format site original = % X, want push 0x10061338", patrolFmt.original)
	}
	if len(patrolFmt.legacy) != 1 || !bytes.Equal(patrolFmt.legacy[0], []byte{0x68, 0x48, 0x13, 0x06, 0x10}) {
		t.Fatalf("patrol format site legacy = % X, want the earlier push 0x10061348 form", patrolFmt.legacy)
	}
	assertStaffTitleJump(t, patrolFmt.patched, staffRefereeTitleHookRVA, staffRefereeTitleCaveRVA)

	// The sibling plain branch must jump into its own cave too.
	plainPatrolFmt := staffTitleSiteByRVA(t, 0x0001FA62)
	if !bytes.Equal(plainPatrolFmt.original, []byte{0x68, 0x48, 0x13, 0x06, 0x10}) {
		t.Fatalf("plain patrol format site original = % X, want push 0x10061348", plainPatrolFmt.original)
	}
	assertStaffTitleJump(t, plainPatrolFmt.patched, staffPatrolTitleHookRVA, staffPatrolTitleCaveRVA)

	// Both title-presence tests must widen "test ecx,0x30006" to 0x000B0006 so a
	// 主播 sender (bit 19) enters the title ladder alongside 裁判/巡查.
	for _, rva := range []uint32{staffTitleTestRVA, staffTitleTestNumRVA} {
		titleTest := staffTitleSiteByRVA(t, rva)
		if !bytes.Equal(titleTest.original, []byte{0xF7, 0xC1, 0x06, 0x00, 0x03, 0x00}) {
			t.Fatalf("title test site 0x%X original = % X, want test ecx,0x30006", rva, titleTest.original)
		}
		if !bytes.Equal(titleTest.patched, []byte{0xF7, 0xC1, 0x06, 0x00, 0x0B, 0x00}) {
			t.Fatalf("title test site 0x%X patched = % X, want test ecx,0x000B0006", rva, titleTest.patched)
		}
	}

	// The shared wsprintfA cleanup must pop exactly the three remaining args.
	if !bytes.Equal(cleanup.original, []byte{0x83, 0xC4, 0x10}) || !bytes.Equal(cleanup.patched, []byte{0x83, 0xC4, 0x0C}) {
		t.Fatalf("cleanup site = % X -> % X, want add esp,0x10 -> add esp,0x0C", cleanup.original, cleanup.patched)
	}

	// Site ordering must keep the RVA list sorted inside the ladder block.
	for i := 1; i < len(staffTitleFormatSites); i++ {
		if staffTitleFormatSites[i].rva <= staffTitleFormatSites[i-1].rva {
			t.Fatalf("site %d RVA 0x%X not greater than site %d RVA 0x%X", i, staffTitleFormatSites[i].rva, i-1, staffTitleFormatSites[i-1].rva)
		}
	}
}

// TestStaffChatSpeakerGateWidened locks the fix for the "orange name, no title"
// regression. Both chat-line renderers pick their titled branch with
// "test <sender identity>,0x70706" (0x1F672 lobby, 0x1FCD2 room). That mask
// covers 网管/巡查/裁判 but not the 主播 bit (19), so a 主播 sender fell into the
// ordinary branch, which reformatted the very buffer the title ladder had
// filled: the line kept the identity-derived orange colour and lost its title.
// Both immediates must widen to 0x000F0706.
func TestStaffChatSpeakerGateWidened(t *testing.T) {
	if len(staffChatSpeakerSites) != 2 {
		t.Fatalf("speaker gate site count = %d, want 2", len(staffChatSpeakerSites))
	}
	if staffChatSpeakerMaskOriginalBits&staffStreamerIdentityBit != 0 {
		t.Fatalf("baseline speaker gate 0x%X already contains the 主播 bit; the widening would be a no-op", staffChatSpeakerMaskOriginalBits)
	}
	if staffChatSpeakerMaskPatchedBits != staffChatSpeakerMaskOriginalBits|staffStreamerIdentityBit {
		t.Fatalf("patched speaker gate 0x%X, want 0x%X (baseline with the 主播 bit added)", staffChatSpeakerMaskPatchedBits, staffChatSpeakerMaskOriginalBits|staffStreamerIdentityBit)
	}
	// The gate must still admit every natively titled identity, otherwise
	// widening it would trade the 主播 title for the 巡查/裁判/网管 ones.
	for _, want := range []uint32{staffPatrolIdentityBit, staffRefereeIdentityBit, 0x00040000} {
		if staffChatSpeakerMaskPatchedBits&want != want {
			t.Fatalf("patched speaker gate 0x%X no longer covers identity bit 0x%X", staffChatSpeakerMaskPatchedBits, want)
		}
	}

	for i, site := range staffChatSpeakerSites {
		if want := []uint32{staffChatSpeakerMaskRVA, staffChatSpeakerMaskRoomRVA}[i]; site.rva != want {
			t.Fatalf("speaker gate site %d RVA = 0x%X, want 0x%X", i, site.rva, want)
		}
		if len(site.original) != len(site.patched) || len(site.original) < 6 {
			t.Fatalf("speaker gate site 0x%X sizes %d/%d, want equal and at least 6 bytes", site.rva, len(site.original), len(site.patched))
		}
		if !bytes.Equal(site.original[:len(site.original)-4], site.patched[:len(site.patched)-4]) {
			t.Fatalf("speaker gate site 0x%X rewrites more than the immediate: % X vs % X", site.rva, site.original, site.patched)
		}
		if got := binary.LittleEndian.Uint32(site.original[len(site.original)-4:]); got != staffChatSpeakerMaskOriginalBits {
			t.Fatalf("speaker gate site 0x%X original immediate = 0x%X, want 0x%X", site.rva, got, staffChatSpeakerMaskOriginalBits)
		}
		if got := binary.LittleEndian.Uint32(site.patched[len(site.patched)-4:]); got != staffChatSpeakerMaskPatchedBits {
			t.Fatalf("speaker gate site 0x%X patched immediate = 0x%X, want 0x%X", site.rva, got, staffChatSpeakerMaskPatchedBits)
		}
		// Exactly one byte may change: the 0x07 -> 0x0F carrying bit 19.
		diff := 0
		for j := range site.original {
			if site.original[j] != site.patched[j] {
				diff++
			}
		}
		if diff != 1 {
			t.Fatalf("speaker gate site 0x%X changes %d bytes, want 1", site.rva, diff)
		}
	}
}

// TestStaffStreamerTitleStringIsGBKStreamer pins the embedded format to the
// correct GBK spelling. The first release used B2A8 for the second character,
// which is 波 rather than 播: GBK 主 = D6F7, 播 = B2A5, 波 = B2A8. The client
// rendered "[主波]名字说:" — a single byte away and invisible to every other
// check, so it needs a byte-level assertion.
func TestStaffStreamerTitleStringIsGBKStreamer(t *testing.T) {
	want := []byte{0x5B, 0xD6, 0xF7, 0xB2, 0xA5, 0x5D, 0x25, 0x73, 0x00} // "[主播]%s"
	if !bytes.Equal(staffStreamerTitleString, want) {
		t.Fatalf("主播 title string = % X, want % X (GBK 主=D6F7 播=B2A5; B2A8 is 波)", staffStreamerTitleString, want)
	}
	if staffStreamerTitleString[len(staffStreamerTitleString)-1] != 0 {
		t.Fatal("主播 title string must stay NUL terminated for wsprintfA")
	}

	// The previously shipped (wrong) spelling must stay recognised as a
	// pre-image, otherwise the patch rejects a DLL it wrote itself.
	if !bytes.Equal(staffStreamerTitleStringLegacy, []byte{0x5B, 0xD6, 0xF7, 0xB2, 0xA8, 0x5D, 0x25, 0x73, 0x00}) {
		t.Fatalf("主播 legacy string = % X, want the shipped 波 (B2A8) form", staffStreamerTitleStringLegacy)
	}
	if len(staffStreamerTitleStringLegacy) != len(staffStreamerTitleString) {
		t.Fatal("legacy and current 主播 strings must be the same length so the cave tail stays aligned")
	}
	diff := 0
	for i := range staffStreamerTitleString {
		if staffStreamerTitleString[i] != staffStreamerTitleStringLegacy[i] {
			diff++
		}
	}
	if diff != 1 {
		t.Fatalf("legacy and current 主播 strings differ in %d bytes, want exactly 1 (B2A8 -> B2A5)", diff)
	}
}

func assertStaffTitleJump(t *testing.T, code []byte, hookRVA, caveRVA uint32) {
	t.Helper()
	if len(code) != staffTitleHookJumpLength || code[0] != 0xE9 {
		t.Fatalf("hook 0x%X = % X, want a %d-byte near jump", hookRVA, code, staffTitleHookJumpLength)
	}
	displacement := int32(binary.LittleEndian.Uint32(code[1:5]))
	if want := int32(caveRVA) - int32(hookRVA+5); displacement != want {
		t.Fatalf("hook 0x%X displacement = %d, want %d (cave 0x%X)", hookRVA, displacement, want, caveRVA)
	}
}

func contains(b, sub []byte) bool {
	for i := 0; i+len(sub) <= len(b); i++ {
		if bytes.Equal(b[i:i+len(sub)], sub) {
			return true
		}
	}
	return false
}

// caveJumpsTo reports whether any near (E9 + rel32) jump in code, whose first
// byte sits at caveRVA, resolves to targetRVA.
func caveJumpsTo(code []byte, caveRVA uint32, targetRVA uint32) bool {
	for i := 0; i+5 <= len(code); i++ {
		if code[i] != 0xE9 {
			continue
		}
		from := caveRVA + uint32(i) + 5
		disp := int32(binary.LittleEndian.Uint32(code[i+1 : i+5]))
		if uint32(int32(from)+disp) == targetRVA {
			return true
		}
	}
	return false
}

// TestStaffBugleTitleCavePrependsStreamer locks the bugle-path 主播 title: the
// bugle handler at 0x8A0F is a separate renderer that never reaches the chat
// title ladder, so a second code cave (hooked at 0x8AC0) must detect a 主播
// sender and wsprintfA-prepends the embedded "[主播]%s" to the speaker name
// before the handler's own "名字说:…" build. The cave must (1) test the 主播
// identity bit 0x80000, (2) call wsprintfA through its IAT slot, (3) rewrite the
// name object's name pointer to the scratch buffer, and (4) re-execute the two
// instructions it overwrote and resume at 0x8AC9. The hook must be a near jump
// to the cave and the cave must not exceed its reserved tail region.
func TestStaffBugleTitleCavePrependsStreamer(t *testing.T) {
	cave := staffBugleTitleCave
	if len(cave) == 0 {
		t.Fatal("bugle title cave is empty")
	}
	if contains(cave, []byte{0xF7, 0xC1, 0x00, 0x00, 0x08, 0x00}) == false {
		t.Fatalf("bugle cave = % X, want a test ecx,0x80000 (主播 identity bit) somewhere", cave)
	}
	// wsprintfA must be reached through an indirect CALL whose target is computed
	// from EIP (call dword ptr [edx] = FF 12), never through a baked-in absolute
	// IAT address. The cave sits past .text's raw size and carries no .reloc entry,
	// so a hardcoded 0x10073DA0 is only valid when the module loads at its preferred
	// base -- and QQTSection.dll is relocated off 0x10000000 because every client
	// module shares that base, which made the first 主播 horn AV.
	if contains(cave, []byte{0xFF, 0x12}) == false {
		t.Fatalf("bugle cave = % X, want a call dword ptr [edx] (IAT slot via EIP-relative compute) somewhere", cave)
	}
	if contains(cave, []byte{0xFF, 0x15, 0xA0, 0x3D, 0x07, 0x10}) {
		t.Fatalf("bugle cave = % X, must NOT hardcode call dword ptr ds:0x10073DA0 (relocation-unsafe absolute IAT)", cave)
	}
	// The wsprintfA call must see (arg0=buffer, arg1=format) exactly like the
	// native staff branch: the only pushes above the call are "push ecx" (format)
	// then "push eax" (buffer), immediately followed by the EIP compute. A stray
	// "push ebx" there (the shipped 主播 horn crash) shifts arg0 onto the IAT slot
	// and makes wsprintfA treat the title buffer as its format string.
	if contains(cave, []byte{0x51, 0x50, 0xE8, 0x00, 0x00, 0x00, 0x00, 0x5A}) == false {
		t.Fatalf("bugle cave = % X, want the wsprintfA args pushed as push ecx (format); push eax (buffer) then the edx IAT compute", cave)
	}
	if contains(cave, []byte{0x50, 0x53, 0xE8, 0x00, 0x00, 0x00, 0x00, 0x5B}) {
		t.Fatalf("bugle cave = % X, must NOT push ebx above the wsprintfA args (it shifts arg0/arg1 and AVs in msvcrt!sprintf)", cave)
	}
	// The crash root cause was the first release reading the speaker name char*
	// from [eax-0x8] — but in this handler that slot holds the name LENGTH (often
	// 0), so wsprintfA dereferenced address 0 and AV'd on the first 主播 horn. The
	// new cave must NOT contain that buggy load.
	if contains(cave, []byte{0x8B, 0x50, 0xF8}) {
		t.Fatalf("bugle cave = % X, must NOT read mov edx,[eax-0x8]: in this handler [eax-0x8] is the name LENGTH (often 0), so feeding it as the %%s arg crashes", cave)
	}
	// The new cave instead continues into the game's OWN staff bugle branch
	// (0x8AF0), which calls 0x100499CE to prepend the "[主播]" prefix through the
	// handler's existing title path — no name-object surgery, no null-deref. Lock
	// that the cave contains a near jump resolving to 0x8AF0.
	if !caveJumpsTo(cave, staffBugleTitleCaveRVA, 0x00008AF0) {
		t.Fatalf("bugle cave = % X, want a near jmp into the game's staff bugle branch 0x8AF0", cave)
	}
	// The cave must fit inside its reserved .text tail.
	if uint32(len(cave)) > staffBugleTitleCaveTextEndRVA-staffBugleTitleCaveRVA {
		t.Fatalf("bugle cave length %d exceeds reserved tail %d", len(cave), staffBugleTitleCaveTextEndRVA-staffBugleTitleCaveRVA)
	}

	// The hook site must overwrite exactly the two live instructions the cave
	// re-executes (`mov eax,[ebp-0x10]` 3 bytes + `lea edi,[ebp-0x114]` 5 bytes,
	// disp32 form), and be an 8-byte near jump (E9 + rel32 + 3 NOPs) into the cave.
	hook := staffTitleSiteByRVA(t, staffBugleTitleHookRVA)
	wantOriginal := []byte{0x8B, 0x45, 0xF0, 0x8D, 0xBD, 0xEC, 0xFE, 0xFF, 0xFF}
	if !bytes.Equal(hook.original, wantOriginal) {
		t.Fatalf("bugle hook original = % X, want mov eax,[ebp-0x10]; lea edi,[ebp-0x114] (disp32 form)", hook.original)
	}
	if len(hook.patched) != 9 || hook.patched[0] != 0xE9 || hook.patched[8] != 0x90 {
		t.Fatalf("bugle hook patched = % X, want a 9-byte E9 near jump padded with 0x90", hook.patched)
	}
	displacement := int32(binary.LittleEndian.Uint32(hook.patched[1:5]))
	if want := int32(staffBugleTitleCaveRVA) - int32(staffBugleTitleHookRVA+5); displacement != want {
		t.Fatalf("bugle hook displacement = %d, want %d (cave 0x%X)", displacement, want, staffBugleTitleCaveRVA)
	}
}

// TestStaffTitleCavesAddRefereeBranch locks the 裁判 split inside both caves:
// the reduced staff identity bit is still in ecx, 0x10000 must take the DLL's
// own "[裁判]%s" and every other staff bit must keep "[巡查]%s".
func TestStaffTitleCavesAddRefereeBranch(t *testing.T) {
	if got, want := len(staffRefereeTitleCave), staffTitleCaveStubLength; got != want {
		t.Fatalf("referee cave length = %d, want %d", got, want)
	}
	if got, want := len(staffPatrolTitleCave), staffTitleCaveStubLength; got != want {
		t.Fatalf("patrol cave length = %d, want %d", got, want)
	}
	if got, want := staffRefereeTitleCaveRVA+uint32(len(staffRefereeTitleCave)), staffPatrolTitleCaveRVA; got > want {
		t.Fatalf("caves overlap: referee cave ends at 0x%X, patrol cave starts at 0x%X", got, want)
	}
	if got, want := staffPatrolTitleCaveRVA+uint32(len(staffPatrolTitleCave)), staffStreamerTitleFormatRVA; got != want {
		t.Fatalf("patrol cave must abut the 主播 title string: end 0x%X, string at 0x%X", got, want)
	}
	if got, want := staffStreamerColorDispRVA+uint32(len(staffStreamerColorDispatcher)), staffTitleCaveTextEndRVA; got != want {
		t.Fatalf("主播 colour dispatcher must end at the cave tail: end 0x%X, declared 0x%X", got, want)
	}

	for _, caveCase := range []struct {
		name      string
		code      []byte
		caveRVA   uint32
		resumeRVA uint32
	}{
		{"referee", staffRefereeTitleCave, staffRefereeTitleCaveRVA, staffRefereeTitleResumeRVA},
		{"patrol", staffPatrolTitleCave, staffPatrolTitleCaveRVA, staffPatrolTitleResumeRVA},
	} {
		assertStaffTitleCave(t, caveCase.name, caveCase.code, caveCase.caveRVA, caveCase.resumeRVA)
	}

	if staffRefereeTitleFormatRVA != 0x6137C {
		t.Fatalf("referee format RVA = 0x%X, want 0x6137C (\"[裁判]%%s\")", staffRefereeTitleFormatRVA)
	}
	if staffPatrolTitleFormatRVA != 0x61348 {
		t.Fatalf("patrol format RVA = 0x%X, want 0x61348 (\"[巡查]%%s\")", staffPatrolTitleFormatRVA)
	}
	if staffStreamerTitleFormatRVA != 0x53AD7 {
		t.Fatalf("streamer format RVA = 0x%X, want 0x53AD7 (\"[主播]%%s\")", staffStreamerTitleFormatRVA)
	}
}

func assertStaffTitleCave(t *testing.T, name string, code []byte, caveRVA, resumeRVA uint32) {
	t.Helper()
	if wantTest := []byte{0xF7, 0xC1, 0x00, 0x00, 0x08, 0x00}; !bytes.Equal(code[0:6], wantTest) { // test ecx,80000h (主播)
		t.Fatalf("%s cave: test ecx,0x80000 encoding = % X, want % X", name, code[0:6], wantTest)
	}
	if code[6] != 0x75 {
		t.Fatalf("%s cave: byte 6 = 0x%02X, want a short jne (bit present -> 主播 arm)", name, code[6])
	}
	// The short jne must land on the 主播 arm (the last of the three arms): a
	// 主播 identity has its bit SET, so the branch has to fire. The first release
	// used je here, which inverted the ladder — 主播 fell into the 裁判 arm and
	// ordinary staff into the 主播 arm.
	if want := byte(50 - 8); code[7] != want {
		t.Fatalf("%s cave: jne displacement = %d, want %d", name, int8(code[7]), want)
	}

	// Three arms in order: 巡查 (fallthrough), 裁判, 主播.
	assertStaffTitleCaveArm(t, name+" patrol arm", code[16:16+staffTitleCaveArmLength], caveRVA+16, staffPatrolTitleFormatRVA, resumeRVA)
	assertStaffTitleCaveArm(t, name+" referee arm", code[33:33+staffTitleCaveArmLength], caveRVA+33, staffRefereeTitleFormatRVA, resumeRVA)
	assertStaffTitleCaveArm(t, name+" streamer arm", code[50:50+staffTitleCaveArmLength], caveRVA+50, staffStreamerTitleFormatRVA, resumeRVA)

	// Regression guard: every client module claims preferred base 0x10000000,
	// so QQTSection.dll is relocated by the loader and a "push imm32" of an
	// absolute image address inside the cave would go stale and crash wxprintfA.
	if index := bytes.IndexByte(code, 0x68); index >= 0 {
		t.Fatalf("%s cave: absolute push (0x68) at +%d, want position independent address materialisation", name, index)
	}
}

// assertStaffTitleCaveArm checks one 17-byte arm: call $+5 / pop eax /
// add eax,delta / push eax / jmp resume.
func assertStaffTitleCaveArm(t *testing.T, name string, arm []byte, armRVA, formatRVA, resumeRVA uint32) {
	t.Helper()
	if len(arm) != staffTitleCaveArmLength {
		t.Fatalf("%s length = %d, want %d", name, len(arm), staffTitleCaveArmLength)
	}
	if !bytes.Equal(arm[0:5], []byte{0xE8, 0x00, 0x00, 0x00, 0x00}) {
		t.Fatalf("%s call $+5 = % X, want E8 00 00 00 00", name, arm[0:5])
	}
	if arm[5] != 0x58 {
		t.Fatalf("%s byte 5 = 0x%02X, want pop eax", name, arm[5])
	}
	if arm[6] != 0x05 {
		t.Fatalf("%s byte 6 = 0x%02X, want add eax,imm32", name, arm[6])
	}
	returnAddressRVA := armRVA + 5
	if got, want := int32(binary.LittleEndian.Uint32(arm[7:11])), int32(formatRVA)-int32(returnAddressRVA); got != want {
		t.Fatalf("%s add delta = %d, want %d (format RVA 0x%X from RVA 0x%X); a delta off by 0x10000000 means the VA/RVA bases were mixed", name, got, want, formatRVA, returnAddressRVA)
	}
	if arm[11] != 0x50 {
		t.Fatalf("%s byte 11 = 0x%02X, want push eax", name, arm[11])
	}
	if arm[12] != 0xE9 {
		t.Fatalf("%s byte 12 = 0x%02X, want a near jump", name, arm[12])
	}
	fromRVA := armRVA + 12 + 5
	if got, want := int32(binary.LittleEndian.Uint32(arm[13:17])), int32(resumeRVA)-int32(fromRVA); got != want {
		t.Fatalf("%s return displacement = %d, want %d (resume 0x%X)", name, got, want, resumeRVA)
	}
}

// TestStaffTitleHookRelocNeutralized locks the relocation fix that stops the
// loader from corrupting the jmp rel32 displacement: the two hook sites land on
// HIGHLOW relocation entries, and leaving them live makes the loader add the
// module's load delta to our jump whenever QQTSection.dll is relocated off its
// preferred base (all 27 client modules share 0x10000000) — the wild jump that
// crashes the client on the first staff chat line. The entries must flip to
// type-0 (IMAGE_REL_BASED_ABSOLUTE) while keeping their offset.
func TestStaffTitleHookRelocNeutralized(t *testing.T) {
	const patrolRVA = uint32(0x0001FA63)
	const refereeRVA = uint32(0x0001FA9B)
	data := buildRelocTestPE(t, patrolRVA, refereeRVA)

	if relocEntryNeutralized(data, patrolRVA) {
		t.Fatalf("patrol reloc entry should be live (HIGHLOW) in the baseline")
	}
	if relocEntryNeutralized(data, refereeRVA) {
		t.Fatalf("referee reloc entry should be live (HIGHLOW) in the baseline")
	}

	if !neutralizeRelocEntry(data, patrolRVA) {
		t.Fatalf("neutralizeRelocEntry(patrol) returned false")
	}
	if !neutralizeRelocEntry(data, refereeRVA) {
		t.Fatalf("neutralizeRelocEntry(referee) returned false")
	}

	if !relocEntryNeutralized(data, patrolRVA) {
		t.Fatalf("patrol reloc entry should be neutralized after fixup")
	}
	if !relocEntryNeutralized(data, refereeRVA) {
		t.Fatalf("referee reloc entry should be neutralized after fixup")
	}

	// Idempotent: a second pass must keep it neutralized.
	if !neutralizeRelocEntry(data, patrolRVA) {
		t.Fatalf("neutralizeRelocEntry(patrol) should stay true on repeat")
	}

	// The original HIGHLOW type (3) must now read as type 0, leaving the
	// offset nibble intact so the loader skips the entry instead of adding a
	// relocation delta to our jmp rel32 displacement.
	header, _, _, err := peSectionHeader(data, ".reloc")
	if err != nil {
		t.Fatalf("peSectionHeader(.reloc): %v", err)
	}
	rawPtr := binary.LittleEndian.Uint32(data[header+20 : header+24])
	entry := binary.LittleEndian.Uint16(data[rawPtr+8 : rawPtr+10])
	if entry>>12 != 0 || entry&0x0FFF != uint16(patrolRVA&0xFFF) {
		t.Fatalf("patrol reloc entry = 0x%04X, want type 0 with offset 0x%X", entry, patrolRVA&0xFFF)
	}
}

func buildRelocTestPE(t *testing.T, rvon ... uint32) []byte {
	t.Helper()
	const peOffset = 0x40
	const relocRaw = 0x100
	const page = uint32(0x1F000)
	var reloc bytes.Buffer
	reloc.Write([]byte{byte(page & 0xFF), byte((page >> 8) & 0xFF), byte((page >> 16) & 0xFF), byte((page >> 24) & 0xFF)})
	entries := make([]uint16, 0, len(rvon))
	for _, r := range rvon {
		entries = append(entries, uint16(0x3000|(r&0xFFF))) // type 3 = HIGHLOW
	}
	blockSize := uint32(8 + len(entries)*2)
	reloc.Write([]byte{byte(blockSize), byte(blockSize >> 8), byte(blockSize >> 16), byte(blockSize >> 24)})
	for _, e := range entries {
		reloc.Write([]byte{byte(e), byte(e >> 8)})
	}
	relocData := reloc.Bytes()
	data := make([]byte, relocRaw+len(relocData))
	data[0], data[1] = 'M', 'Z'
	binary.LittleEndian.PutUint32(data[0x3C:0x40], peOffset)
	copy(data[peOffset:peOffset+4], "PE\x00\x00")
	binary.LittleEndian.PutUint16(data[peOffset+4:peOffset+6], 0x14c) // IMAGE_FILE_MACHINE_I386
	binary.LittleEndian.PutUint16(data[peOffset+6:peOffset+8], 1)    // NumberOfSections
	sec := peOffset + 24
	copy(data[sec:sec+8], ".reloc\x00\x00\x00")
	binary.LittleEndian.PutUint32(data[sec+8:sec+12], uint32(len(relocData)))  // VirtualSize
	binary.LittleEndian.PutUint32(data[sec+12:sec+16], 0x1000)                 // VirtualAddress
	binary.LittleEndian.PutUint32(data[sec+16:sec+20], uint32(len(relocData))) // SizeOfRawData
	binary.LittleEndian.PutUint32(data[sec+20:sec+24], relocRaw)               // PointerToRawData
	copy(data[relocRaw:], relocData)
	return data
}

// TestStaffTitleRefereeColour locks the 裁判 recolour patch: the staff colour
// selector's pure-裁判 branch (0x10000 without 0x20000 / 0x40000) is rerouted to
// a stub that returns a private colour distinct from the shared 巡查 cyan, and
// the stub lives entirely inside the selector's trailing int3 padding so nothing
// else is disturbed.
func TestStaffTitleRefereeColour(t *testing.T) {
	if len(staffTitleColorSites) != 3 {
		t.Fatalf("colour site count = %d, want 3", len(staffTitleColorSites))
	}

	streamerReroute := staffTitleColorSites[0]
	if streamerReroute.rva != staffStreamerColorRerouteRVA {
		t.Fatalf("first colour site RVA = 0x%X, want 0x%X", streamerReroute.rva, staffStreamerColorRerouteRVA)
	}
	if !bytes.Equal(streamerReroute.patched, staffStreamerColorReroute()) {
		t.Fatalf("主播 colour reroute = % X, want % X", streamerReroute.patched, staffStreamerColorReroute())
	}

	branch := staffTitleColorSites[1]
	if branch.rva != staffTitleColorBranchRVA {
		t.Fatalf("second colour site RVA = 0x%X, want 0x%X", branch.rva, staffTitleColorBranchRVA)
	}
	if !bytes.Equal(branch.original, []byte{0x75, 0xF3}) || branch.patched[0] != 0x75 {
		t.Fatalf("colour branch = % X -> % X, want a repointed short jne", branch.original, branch.patched)
	}
	wantRel := byte(int32(staffTitleColorStubRVA) - int32(staffTitleColorBranchRVA+2))
	if branch.patched[1] != wantRel {
		t.Fatalf("colour branch displacement = %d, want %d (stub 0x%X)", int8(branch.patched[1]), int8(wantRel), staffTitleColorStubRVA)
	}

	// The selector's final ret is at 0x1F92E and the next function starts at
	// 0x1F94B; the stub must sit strictly between them.
	if staffTitleColorStubRVA <= 0x1F92E || staffTitleColorStubRVA >= 0x1F94B {
		t.Fatalf("colour stub RVA 0x%X is not inside the selector's int3 padding", staffTitleColorStubRVA)
	}

	stub := staffTitleColorSites[2]
	if stub.rva != staffTitleColorStubRVA {
		t.Fatalf("third colour site RVA = 0x%X, want 0x%X", stub.rva, staffTitleColorStubRVA)
	}
	for _, b := range stub.original {
		if b != 0xCC {
			t.Fatalf("colour stub original % X, want int3 padding", stub.original)
		}
	}
	wantStub := []byte{
		0xB8, // mov eax, imm32
		byte(staffRefereeTitleColor & 0xFF),
		byte((staffRefereeTitleColor >> 8) & 0xFF),
		byte((staffRefereeTitleColor >> 16) & 0xFF),
		byte((staffRefereeTitleColor >> 24) & 0xFF),
		0xC3, // ret
	}
	if !bytes.Equal(stub.patched, wantStub) {
		t.Fatalf("colour stub = % X, want % X", stub.patched, wantStub)
	}
	if staffTitleColorStubRVA+uint32(len(wantStub)) > 0x1F94B {
		t.Fatalf("colour stub overruns the int3 padding: ends at 0x%X", staffTitleColorStubRVA+uint32(len(wantStub)))
	}

	// The 裁判 colour must differ from the shared staff cyan and from the 网管
	// pink, otherwise the change is pointless.
	if staffRefereeTitleColor == 0x005FFFE6 || staffRefereeTitleColor == 0x00FF5CE6 {
		t.Fatalf("referee colour 0x%08X collides with an existing staff colour", staffRefereeTitleColor)
	}
	// 主播 orange must be distinct from cyan, pink and green.
	if staffStreamerTitleColor == 0x005FFFE6 || staffStreamerTitleColor == 0x00FF5CE6 || staffStreamerTitleColor == staffRefereeTitleColor {
		t.Fatalf("streamer colour 0x%08X collides with an existing staff colour", staffStreamerTitleColor)
	}
}
