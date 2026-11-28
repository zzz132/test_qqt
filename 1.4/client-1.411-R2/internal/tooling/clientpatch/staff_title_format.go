package clientpatch

import (
	"bytes"
	"debug/pe"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"os"
)

// QQTSection paints the coloured staff title in front of a chat speaker's
// name with one wsprintfA call per ladder branch (all in the shared title
// builder reached from the section chat renderer):
//
//	0x1FA4D: push [ebp+0x14]          ; name                       (plain 网管 branch)
//	0x1FA50: push 0x10061388          ; "[网管]%s"
//	0x1FA57: push [ebp+0x14]          ; name                       (plain 巡查 branch)
//	0x1FA5A: test ecx,0x30006
//	0x1FA62: push 0x10061348          ; "[巡查]%s"
//	0x1FA67: push [ebp+0x18]          ; output buffer
//	0x1FA6A: jmp wsprintfA
//	0x1FA7F: push [ebp+0x14]          ; name                       (网管 branch)
//	0x1FA82: push [ebp+0x10]          ; UIN — the printed 工号
//	0x1FA85: push 0x1006136C          ; "[网管 %u]%s"
//	0x1FA8A: jmp 0x1FAA6
//	0x1FA8C: push [ebp+0x14]          ; name                       (巡查/ordinary branch)
//	0x1FA8F: test ecx,0x30006
//	0x1FA95: push [ebp+0x10]          ; UIN — the printed 工号
//	0x1FA98: je 0x1FAA1
//	0x1FA9A: push 0x10061338          ; "[巡查 %u]%s"
//	0x1FA9F: jmp 0x1FAA6
//	0x1FAA1: push 0x10061354          ; "" (ordinary players: no title)
//	0x1FAA6: push [ebp+0x18]          ; output buffer
//	0x1FAA9: call wsprintfA
//	0x1FAAF: add esp,0x10             ; four stack arguments
//
// The %u prints the sender UIN — the 工号 after the coloured title. Rewriting
// the format strings alone breaks the call: "[巡查]%s" would consume the UIN
// integer as its name pointer and the line renders without a name.
//
// The DLL already ships the unnumbered formats and proves the intended usage:
// a sibling branch at 0x1FA50 pushes the very same plain strings with the name
// as the only vararg —
//
//	0x1FA50: push 0x10061388          ; "[网管]%s"
//	0x1FA62: push 0x10061348          ; "[巡查]%s"
//
// — so the patch reuses them instead of touching .rdata: drop both UIN pushes,
// point the two numbered format pushes at the plain strings, and shrink the
// shared stack cleanup from four arguments to three. The ladder then renders
// the coloured "[巡查]名字说:" / "[网管]名字说:" with no 工号, on the
// operator's own echo and on every other client alike.
//
// The ladder only knows two staff titles and picks them out of the sender's
// identity bits: 0x40000 renders "[网管]" while *every other* staff bit —
// 0x20000 (巡查) and 0x10000 (裁判) alike — falls through the very same
// "test ecx,0x30006" into "[巡查]". A 裁判 account therefore painted
// "[巡查]" in chat no matter what the server stored, and no server-side
// identity value can change that: the DLL owns the wording. This patch teaches
// both "[巡查]%s" pushes the missing third branch with a code cave, so the
// ladder becomes 网管 (0x40000) / 裁判 (0x10000) / 巡查 (0x20000 and the
// remaining staff bits, e.g. the 0x2/0x4 role bits), reusing the DLL's own
// "[裁判]%s" (0x1006137C) string that the numbered sibling branch already
// ships for the bugle renderer. .rdata stays untouched, the 网管 branch and the
// ordinary no-title branch keep their native behaviour, and every branch still
// ends in the same shared wsprintfA tail.
//
// Teaching the ladder about 主播 is only half the job. Both chat-line
// renderers — the lobby one at 0x1F3D6 and the in-room one entered at 0x1FC2E —
// first ask "does this speaker carry a titled identity?" with a single mask:
//
//	0x1F672: test DWORD PTR [esi+0x40a],0x70706   ; lobby section chat
//	0x1FCD2: test DWORD PTR [esi+0x20],0x70706    ; in-room chat
//
// 0x70706 stops at bit 18 (网管/巡查/裁判 plus the 0x2/0x4 role bits and the
// 0x100/0x200/0x400 flags). A 主播 (bit 19) fails it and takes the ordinary
// branch, which writes the plain "/<kin=...>/<name=...>名字说:内容" line into the
// very buffer the ladder had just filled, so the title vanished while the
// identity-derived line colour stayed orange (the colour selector reads the raw
// identity and never consults this mask). Widening both immediates to
// 0x000F0706 (bit 19 added) routes a 主播 through the same titled branch 巡查
// uses.
//
// The cave must not embed an absolute image address: all 27 client modules ship
// preferred base 0x10000000 without DYNAMICBASE, so the loader relocates every
// one of them except a single winner, and a cave has no .reloc entry to fix an
// absolute immediate up. The stubs therefore recover the format address at run
// time from the instruction pointer (see staffTitleCavePushFormat).
type staffTitleFormatPatchSite struct {
	rva      uint32
	original []byte
	patched  []byte
	// legacy lists earlier shipped forms of the same site that this patch
	// upgrades in place instead of rejecting (the first release of this patch
	// only rewrote the numbered 巡查 format into the plain one).
	legacy [][]byte
}

const (
	// 裁判 / 巡查 / 主播 identity bits and the title formats the cave pushes.
	// Formats are RVAs, like every other constant in this package: the cave
	// derives a delta from two RVAs, which stays valid however the loader
	// relocates the module.
	staffRefereeIdentityBit     = uint32(0x00010000) // 裁判
	staffPatrolIdentityBit      = uint32(0x00020000) // 巡查
	staffStreamerIdentityBit    = uint32(0x00080000) // 主播 (bit 19)
	staffRefereeTitleFormatRVA  = uint32(0x0006137C) // "[裁判]%s"
	staffPatrolTitleFormatRVA   = uint32(0x00061348) // "[巡查]%s"
	staffStreamerTitleFormatRVA = uint32(0x00053AD7) // "[主播]%s", embedded in the cave tail

	// Cave layout: one stub per "[巡查]%s" push, laid out back to back at the
	// end of .text. Each stub is "test ecx,bit" + short je + three arms of
	// "call $+5" / "pop eax" / "add eax,delta" / "push eax" / "jmp resume", one
	// arm per staff title: 主播 (0x80000) first, then 裁判 (0x10000), then 巡查
	// (everything else). The 主播 arm pushes the DLL's own embedded string at
	// staffStreamerTitleFormatRVA; the other two reuse the DLL's native strings.
	// Each 67-byte cave sits at the end of .text; the 主播 string and the 主播
	// colour dispatcher follow in the same tail region.
	staffRefereeTitleHookRVA   = uint32(0x0001FA9A) // staff viewer: identity carries a staff bit
	staffRefereeTitleResumeRVA = uint32(0x0001FA9F)
	staffRefereeTitleCaveRVA   = uint32(0x00053A40)
	staffPatrolTitleHookRVA    = uint32(0x0001FA62) // ordinary viewer: no staff bit
	staffPatrolTitleResumeRVA  = uint32(0x0001FA67)
	staffPatrolTitleCaveRVA    = uint32(0x00053A94)
	staffTitleCaveTextEndRVA   = uint32(0x00053B06)
	staffTitleHookJumpLength   = 5
	staffTitleCaveStubLength   = 67
	staffTitleCaveArmLength    = 17

	// Title-presence tests in the ladder. "test ecx,0x30006" (bits 16/17/1/2)
	// admits 裁判/巡查 into the title ladder; the 主播 bit (19) is not among
	// them, so a 主播 sender would fall into the ordinary no-title branch. Both
	// copies of the test -- plain at 0x1FA5A and numbered at 0x1FA8F -- are
	// widened to 0x000B0006 (adds bit 19) so 主播 enters the cave too. The
	// immediate is a 5-byte "test ecx,imm32", so original and patched share the
	// opcode and only the low bytes change.
	staffTitleTestRVA      = uint32(0x0001FA5A)
	staffTitleTestNumRVA   = uint32(0x0001FA8F)
	staffTitleTestOriginal = uint32(0x00030006)
	staffTitleTestPatched  = uint32(0x000B0006)

	// Speaker gate in the two chat-line renderers. Both renderers pick their
	// titled branch with one "test <sender identity>,0x70706":
	//
	//	0x1F672: test DWORD PTR [esi+0x40a],0x70706  ; lobby section chat
	//	0x1FCD2: test DWORD PTR [esi+0x20],0x70706   ; in-room chat
	//
	// 0x70706 covers 网管 (0x40000), 巡查 (0x20000), 裁判 (0x10000), the 0x2/0x4
	// role bits and the 0x100/0x200/0x400 flags — but not 主播 (bit 19). A 主播
	// sender therefore took the ordinary branch, which reformats the same buffer
	// the ladder wrote "[主播]名字说:" into, so the title was silently replaced by
	// the plain structured line. The line colour survived because the colour
	// selector reads the raw identity and does not consult this mask. Widening the
	// immediate to 0x000F0706 (adds bit 19) sends a 主播 down the very same titled
	// branch as 巡查, which is exactly how a 主播 is supposed to render.
	staffChatSpeakerMaskRVA          = uint32(0x0001F672) // lobby section chat renderer
	staffChatSpeakerMaskRoomRVA      = uint32(0x0001FCD2) // in-room chat renderer
	staffChatSpeakerMaskOriginalBits = uint32(0x00070706)
	staffChatSpeakerMaskPatchedBits  = uint32(0x000F0706)

	// Relocation entries that originally pointed at the |push imm32| operand of
	// the two hooked format pushes. The operand span is exactly the jmp rel32
	// displacement we write, so the loader must not fix it up. Both are HIGHLOW
	// (type 3) entries in the 0x1F000 relocation page.
	staffPatrolTitleHookRelocRVA  = uint32(0x0001FA63)
	staffRefereeTitleHookRelocRVA = uint32(0x0001FA9B)

	// 裁判 / 主播 chat line colours. The staff colour selector at RVA 0x1F8BD
	// maps a sender's identity bits to the section-chat line colour. The
	// pure-裁判 branch (0x10000) is rerouted via 0x1F8FD into a stub at 0x1F930
	// that returns green. A 主播 (0x80000) carries no other staff bit, so it
	// survives the ladder and lands in the default-colour computation at 0x1F918;
	// rerouting that to a private dispatcher at 0x53AD0 returns orange for 主播
	// and reproduces the selector's original default for everyone else. Colours
	// are 0x00RRGGBB: 0x00FF9500 renders as #FF9500.
	staffRefereeTitleColor       = uint32(0x0032FF6B) // 裁判 line colour (green)
	staffStreamerTitleColor      = uint32(0x00FF9500) // 主播 line colour (orange)
	staffTitleColorBranchRVA     = uint32(0x0001F8FD) // "jne rel8" into the 裁判 colour stub
	staffTitleColorStubRVA       = uint32(0x0001F930) // "mov eax,imm32 / ret" in the int3 pad
	staffStreamerColorRerouteRVA = uint32(0x0001F918) // default-colour computation -> dispatcher
	staffStreamerColorDispRVA    = uint32(0x00053AE0) // orange dispatcher in the cave tail

	// 主播 in the bugle (喇叭, identity bit 0x4000) chat line. A player bugle is
	// routed by the lobby/room renderer's "identity & 0x4000" test straight into
	// the dedicated bugle handler at 0x8A0F (thunk 0x124E), which never reaches
	// the 主播 title ladder — so a 主播 bugle renders as the bare "名字说:…" like an
	// ordinary speaker. The handler's ordinary-name build starts at 0x8AC0:
	//
	//	0x8AC0: mov eax,[ebp-0x10]      ; the speaker name object
	//	0x8AC3: lea edi,[ebp-0x114]
	//	0x8AC9: push edi               ; <- ordinary resume point
	//	0x8ACA: lea edi,[ebp-0x128]
	//	0x8AD0: mov edx,[eax-0x8]      ; name LENGTH (NOT the char*)
	//	0x8AD3: push edx
	//	0x8AD5: push eax               ; name object (the char* is eax itself)
	//	0x8AD6: call FUN_1002b1fa      ; builds "名字说:…"
	//
	// The staff test at 0x8AB4 ("testl 0x70006,0x1c8(%ecx)") admits 网管/巡查/裁判
	// (bits 16/17/18) and routes them to a SEPARATE build at 0x8ADD that paints a
	// coloured title via 0x100499CE. A 主播 (bit 19, 0x80000) is not in 0x70006, so
	// it falls through to 0x8AC0 — our hook. Our cave detects 0x80000 (read from the
	// same [esi+0xc]+0x1c8 the handler uses), wsprintfA-s the literal "[主播]" into
	// the handler's title buffer [ebp-0x128], and then jumps straight into the
	// game's OWN staff build at 0x8AF0, which calls 0x100499CE to prepend the prefix
	// to the speaker name and produces "[主播]名字说:…".
	//
	// This deliberately mirrors the game's native staff branch instead of the first
	// release's approach (which wsprintfA-prepended the name and rewrote the name
	// object's pointer). The first release read the name char* from [eax-0x8], but
	// in this handler [eax-0x8] is the name LENGTH (often 0): wsprintfA then
	// dereferenced address 0 and threw EXCEPTION_ACCESS_VIOLATION reading 0x00000000
	// in msvcrt!sprintf on the first 主播 horn. Reusing 0x100499CE needs no name
	// pointer surgery at all, so it cannot null-deref. The cave re-executes the two
	// overwritten instructions (mov eax,[ebp-0x10]; lea edi,[ebp-0x114]) and resumes
	// at 0x8AC9 for the ordinary (non-主播) path.
	staffBugleTitleHookRVA        = uint32(0x0008AC0)
	staffBugleTitleResumeRVA      = uint32(0x0008AC9)
	staffBugleTitleCaveRVA        = uint32(0x00053B10)
	staffBugleTitleCaveTextEndRVA = uint32(0x00053B70)
	// wsprintfA's IAT slot lives at RVA 0x73DA0. The bugle cave must NOT call it
	// through a hardcoded absolute address: the cave sits past .text's raw size
	// and has no .reloc entry, so a baked 0x10073DA0 is only valid when the module
	// loads at its preferred base 0x10000000 (which it never does here, since all
	// 27 client modules share that base and the loader relocates QQTSection.dll).
	// Instead the cave recovers the slot's loaded VA from EIP and does
	// "call dword ptr [ebx]".
	wsprintfAIATSlotRVA = uint32(0x00073DA0)
)

// Legacy 42-byte two-arm caves from the first 裁判-only release. An
// already-patched DLL carries them; they are accepted as pre-images so the
// patch upgrades the cave in place (to the 67-byte three-arm form) instead of
// rejecting the region as an unknown state.
var staffRefereeTitleCaveLegacy = []byte{
	0xF7, 0xC1, 0x00, 0x00, 0x01, 0x00, 0x74, 0x11, 0xE8, 0x00, 0x00, 0x00, 0x00, 0x58, 0x05, 0x2F, 0xD9, 0x00, 0x00, 0x50, 0xE9, 0x46, 0xC0, 0xFC, 0xFF,
	0xE8, 0x00, 0x00, 0x00, 0x00, 0x58, 0x05, 0xEA, 0xD8, 0x00, 0x00, 0x50, 0xE9, 0x35, 0xC0, 0xFC, 0xFF,
}
var staffPatrolTitleCaveLegacy = []byte{
	0xF7, 0xC1, 0x00, 0x00, 0x01, 0x00, 0x74, 0x11, 0xE8, 0x00, 0x00, 0x00, 0x00, 0x58, 0x05, 0x05, 0xD9, 0x00, 0x00, 0x50, 0xE9, 0xE4, 0xBF, 0xFC, 0xFF,
	0xE8, 0x00, 0x00, 0x00, 0x00, 0x58, 0x05, 0xC0, 0xD8, 0x00, 0x00, 0x50, 0xE9, 0xD3, 0xBF, 0xFC, 0xFF,
}

// staffStreamerTitleString is the GBK-encoded "[主播]%s" format the cave pushes
// for a 主播 sender. The shipped DLL has no such string, so the patch writes it
// into the cave tail at staffStreamerTitleFormatRVA; GBK matches the client's
// native title encoding, so the bracketed name renders like every other title.
//
// GBK 主 = D6F7, 播 = B2A5 (波 is B2A8 — one byte off, which is exactly the
// typo the first release shipped; see staffStreamerTitleStringLegacy).
var staffStreamerTitleString = []byte{0x5B, 0xD6, 0xF7, 0xB2, 0xA5, 0x5D, 0x25, 0x73, 0x00}

// staffStreamerTitleStringLegacy is the string the first 主播 release wrote at
// staffStreamerTitleFormatRVA: identical except for 波 (B2A8) in place of 播
// (B2A5), so already-patched DLLs rendered "[主波]名字说:". It is accepted as a
// pre-image and overwritten in place, otherwise the patch would reject its own
// earlier output.
var staffStreamerTitleStringLegacy = []byte{0x5B, 0xD6, 0xF7, 0xB2, 0xA8, 0x5D, 0x25, 0x73, 0x00}

// staffBugleStreamerTitleLiteral is the GBK "[主播]" prefix the bugle cave writes
// through wsprintfA into the handler's title buffer. It must carry NO %-specifier:
// the cave passes no extra argument, so a "[主播]%s" would make wsprintfA read an
// uninitialised stack slot (the original crash). The ladder cave at
// staffStreamerTitleFormatRVA keeps the "%s" form because the ladder supplies the
// name pointer out of a register, but the bugle handler owns its name object and
// the cave must not reach into it.
var staffBugleStreamerTitleLiteral = []byte{0x5B, 0xD6, 0xF7, 0xB2, 0xA5, 0x5D, 0x00} // "[主播]"

// staffStreamerColorDispatcher reproduces the colour selector's default-colour
// computation (copied verbatim from 0x1F918) for ordinary players and returns
// orange for a 主播 sender. It is written to staffStreamerColorDispRVA and
// reached from the 0x1F918 reroute. Position independent: it reads the sender
// identity back out of [esp+4] and returns with the selector's own ret.
var staffStreamerColorDispatcher = func() []byte {
	b := newX86Builder(staffStreamerColorDispRVA)
	b.emit(0x8B, 0x44, 0x24, 0x04)             // mov eax, [esp+4] (sender identity)
	b.emit(0xF7, 0xC0, 0x00, 0x00, 0x08, 0x00) // documented TEST /0 (not reserved /1)
	b.short(0x75, "orange")                    // jne orange
	// default-colour computation copied verbatim from 0x1F918
	b.emit(0x25, 0x06, 0x00, 0x03, 0x00) // and eax, 0x30006
	b.emit(0xF7, 0xD8)                   // neg eax
	b.emit(0x1B, 0xC0)                   // sbb eax, eax
	b.emit(0x25, 0xE7, 0x14, 0xA0, 0xFF) // and eax, 0xFFA014E7
	b.emit(0x05, 0xFF, 0xEA, 0xBD, 0x00) // add eax, 0xBDEAFF
	b.emit(0xC3)                         // ret
	b.mark("orange")
	b.emit(0xB8, byte(staffStreamerTitleColor&0xFF), byte((staffStreamerTitleColor>>8)&0xFF), byte((staffStreamerTitleColor>>16)&0xFF), byte((staffStreamerTitleColor>>24)&0xFF)) // mov eax, orange
	b.emit(0xC3)                                                                                                                                                                  // ret
	return b.finish()
}()

// Exact earlier dispatcher used the undocumented F7 /1 alias. Upgrade to the
// documented /0 encoding without changing any colors or branch displacements.
var staffStreamerColorDispatcherLegacy = func() []byte {
	b := append([]byte{}, staffStreamerColorDispatcher...)
	b[5] = 0xC8
	return b
}()

var staffTitleFormatSites = []staffTitleFormatPatchSite{
	{
		// bugle handler ordinary-name build: reroute into the 主播 title cave
		// (see the bugle constant block). Re-executes the two overwritten
		// instructions and resumes at 0x8AC9. Placed first because its RVA
		// (0x8AC0) precedes every 0x1Fxxxx ladder site. The two instructions are
		// `mov eax,[ebp-0x10]` (3 bytes) and `lea edi,[ebp-0x114]` (5 bytes,
		// disp32 form), so the hook overwrites 8 bytes.
		rva:      0x0008AC0,
		original: []byte{0x8B, 0x45, 0xF0, 0x8D, 0xBD, 0xEC, 0xFE, 0xFF, 0xFF},
		patched:  relativeJump(0x0008AC0, staffBugleTitleCaveRVA, 9),
	},
	{
		// title-presence test (plain branch): "test ecx,0x30006" -> "test
		// ecx,0x000B0006" so a 主播 sender (bit 19) enters the title ladder
		// instead of the ordinary no-title branch.
		rva:      staffTitleTestRVA,
		original: []byte{0xF7, 0xC1, 0x06, 0x00, 0x03, 0x00},
		patched:  []byte{0xF7, 0xC1, 0x06, 0x00, 0x0B, 0x00},
	},
	{
		// plain 巡查 branch: reuse the cave so a 裁判 sender is not painted
		// as 巡查 on a client whose own identity carries no staff bit
		rva:      0x0001FA62,
		original: []byte{0x68, 0x48, 0x13, 0x06, 0x10},
		legacy:   [][]byte{{0xE9, 0x03, 0x40, 0x03, 0x00}}, // first release: jump to the 42-byte patrol cave at 0x53A6A
		patched:  relativeJump(0x0001FA62, staffPatrolTitleCaveRVA, staffTitleHookJumpLength),
	},
	{
		// 网管 branch: drop the "push [ebp+0x10]" UIN argument
		rva:      0x0001FA82,
		original: []byte{0xFF, 0x75, 0x10},
		patched:  []byte{0x90, 0x90, 0x90},
	},
	{
		// 网管 branch: "[网管 %u]%s" (0x1006136C) -> "[网管]%s" (0x10061388)
		rva:      0x0001FA85,
		original: []byte{0x68, 0x6C, 0x13, 0x06, 0x10},
		patched:  []byte{0x68, 0x88, 0x13, 0x06, 0x10},
	},
	{
		// title-presence test (numbered/bugle branch): same widening as the
		// plain branch above.
		rva:      staffTitleTestNumRVA,
		original: []byte{0xF7, 0xC1, 0x06, 0x00, 0x03, 0x00},
		patched:  []byte{0xF7, 0xC1, 0x06, 0x00, 0x0B, 0x00},
	},
	{
		// 巡查 branch: drop the "push [ebp+0x10]" UIN argument
		rva:      0x0001FA95,
		original: []byte{0xFF, 0x75, 0x10},
		patched:  []byte{0x90, 0x90, 0x90},
	},
	{
		// 巡查 branch: "[巡查 %u]%s" (0x10061338) -> jump into the cave, which
		// splits into "[主播]%s" (0x80000), "[裁判]%s" (0x10000) and "[巡查]%s"
		// (everything else)
		rva:      0x0001FA9A,
		original: []byte{0x68, 0x38, 0x13, 0x06, 0x10},
		legacy:   [][]byte{{0x68, 0x48, 0x13, 0x06, 0x10}},
		patched:  relativeJump(0x0001FA9A, staffRefereeTitleCaveRVA, staffTitleHookJumpLength),
	},
	{
		// shared tail: wsprintfA cleanup shrinks from four stack arguments to three
		rva:      0x0001FAAF,
		original: []byte{0x83, 0xC4, 0x10},
		patched:  []byte{0x83, 0xC4, 0x0C},
	},
}

// staffChatSpeakerSite rewrites the immediate of one chat-line renderer's
// speaker test from staffChatSpeakerMaskOriginalBits to
// staffChatSpeakerMaskPatchedBits, i.e. widens "test <identity>,0x70706" so a
// 主播 sender (bit 19) enters the titled branch. opcode carries the exact
// "test dword ptr [reg+disp],imm32" prefix bytes of the live instruction so the
// site is only accepted while the surrounding encoding is unchanged.
func staffChatSpeakerSite(rva uint32, opcode ...byte) staffTitleFormatPatchSite {
	withMask := func(mask uint32) []byte {
		out := append([]byte{}, opcode...)
		return append(out, byte(mask), byte(mask>>8), byte(mask>>16), byte(mask>>24))
	}
	return staffTitleFormatPatchSite{
		rva:      rva,
		original: withMask(staffChatSpeakerMaskOriginalBits),
		patched:  withMask(staffChatSpeakerMaskPatchedBits),
	}
}

// staffChatSpeakerSites widen the speaker gate of both chat-line renderers. The
// title ladder knows 主播, but neither renderer ever reached it for a 主播
// sender, because their "is this speaker titled?" mask (0x70706) stops at bit 18:
// the line fell into the ordinary branch and the "[主播]名字说:" buffer was
// overwritten there. Recognised in isolation, so they are kept apart from the
// ladder sites but ride the same patch/evidence report.
var staffChatSpeakerSites = []staffTitleFormatPatchSite{
	staffChatSpeakerSite(staffChatSpeakerMaskRVA, 0xF7, 0x86, 0x0A, 0x04, 0x00, 0x00),
	staffChatSpeakerSite(staffChatSpeakerMaskRoomRVA, 0xF7, 0x46, 0x20),
}

// staffTitleColorSites recolour a 裁判 section-chat line. They are kept apart
// from staffTitleFormatSites because they live in the colour selector rather
// than the title format ladder, but ride the same patch/evidence report.
var staffTitleColorSites = []staffTitleFormatPatchSite{
	{
		// default-colour computation at 0x1F918: reached by 普通, 巡查 and 主播
		// senders (网管/裁判 take their own colour paths). Reroute it to the
		// private dispatcher at staffStreamerColorDispRVA, which returns orange
		// for 主播 and reproduces this exact computation for everyone else.
		rva:      staffStreamerColorRerouteRVA,
		original: []byte{0x25, 0x06, 0x00, 0x03, 0x00, 0xF7, 0xD8, 0x1B, 0xC0, 0x25, 0xE7, 0x14, 0xA0, 0xFF, 0x05, 0xFF, 0xEA, 0xBD, 0x00, 0xC3},
		patched:  staffStreamerColorReroute(),
	},
	{
		// colour selector 0x1F8BD: the pure-裁判 branch (0x10000, no 0x20000 /
		// 0x40000) previously fell through to the shared 巡查 cyan; send it to
		// the stub below instead.
		rva:      staffTitleColorBranchRVA,
		original: []byte{0x75, 0xF3}, // jne 0x1F8F2 (shared 巡查/裁判 colour)
		patched:  staffTitleColorBranch(),
	},
	{
		// stub appended to the selector's trailing int3 padding:
		//   mov eax, staffRefereeTitleColor ; ret
		rva:      staffTitleColorStubRVA,
		original: []byte{0xCC, 0xCC, 0xCC, 0xCC, 0xCC, 0xCC},
		patched:  staffTitleColorStub(),
	},
}

func staffStreamerColorReroute() []byte {
	// near jmp from the byte after the 5-byte instruction to the dispatcher.
	rel := int32(staffStreamerColorDispRVA) - int32(staffStreamerColorRerouteRVA+5)
	out := []byte{0xE9, byte(rel), byte(rel >> 8), byte(rel >> 16), byte(rel >> 24)}
	for i := 0; i < 15; i++ {
		out = append(out, 0x90) // pad the rest of the default computation
	}
	return out
}

func staffTitleColorBranch() []byte {
	// displacement is measured from the byte after the two-byte jne
	rel := int32(staffTitleColorStubRVA) - int32(staffTitleColorBranchRVA+2)
	return []byte{0x75, byte(rel)}
}

func staffTitleColorStub() []byte {
	return []byte{
		0xB8, // mov eax, imm32
		byte(staffRefereeTitleColor & 0xFF),
		byte((staffRefereeTitleColor >> 8) & 0xFF),
		byte((staffRefereeTitleColor >> 16) & 0xFF),
		byte((staffRefereeTitleColor >> 24) & 0xFF),
		0xC3, // ret
	}
}

// buildStaffTitleCave emits the 主播/裁判/巡查 split for one title site: the
// sender identity reduced staff bit is in ecx, the name is already on the stack
// and the stub resumes at the site's native continuation. 主播 (0x80000) is
// tested first so a 主播 sender skips both the 裁判 and 巡查 arms; 裁判 (0x10000)
// is next; anything left is painted 巡查.
func buildStaffTitleCave(baseRVA, resumeRVA uint32) []byte {
	builder := newX86Builder(baseRVA)
	builder.emit(0xF7, 0xC1, 0x00, 0x00, 0x08, 0x00) // test ecx,80000h -- 主播 identity bit
	builder.short(0x75, "streamer")                  // jne streamer (bit 0x80000 SET -> 主播 arm)
	builder.emit(0xF7, 0xC1, 0x00, 0x00, 0x01, 0x00) // test ecx,10000h -- 裁判 identity bit
	builder.short(0x75, "referee")                   // jne referee (bit 0x10000 SET -> 裁判 arm)
	staffTitleCavePushFormat(builder, staffPatrolTitleFormatRVA)
	builder.near(0xE9, resumeRVA)
	builder.mark("referee")
	staffTitleCavePushFormat(builder, staffRefereeTitleFormatRVA)
	builder.near(0xE9, resumeRVA)
	builder.mark("streamer")
	staffTitleCavePushFormat(builder, staffStreamerTitleFormatRVA)
	builder.near(0xE9, resumeRVA)
	return builder.finish()
}

// staffTitleCavePushFormat pushes one of the ladder's format strings without
// baking an absolute image address into the cave. Every client module claims
// the same preferred base 0x10000000, so the loader relocates all but one of
// them — QQTSection.dll runs at an arbitrary base — and cave bytes have no
// .reloc entry to fix an absolute immediate up. A stale image address makes
// wsprintfA read a bogus format string and then walk the stack for %s/%u
// arguments, which crashes the client on the first staff chat line.
//
// "call $+5" pushes the VA of the next instruction, "pop eax" recovers it, and
// "add eax,delta" turns it into the format's address: the delta between two
// image RVAs is base independent, so the stub survives any relocation. eax is
// call-clobbered by the wsprintfA call this stub feeds, so borrowing it is
// safe; the stack effect stays exactly one push, like the patched-out
// "push imm32" it replaces.
//
// Both operands below are RVAs: the builder works in RVAs and the pushed
// return address is a VA, so mixing the two bases would inflate the delta by
// the whole image base (0x10000000) and send wsprintfA to an unmapped address.
func staffTitleCavePushFormat(builder *x86Builder, formatRVA uint32) {
	returnAddressRVA := builder.base + uint32(len(builder.code)) + 5
	delta := int32(formatRVA) - int32(returnAddressRVA)
	builder.emit(0xE8, 0x00, 0x00, 0x00, 0x00)                                        // call $+5 -- pushes the next instruction's VA
	builder.emit(0x58)                                                                // pop eax
	builder.emit(0x05, byte(delta), byte(delta>>8), byte(delta>>16), byte(delta>>24)) // add eax,delta
	builder.emit(0x50)                                                                // push eax -- the wsprintfA format argument
}

var (
	staffRefereeTitleCave = buildStaffTitleCave(staffRefereeTitleCaveRVA, staffRefereeTitleResumeRVA)
	staffPatrolTitleCave  = buildStaffTitleCave(staffPatrolTitleCaveRVA, staffPatrolTitleResumeRVA)
)

// buildStaffBugleTitleCave returns the bugle-handler cave for a 主播 sender.
// Rather than prepending the name itself (which forced the first release to read
// the speaker name char* from [eax-0x8] — but in this handler that slot holds the
// name LENGTH, often 0, so wsprintfA dereferenced address 0 and AV'd on the first
// 主播 horn), the cave reuses the game's OWN staff bugle branch.
//
// The game's staff branch (0x8ADD) builds its title by wsprintfA-ing a prefix into
// the handler's title buffer [ebp-0x128] and then calling 0x100499CE (at 0x8AF0)
// to prepend that prefix to the speaker name. Our cave detects a 主播 (bit 0x80000,
// read from [esi+0xc]+0x1c8), wsprintfA-s the literal "[主播]" into [ebp-0x128], and
// jumps straight into 0x8AF0 — so 0x100499CE builds "[主播]名字说:…" through exactly
// the same code path 网管/巡查/裁判 bugles use. No name-object surgery, so no
// null-deref is possible.
//
// CRITICAL 1 (relocation): every absolute address the cave needs (the "[主播]"
// literal and the wsprintfA IAT slot) is recovered from EIP — the cave sits past
// .text's raw size (RVA 0x53B06..0x54000) and carries NO .reloc entry, so a baked
// 0x10073DA0 would only be valid at the preferred base 0x10000000, which the
// loader never uses because all 27 client modules share it.
//
// CRITICAL 2 (argument order): the stack above the wsprintfA call must hold
// exactly edi/fmt/buffer, matching the native staff branch at 0x8ADD, so
// wsprintfA sees arg0=buffer and arg1=format. Nothing may be pushed between the
// two args and the call: a saved callee-saved register there (the shipped
// 主播 horn AV — "push ebx" for the IAT compute) shifts arg0 onto the IAT slot
// and hands wsprintfA the title buffer as its format string, which AVs in
// msvcrt!sprintf. The IAT slot is therefore carried in edx, which is
// call-clobbered (and which the native staff branch already lets wsprintfA
// clobber).
func buildStaffBugleTitleCave(baseRVA, resumeRVA uint32) []byte {
	builder := newX86Builder(baseRVA)
	// Entry jumps over the embedded "[主播]" literal below (never executed).
	literalRVA := baseRVA + 5 // literal sits right after this 5-byte jmp
	builder.near(0xE9, baseRVA+12)
	builder.emit(staffBugleStreamerTitleLiteral...) // "[主播]\0" (skipped by the entry jmp)
	// speaker identity bit 0x80000, read from the object the handler already
	// gates on: [esi+0xc]+0x1c8.
	builder.emit(0x8B, 0x4E, 0x0C)                   // mov ecx,[esi+0xc]
	builder.emit(0x8B, 0x89, 0xC8, 0x01, 0x00, 0x00) // mov ecx,[ecx+0x1c8]
	builder.emit(0xF7, 0xC1, 0x00, 0x00, 0x08, 0x00) // test ecx,0x80000
	builder.short(0x74, "resume")                    // jz resume (not 主播)
	// 主播: mirror the game's staff bugle branch (0x8ADD) with the literal "[主播]"
	// prefix. push edi first so it lands at [esp+12] exactly like the game, where
	// 0x100499CE reads it as its 4th argument.
	builder.emit(0x57)                               // push edi
	builder.emit(0x8D, 0x85, 0xD8, 0xFE, 0xFF, 0xFF) // lea eax,[ebp-0x128]  (wsprintfA buffer)
	// format = embedded "[主播]" (EIP-relative, base independent)
	builder.emit(0xE8, 0x00, 0x00, 0x00, 0x00) // call $+5
	builder.emit(0x59)                         // pop ecx                (VA of next instr)
	formatRetRVA := baseRVA + uint32(len(builder.code)) - 1
	formatDelta := int32(literalRVA) - int32(formatRetRVA)
	builder.emit(0x81, 0xC1, byte(formatDelta), byte(formatDelta>>8), byte(formatDelta>>16), byte(formatDelta>>24)) // add ecx,delta -> "[主播]" VA
	builder.emit(0x51)                                                                                              // push ecx                (arg2: format)
	builder.emit(0x50)                                                                                              // push eax                (arg1: buffer)
	// wsprintfA IAT slot (EIP-relative, base independent — no .reloc entry).
	// Use edx, NOT ebx: ebx is callee-saved, so preserving it would need a
	// push/pop around the call — but a push sitting above the two arguments
	// shifts wsprintfA's arg0/arg1, so it writes to the IAT slot and treats the
	// title buffer as the format string. That is exactly the msvcrt!sprintf AV
	// this cave must avoid (the native staff branch at 0x8ADD pushes only
	// edi/fmt/buffer). edx is call-clobbered and the native staff branch never
	// reloads it after wsprintfA, so borrowing it is safe and keeps the
	// argument stack byte-identical to the native branch.
	builder.emit(0xE8, 0x00, 0x00, 0x00, 0x00) // call $+5
	builder.emit(0x5A)                         // pop edx                (VA of next instr)
	iatRetRVA := baseRVA + uint32(len(builder.code)) - 1
	iatDelta := int32(wsprintfAIATSlotRVA) - int32(iatRetRVA)
	builder.emit(0x81, 0xC2, byte(iatDelta), byte(iatDelta>>8), byte(iatDelta>>16), byte(iatDelta>>24)) // add edx,delta -> IAT slot VA
	builder.emit(0xFF, 0x12)                                                                            // call dword ptr [edx]  (wsprintfA; load-base-correct)
	// Continue into the game's staff bugle branch at 0x8AF0. It sets up the
	// 0x100499CE call (arg1=[ebp-0x114], arg2=name object, arg3=name length,
	// arg4=edi) and pops the 24-byte stack frame. The wsprintfA above left its own
	// 12 bytes (edi/fmt/buffer) on the stack, so the frame matches the original
	// staff branch exactly — out comes "[主播]名字说:…".
	builder.near(0xE9, 0x00008AF0)
	// Non-主播: resume the ordinary bugle name build (0x8AC9), re-executing the two
	// instructions the hook overwrote (mov eax,[ebp-0x10]; lea edi,[ebp-0x114]).
	builder.mark("resume")
	builder.emit(0x8B, 0x45, 0xF0)                   // mov eax,[ebp-0x10]
	builder.emit(0x8D, 0xBD, 0xEC, 0xFE, 0xFF, 0xFF) // lea edi,[ebp-0x114]
	builder.near(0xE9, resumeRVA)                    // jmp 0x8AC9
	return builder.finish()
}

var staffBugleTitleCave = buildStaffBugleTitleCave(staffBugleTitleCaveRVA, staffBugleTitleResumeRVA)

type StaffTitleFormatPatchResult struct {
	Path                    string                            `json:"path"`
	BeforeSHA256            string                            `json:"before_sha256"`
	AfterSHA256             string                            `json:"after_sha256"`
	AlreadyPatched          bool                              `json:"already_patched"`
	HookRVA                 string                            `json:"hook_rva"`
	CaveRVA                 string                            `json:"cave_rva"`
	CaveBytes               string                            `json:"cave_bytes"`
	RequiredTextVirtualSize uint32                            `json:"required_text_virtual_size"`
	OriginalBytes           string                            `json:"original_bytes"`
	PatchedBytes            string                            `json:"patched_bytes"`
	Behavior                string                            `json:"behavior"`
	Sites                   []StaffTitleFormatPatchSiteResult `json:"sites"`
	BadgeSectionRVA         string                            `json:"badge_section_rva,omitempty"`
	BadgeDisplayTokens      []uint32                          `json:"badge_display_tokens,omitempty"`
}

type StaffTitleFormatPatchSiteResult struct {
	HookRVA       string `json:"hook_rva"`
	OriginalBytes string `json:"original_bytes"`
	PatchedBytes  string `json:"patched_bytes"`
	Patched       bool   `json:"patched"`
}

// neutralizeRelocEntry flips the fixup covering rva to an
// IMAGE_REL_BASED_ABSOLUTE (type 0) entry so the loader stops adding the
// relocation delta to those bytes. Both staff title hooks overwrite an absolute
// "push imm32" whose operand carried a HIGHLOW relocation; leaving the entry in
// place would make the loader add the module's load delta to our jmp rel32
// displacement and send execution to a wild address whenever QQTSection.dll is
// relocated off its preferred base — which happens because all 27 client modules
// ship the same preferred base 0x10000000. The original push instruction is gone
// by the time the entry would be applied, so dropping it has no other effect.
func neutralizeRelocEntry(data []byte, rva uint32) bool {
	header, _, _, err := peSectionHeader(data, ".reloc")
	if err != nil {
		return false
	}
	rawPtr := binary.LittleEndian.Uint32(data[header+20 : header+24])
	vsize := binary.LittleEndian.Uint32(data[header+16 : header+20])
	return patchRelocEntry(data, rawPtr, vsize, rva, true)
}

// relocEntryNeutralized reports whether the fixup covering rva is already a
// type-0 (no-op) entry.
func relocEntryNeutralized(data []byte, rva uint32) bool {
	header, _, _, err := peSectionHeader(data, ".reloc")
	if err != nil {
		return false
	}
	rawPtr := binary.LittleEndian.Uint32(data[header+20 : header+24])
	vsize := binary.LittleEndian.Uint32(data[header+16 : header+20])
	return patchRelocEntry(data, rawPtr, vsize, rva, false)
}

func patchRelocEntry(data []byte, rawPtr, vsize, rva uint32, apply bool) bool {
	page := rva & 0xFFFFF000
	offset := uint16(rva & 0xFFF)
	pos := rawPtr
	end := rawPtr + vsize
	for pos+8 <= end {
		blockPage := binary.LittleEndian.Uint32(data[pos : pos+4])
		blkSize := binary.LittleEndian.Uint32(data[pos+4 : pos+8])
		if blkSize == 0 {
			break
		}
		if blockPage == page {
			for j := uint32(8); j+2 <= blkSize; j += 2 {
				off := pos + j
				entry := binary.LittleEndian.Uint16(data[off : off+2])
				if entry&0x0FFF == offset {
					if apply {
						binary.LittleEndian.PutUint16(data[off:off+2], entry&0x0FFF)
						return true
					}
					return entry>>12 == 0
				}
			}
		}
		pos += blkSize
	}
	return false
}

// PatchStaticStaffTitleFormat strips the UIN 工号 from QQTSection's coloured
// 巡查/网管 chat title ladder, adds the 裁判 branch, teaches it 主播, widens the
// speaker gate of both chat-line renderers so the 主播 branch is actually
// reachable, and recolours the 裁判/主播 lines. Staff speech then renders
// "[主播]名字说:" (orange), "[裁判]名字说:" (green), "[巡查]名字说:" and
// "[网管]名字说:" without a number.
func patchLegacyStaticStaffTitleFormat(path string) (StaffTitleFormatPatchResult, error) {
	result, data, image, state, err := inspectStaticStaffTitleFormat(path)
	if err != nil {
		return result, err
	}
	defer image.Close()
	if state.fullyPatched && state.patrolHookRelocNeutralized && state.refereeHookRelocNeutralized &&
		state.streamerStringPatched && state.streamerColorDispPatched && state.bugleCavePatched {
		return result, nil
	}
	if state.refereeCavePatched != state.patrolCavePatched {
		return result, fmt.Errorf("QQTSection.dll has a staff title cave without its sibling cave")
	}
	if !state.refereeCavePatched && !state.refereeCaveEmpty && !state.refereeCaveLegacy {
		return result, fmt.Errorf("QQTSection staff title cave at RVA 0x%X is not empty or current", staffRefereeTitleCaveRVA)
	}
	if !state.patrolCavePatched && !state.patrolCaveEmpty && !state.patrolCaveLegacy {
		return result, fmt.Errorf("QQTSection staff title cave at RVA 0x%X is not empty or current", staffPatrolTitleCaveRVA)
	}
	if !state.streamerStringPatched && !state.streamerStringEmpty && !state.streamerStringLegacy {
		return result, fmt.Errorf("QQTSection staff title string at RVA 0x%X is not empty or current", staffStreamerTitleFormatRVA)
	}
	if !state.streamerColorDispPatched && !state.streamerColorDispEmpty && !state.streamerColorDispLegacy {
		return result, fmt.Errorf("QQTSection 主播 colour dispatcher at RVA 0x%X is not empty or current", staffStreamerColorDispRVA)
	}
	for i, siteState := range state.sites {
		if siteState.patched {
			continue
		}
		copy(data[siteState.offset:], staffTitleFormatSites[i].patched)
	}
	for i, siteState := range state.colorSites {
		if siteState.patched {
			continue
		}
		copy(data[siteState.offset:], staffTitleColorSites[i].patched)
	}
	for i, siteState := range state.speakerSites {
		if siteState.patched {
			continue
		}
		copy(data[siteState.offset:], staffChatSpeakerSites[i].patched)
	}
	copy(data[state.refereeCaveOffset:], staffRefereeTitleCave)
	copy(data[state.patrolCaveOffset:], staffPatrolTitleCave)
	copy(data[state.streamerStringOffset:], staffStreamerTitleString)
	copy(data[state.streamerColorDispOffset:], staffStreamerColorDispatcher)
	copy(data[state.bugleCaveOffset:], staffBugleTitleCave)
	if state.textVirtualSize < state.requiredTextVirtualSize {
		// grow both VirtualSize and SizeOfRawData so the loader maps the new
		// cave tail (it lives in the file gap just past the original raw size,
		// before .rdata at file 0x54000, so no section overlap).
		binary.LittleEndian.PutUint32(data[state.textHeaderOffset+8:state.textHeaderOffset+12], state.requiredTextVirtualSize)
		binary.LittleEndian.PutUint32(data[state.textHeaderOffset+16:state.textHeaderOffset+20], state.requiredTextVirtualSize)
	}
	// Drop the two HIGHLOW relocation entries that sit on the jmp rel32
	// displacement we just wrote. The loader relocates QQTSection.dll off its
	// preferred base (27 client modules share 0x10000000), and leaving the
	// entries live would add the load delta to the jump and crash on the first
	// staff chat line. Idempotent: a neutralized entry stays neutralized.
	neutralizeRelocEntry(data, staffPatrolTitleHookRelocRVA)
	neutralizeRelocEntry(data, staffRefereeTitleHookRelocRVA)
	if err := os.WriteFile(path, data, 0o755); err != nil {
		return result, fmt.Errorf("write QQTSection staff title format patch: %w", err)
	}
	result.AfterSHA256 = sha256Hex(data)
	result.AlreadyPatched = false
	return result, nil
}

func checkLegacyStaticStaffTitleFormat(path string) (StaffTitleFormatPatchResult, error) {
	result, _, image, state, err := inspectStaticStaffTitleFormat(path)
	if err != nil {
		return result, err
	}
	defer image.Close()
	for i, siteState := range state.sites {
		if !siteState.patched {
			return result, fmt.Errorf("QQTSection.dll staff title format patch is not installed (site 0x%X)", staffTitleFormatSites[i].rva)
		}
	}
	for i, siteState := range state.colorSites {
		if !siteState.patched {
			return result, fmt.Errorf("QQTSection.dll 裁判 title colour patch is not installed (site 0x%X)", staffTitleColorSites[i].rva)
		}
	}
	for i, siteState := range state.speakerSites {
		if !siteState.patched {
			return result, fmt.Errorf("QQTSection.dll 主播 chat speaker gate is not widened (site 0x%X); a 主播 sender keeps the plain line and loses its \"[主播]\" title", staffChatSpeakerSites[i].rva)
		}
	}
	if !state.refereeCavePatched || !state.patrolCavePatched {
		return result, fmt.Errorf("QQTSection.dll staff title cave is missing or stale")
	}
	if !state.streamerStringPatched {
		return result, fmt.Errorf("QQTSection.dll 主播 title string at RVA 0x%X is not installed", staffStreamerTitleFormatRVA)
	}
	if !state.streamerColorDispPatched {
		return result, fmt.Errorf("QQTSection.dll 主播 colour dispatcher at RVA 0x%X is not installed", staffStreamerColorDispRVA)
	}
	if !state.bugleCavePatched {
		return result, fmt.Errorf("QQTSection.dll 主播 bugle title cave at RVA 0x%X is not installed", staffBugleTitleCaveRVA)
	}
	if state.textVirtualSize < state.requiredTextVirtualSize {
		return result, fmt.Errorf("QQTSection.dll .text virtual size 0x%X does not cover the staff title cave", state.textVirtualSize)
	}
	if !state.patrolHookRelocNeutralized || !state.refereeHookRelocNeutralized {
		return result, fmt.Errorf("QQTSection.dll staff title hook relocation entries are still live (RVA 0x%X / 0x%X); the loader would corrupt the jmp displacement when the module is relocated", staffPatrolTitleHookRelocRVA, staffRefereeTitleHookRelocRVA)
	}
	return result, nil
}

type staffTitleFormatPatchState struct {
	sites                                         []staffTitleFormatPatchSiteState
	colorSites                                    []staffTitleFormatPatchSiteState
	speakerSites                                  []staffTitleFormatPatchSiteState
	refereeCaveOffset, patrolCaveOffset           uint32
	streamerStringOffset, streamerColorDispOffset uint32
	bugleCaveOffset                               uint32
	textHeaderOffset                              uint32
	textVirtualSize, requiredTextVirtualSize      uint32
	refereeCavePatched, patrolCavePatched         bool
	refereeCaveEmpty, patrolCaveEmpty             bool
	refereeCaveLegacy, patrolCaveLegacy           bool
	streamerStringPatched, streamerStringEmpty    bool
	// the first 主播 release wrote 波 (B2A8) instead of 播 (B2A5)
	streamerStringLegacy                             bool
	streamerColorDispPatched, streamerColorDispEmpty bool
	streamerColorDispLegacy                          bool
	bugleCavePatched, bugleCaveEmpty                 bool
	patrolHookRelocNeutralized                       bool
	refereeHookRelocNeutralized                      bool
	fullyPatched                                     bool
}

type staffTitleFormatPatchSiteState struct {
	offset  uint32
	patched bool
}

func (site staffTitleFormatPatchSite) acceptedForms() [][]byte {
	forms := [][]byte{site.original, site.patched}
	return append(forms, site.legacy...)
}

// inspectStaffTitleSites validates every site's live bytes against its known
// forms, records the file offset plus patched state, and appends a report entry.
func inspectStaffTitleSites(image *pe.File, data []byte, sites []staffTitleFormatPatchSite, result *StaffTitleFormatPatchResult) ([]staffTitleFormatPatchSiteState, error) {
	states := make([]staffTitleFormatPatchSiteState, 0, len(sites))
	for _, site := range sites {
		offset, err := peRVAFileOffset(image, "QQTSection.dll", site.rva, uint32(len(site.original)))
		if err != nil {
			return nil, err
		}
		current := data[offset : offset+uint32(len(site.original))]
		known := false
		for _, form := range site.acceptedForms() {
			if bytes.Equal(current, form) {
				known = true
				break
			}
		}
		if !known && site.rva == staffTitleColorStubRVA {
			// Any already-installed colour stub ("mov eax,imm32 / ret") is a
			// valid pre-image, so a DLL painted a previous colour is still
			// recognised and recoloured rather than rejected as a mismatch.
			if len(current) == 6 && current[0] == 0xB8 && current[5] == 0xC3 {
				known = true
			}
		}
		if !known {
			return nil, fmt.Errorf("QQTSection staff title format signature mismatch at RVA 0x%X: %s", site.rva, hex.EncodeToString(current))
		}
		patched := bytes.Equal(current, site.patched)
		states = append(states, staffTitleFormatPatchSiteState{offset: offset, patched: patched})
		result.Sites = append(result.Sites, StaffTitleFormatPatchSiteResult{
			HookRVA:       fmt.Sprintf("0x%X", site.rva),
			OriginalBytes: hex.EncodeToString(site.original),
			PatchedBytes:  hex.EncodeToString(site.patched),
			Patched:       patched,
		})
	}
	return states, nil
}

func inspectStaticStaffTitleFormat(path string) (StaffTitleFormatPatchResult, []byte, *pe.File, staffTitleFormatPatchState, error) {
	state := staffTitleFormatPatchState{}
	result := StaffTitleFormatPatchResult{
		Path:                    path,
		HookRVA:                 fmt.Sprintf("0x%X", staffTitleFormatSites[0].rva),
		CaveRVA:                 fmt.Sprintf("0x%X", staffRefereeTitleCaveRVA),
		CaveBytes:               hex.EncodeToString(staffRefereeTitleCave),
		RequiredTextVirtualSize: staffTitleCaveTextEndRVA - 0x1000,
		OriginalBytes:           hex.EncodeToString(staffTitleFormatSites[0].original),
		PatchedBytes:            hex.EncodeToString(staffTitleFormatSites[0].patched),
		Behavior:                "rewrite QQTSection's coloured staff chat title ladder so the 巡查/网管 branches drop their UIN argument and reuse the DLL's own unnumbered \"[巡查]%s\" / \"[网管]%s\" formats, widen the title-presence test (0x30006 -> 0xB0006) and add the 主播 branch (identity 0x80000 -> an embedded GBK \"[主播]%s\") plus the 裁判 branch (identity 0x10000 -> the DLL's own \"[裁判]%s\") through a code cave reached from both 巡查 format sites, shrink the shared wsprintfA stack cleanup from four arguments to three, and reroute the staff colour selector's pure-裁判 branch to a private green stub while sending its default-colour path to a private orange dispatcher for 主播; staff speech renders as the coloured \"[主播]名字说:\" / \"[裁判]名字说:\" / \"[巡查]名字说:\" / \"[网管]名字说:\" with no 工号 and ordinary players are unchanged, and widen both chat-line renderers' speaker gate (test <sender identity>,0x70706 at RVA 0x1F672 / 0x1FCD2 -> 0x000F0706) so a 主播 sender reaches that titled branch instead of the plain line that used to overwrite the ladder's \"[主播]名字说:\" buffer; a player bugle (identity bit 0x4000) is routed by the lobby/room renderer to the dedicated bugle handler at 0x8A0F, which never reaches the title ladder, so a second code cave hooked at 0x8AC0 detects a 主播 sender (identity 0x80000 via [esi+0xc]+0x1c8) and wsprintfA-prepends the embedded \"[主播]%s\" to the speaker name before the handler's own \"名字说:…\" build, so bugle lines also read \"[主播]名字说:…\"",
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return result, nil, nil, state, fmt.Errorf("read QQTSection.dll: %w", err)
	}
	result.BeforeSHA256, result.AfterSHA256 = sha256Hex(data), sha256Hex(data)
	image, err := pe.NewFile(bytes.NewReader(data))
	if err != nil {
		return result, nil, nil, state, fmt.Errorf("parse QQTSection.dll: %w", err)
	}
	if image.FileHeader.Machine != pe.IMAGE_FILE_MACHINE_I386 {
		image.Close()
		return result, nil, nil, state, fmt.Errorf("QQTSection.dll is not x86")
	}
	var siteErr error
	state.sites, siteErr = inspectStaffTitleSites(image, data, staffTitleFormatSites, &result)
	if siteErr != nil {
		image.Close()
		return result, nil, nil, state, siteErr
	}
	state.colorSites, siteErr = inspectStaffTitleSites(image, data, staffTitleColorSites, &result)
	if siteErr != nil {
		image.Close()
		return result, nil, nil, state, siteErr
	}
	state.speakerSites, siteErr = inspectStaffTitleSites(image, data, staffChatSpeakerSites, &result)
	if siteErr != nil {
		image.Close()
		return result, nil, nil, state, siteErr
	}
	state.refereeCaveOffset, err = peRVAFileOffset(image, "QQTSection.dll", staffRefereeTitleCaveRVA, uint32(len(staffRefereeTitleCave)))
	if err != nil {
		image.Close()
		return result, nil, nil, state, err
	}
	state.patrolCaveOffset, err = peRVAFileOffset(image, "QQTSection.dll", staffPatrolTitleCaveRVA, uint32(len(staffPatrolTitleCave)))
	if err != nil {
		image.Close()
		return result, nil, nil, state, err
	}
	textHeader, textVirtualSize, textVA, err := peSectionHeader(data, ".text")
	if err != nil {
		image.Close()
		return result, nil, nil, state, err
	}
	state.textHeaderOffset = textHeader
	state.textVirtualSize = textVirtualSize
	state.requiredTextVirtualSize = maxRVA(staffTitleCaveTextEndRVA, staffBugleTitleCaveTextEndRVA) - textVA
	result.RequiredTextVirtualSize = state.requiredTextVirtualSize
	refereeCaveBytes := data[state.refereeCaveOffset : state.refereeCaveOffset+uint32(len(staffRefereeTitleCave))]
	state.refereeCavePatched = bytes.Equal(refereeCaveBytes, staffRefereeTitleCave)
	state.refereeCaveEmpty = allZero(refereeCaveBytes)
	state.refereeCaveLegacy = len(refereeCaveBytes) >= len(staffRefereeTitleCaveLegacy) && bytes.Equal(refereeCaveBytes[:len(staffRefereeTitleCaveLegacy)], staffRefereeTitleCaveLegacy)
	patrolCaveBytes := data[state.patrolCaveOffset : state.patrolCaveOffset+uint32(len(staffPatrolTitleCave))]
	state.patrolCavePatched = bytes.Equal(patrolCaveBytes, staffPatrolTitleCave)
	state.patrolCaveEmpty = allZero(patrolCaveBytes)
	state.patrolCaveLegacy = len(patrolCaveBytes) >= len(staffPatrolTitleCaveLegacy) && bytes.Equal(patrolCaveBytes[:len(staffPatrolTitleCaveLegacy)], staffPatrolTitleCaveLegacy)
	state.streamerStringOffset, err = peRVAFileOffset(image, "QQTSection.dll", staffStreamerTitleFormatRVA, uint32(len(staffStreamerTitleString)))
	if err != nil {
		image.Close()
		return result, nil, nil, state, err
	}
	state.streamerColorDispOffset, err = peRVAFileOffset(image, "QQTSection.dll", staffStreamerColorDispRVA, uint32(len(staffStreamerColorDispatcher)))
	if err != nil {
		image.Close()
		return result, nil, nil, state, err
	}
	streamerStringBytes := data[state.streamerStringOffset : state.streamerStringOffset+uint32(len(staffStreamerTitleString))]
	state.streamerStringPatched = bytes.Equal(streamerStringBytes, staffStreamerTitleString)
	state.streamerStringEmpty = allZero(streamerStringBytes)
	// The first 主播 release wrote 波 (B2A8) instead of 播 (B2A5). Accept that
	// spelling as a pre-image so the patch corrects its own earlier output.
	state.streamerStringLegacy = bytes.Equal(streamerStringBytes, staffStreamerTitleStringLegacy)
	streamerDispBytes := data[state.streamerColorDispOffset : state.streamerColorDispOffset+uint32(len(staffStreamerColorDispatcher))]
	state.streamerColorDispPatched = bytes.Equal(streamerDispBytes, staffStreamerColorDispatcher)
	state.streamerColorDispEmpty = allZero(streamerDispBytes)
	state.streamerColorDispLegacy = bytes.Equal(streamerDispBytes, staffStreamerColorDispatcherLegacy)
	// The bugle cave sits just past the original .text raw size, inside the
	// extended .text virtual tail. peRVAFileOffset bounds by the (still-old) raw
	// size, so compute the offset directly against the section header and the
	// extended required size instead.
	bugleOwnRVA := staffBugleTitleCaveRVA - binary.LittleEndian.Uint32(data[state.textHeaderOffset+12:state.textHeaderOffset+16])
	if bugleOwnRVA > state.requiredTextVirtualSize || uint32(len(staffBugleTitleCave)) > state.requiredTextVirtualSize-bugleOwnRVA {
		image.Close()
		return result, nil, nil, state, fmt.Errorf("QQTSection 主播 bugle title cave RVA 0x%X does not fit the extended .text virtual size 0x%X", staffBugleTitleCaveRVA, state.requiredTextVirtualSize)
	}
	state.bugleCaveOffset = binary.LittleEndian.Uint32(data[state.textHeaderOffset+20:state.textHeaderOffset+24]) + bugleOwnRVA
	if state.bugleCaveOffset+uint32(len(staffBugleTitleCave)) > uint32(len(data)) {
		image.Close()
		return result, nil, nil, state, fmt.Errorf("QQTSection 主播 bugle title cave at RVA 0x%X falls outside the file", staffBugleTitleCaveRVA)
	}
	bugleCaveBytes := data[state.bugleCaveOffset : state.bugleCaveOffset+uint32(len(staffBugleTitleCave))]
	state.bugleCavePatched = bytes.Equal(bugleCaveBytes, staffBugleTitleCave)
	state.bugleCaveEmpty = allZero(bugleCaveBytes)
	if !state.refereeCavePatched && !state.refereeCaveEmpty && !state.refereeCaveLegacy {
		image.Close()
		return result, nil, nil, state, fmt.Errorf("QQTSection staff title cave at RVA 0x%X is not empty or current", staffRefereeTitleCaveRVA)
	}
	if !state.patrolCavePatched && !state.patrolCaveEmpty && !state.patrolCaveLegacy {
		image.Close()
		return result, nil, nil, state, fmt.Errorf("QQTSection staff title cave at RVA 0x%X is not empty or current", staffPatrolTitleCaveRVA)
	}
	if !state.streamerStringPatched && !state.streamerStringEmpty && !state.streamerStringLegacy {
		image.Close()
		return result, nil, nil, state, fmt.Errorf("QQTSection 主播 title string at RVA 0x%X is not empty or current", staffStreamerTitleFormatRVA)
	}
	if !state.streamerColorDispPatched && !state.streamerColorDispEmpty && !state.streamerColorDispLegacy {
		image.Close()
		return result, nil, nil, state, fmt.Errorf("QQTSection 主播 colour dispatcher at RVA 0x%X is not empty or current", staffStreamerColorDispRVA)
	}
	if !state.bugleCavePatched && !state.bugleCaveEmpty {
		// A non-empty, non-matching bugle cave in our own file-gap tail is a
		// previous build's bytes. It owns this region (no other patch writes
		// here), so overwrite it with the current cave instead of refusing the
		// re-patch -- that keeps the bugle fix editable without restoring the
		// whole DLL from client\original (which would drop the other QQTSection
		// patches: system-broadcast text and the dissolve slash command).
	}
	// The two hook sites overwrite a `push imm32` operand that carried a HIGHLOW
	// relocation; that entry must be neutralized or the loader corrupts the jmp
	// displacement on relocation. Results are read from the live bytes.
	state.patrolHookRelocNeutralized = relocEntryNeutralized(data, staffPatrolTitleHookRelocRVA)
	state.refereeHookRelocNeutralized = relocEntryNeutralized(data, staffRefereeTitleHookRelocRVA)
	state.fullyPatched = true
	for _, siteState := range state.sites {
		if !siteState.patched {
			state.fullyPatched = false
			break
		}
	}
	for _, siteState := range state.colorSites {
		if !siteState.patched {
			state.fullyPatched = false
			break
		}
	}
	for _, siteState := range state.speakerSites {
		if !siteState.patched {
			state.fullyPatched = false
			break
		}
	}
	state.fullyPatched = state.fullyPatched && state.refereeCavePatched && state.patrolCavePatched &&
		state.streamerStringPatched && state.streamerColorDispPatched &&
		state.bugleCavePatched &&
		textVirtualSize >= state.requiredTextVirtualSize &&
		state.patrolHookRelocNeutralized && state.refereeHookRelocNeutralized
	result.AlreadyPatched = state.fullyPatched
	return result, data, image, state, nil
}
