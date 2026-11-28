package clientpatch

import (
	"bytes"
	"debug/pe"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
)

// Friend-list nickname projection.
//
// The friend-list roster handler (sub_100102B5, dispatched for command 162 /
// the RESPONSE_FRIENDS packet) only receives a UIN array from the server and
// builds each UI entry with sprintf("%u", uin) as the displayed name. The
// nickname the server actually pushes lives in the 0x00A5 NOTIFY_UPDATE_FRIEND
// packet, which the client stores in the *online-player-info* linked list that
// hangs off the social manager at this+0x74 (this == ebx == the social manager
// that sub_100102B5 receives as its __thiscall this). The friend-list UI only
// ever reads the entry name built locally, so it shows the UIN.
//
// Two complementary hooks fix this:
//
//  1. The two roster entry-build sites inside sub_100102B5 (Site A / Site B).
//     Each site prepares `sub_10001FD7(friendEntry)` with v15[2] = UIN and
//     v15[6] = the formatted UIN name. Right after the name is formatted the
//     patch diverts into a cave that walks the online-player-info list at
//     [ebx+0x74] looking for the node whose UIN ([node+0x10]) matches v15[2];
//     if found it copies that node's nickname ([node+0x20]) over the freshly
//     formatted UIN string. This helps the *pre-populated* case (a 0x00A5 has
//     already arrived for an online friend before the list was opened).
//
//  2. The NOTIFY_UPDATE_FRIEND handler sub_10010EBD (Site C / "projection").
//     The stock handler writes the freshly arrived nickname into the roster
//     node (node+0x20) only when the packet's online flag is 1 and only after
//     sub_10001CFD(packet+FriendUIN) accepted the friend; an offline (or
//     filtered) friend therefore keeps the UIN the roster builder formatted.
//     This hook diverts the handler right before that gate, walks the roster
//     list ([this+0x74], nodes linked through node+0) for the node whose UIN
//     ([node+0x10]) equals packet+FriendUIN, and copies the packet nickname
//     (packet+0x86, a 20-byte slot) into [node+0x20] for online *and* offline
//     friends. The rest of the handler still runs and repaints the UI.
//
// Registers for Site A/B (ebx = this): the cave only clobbers eax/ecx/edx/al/bl
// and leaves esi/edi/ebx intact so the surrounding list loops keep running.
// Registers for Site C: the cave saves/restores every register with
// pushad/popad, so the handler's own flow (ebx = this, esi = packet,
// edi = packet+0x0D) is untouched.
const (
	// Site A: builds entries from the packet UIN array (RESPONSE_FRIENDS body).
	friendNicknameFirstHookRVA   = uint32(0x000103A8)
	friendNicknameFirstCaveRVA   = uint32(0x00053500)
	friendNicknameFirstResumeRVA = uint32(0x000103B2)
	// Site B: builds entries from the local list when the online list exists.
	friendNicknameSecondHookRVA   = uint32(0x00010417)
	friendNicknameSecondCaveRVA   = uint32(0x00053580)
	friendNicknameSecondResumeRVA = uint32(0x00010421)

	// Site C: projection hook inside the NOTIFY_UPDATE_FRIEND handler
	// (sub_10010EBD). Replaces `add esp, 14h / mov ecx, ebx` (5 bytes) right
	// after the handler's debug log and before the sub_10001CFD gate, so the
	// nickname reaches the roster node for online *and* offline friends. The
	// cave re-issues the overwritten instructions and resumes at `push [esi+4]`.
	friendNicknameRefreshHookRVA   = uint32(0x00010EF2)
	friendNicknameRefreshCaveRVA   = uint32(0x00053680)
	friendNicknameRefreshResumeRVA = uint32(0x00010EF7)

	// Legacy Site C (earlier revision of this patch) jumped into the same cave
	// from the handler epilogue at 0x11035, which is only reachable when the
	// gate above already accepted the friend. Upgrading restores those eight
	// original bytes (`mov ecx,[ebp-4]` + `call sub_100024E1`).
	friendNicknameLegacyRefreshHookRVA = uint32(0x00011035)
	friendNicknameLegacyRefreshCaveRVA = uint32(0x00053680)

	// Exclusive end RVA of the cave area. The caves (0x53500..0x536B3) already
	// sit inside .text's original virtual size (VA 0x1000 + VS 0x52A40 =>
	// end 0x53A40) so this only guards against a shrunken section. It must be
	// converted to a byte size (endRVA - textVA) before being written as
	// VirtualSize -- writing the raw RVA would push .text past .rdata (VA
	// 0x54000) and make LoadLibrary reject the overlapping image.
	friendNicknameCaveTextEndRVA = uint32(0x00053700)
)

// The ten bytes overwritten at each Site A/B hook site: the prologue that
// prepares the sub_10001FD7(friendEntry) call. The cave restores them before
// resuming.
var friendNicknameHookOriginal = []byte{
	0x8D, 0x85, 0x54, 0xFF, 0xFF, 0xFF, // lea eax, [ebp-0xAC]  (v15[0])
	0x8D, 0x4B, 0x70, // lea ecx, [ebx+0x70]   (sub_10001FD7 this)
	0x50, // push eax
}

// The eight bytes the legacy Site C hook overwrote at 0x11035.
var friendNicknameLegacyRefreshOriginal = []byte{
	0x8B, 0x4D, 0xFC, // mov ecx, [ebp-4]
	0xE8, 0xA4, 0x14, 0xFF, 0xFF, // call sub_100024E1
}

// The five bytes the current Site C hook overwrites at 0x10EF2.
var friendNicknameRefreshHookOriginal = []byte{
	0x83, 0xC4, 0x14, // add esp, 14h
	0x8B, 0xCB, // mov ecx, ebx
}

type FriendNicknamePatchResult struct {
	ClientRoot     string `json:"client_root"`
	DLLPath        string `json:"dll_path"`
	BeforeSHA256   string `json:"before_sha256"`
	AfterSHA256    string `json:"after_sha256"`
	AlreadyPatched bool   `json:"already_patched"`
}

// buildFriendNicknameCave emits the diversion stub for one roster entry-build
// site (Site A / Site B). caveRVA is where the stub lives; resumeRVA is the
// call to sub_10001FD7 that originally followed the overwritten prologue.
func buildFriendNicknameCave(caveRVA, resumeRVA uint32) []byte {
	b := newX86Builder(caveRVA)
	// ebx = this (social manager). The online-info list head is at this+0x74.
	// Walk it for a node whose uin ([node+0x10]) matches v15[2] ([ebp-0xA4]) AND
	// whose name ([node+0x20]) is non-empty, then copy that name over the UIN
	// string sprintf("%u") just wrote to v15[6] ([ebp-0x94]).
	//
	// The list keeps stale duplicates with an empty/garbage name, so stopping at
	// the first uin match produced blank rows; skip empty names and keep looking.
	// esi/edi are pushed around the copy so the caller's list-walk registers are
	// preserved (an earlier revision scribbled on bl and corrupted ebx=this).
	b.emit(0x8B, 0x83, 0x74, 0x00, 0x00, 0x00) // mov eax, [ebx+0x74]
	b.emit(0x85, 0xC0)                         // test eax, eax
	b.short(0x74, "done")                      // jz done (no online list)
	b.mark("scan")
	b.emit(0x85, 0xC0)                         // test eax, eax
	b.short(0x74, "done")
	b.emit(0x8B, 0x50, 0x10)                   // mov edx, [eax+0x10]  (node UIN)
	b.emit(0x3B, 0x95, 0x5C, 0xFF, 0xFF, 0xFF) // cmp edx, [ebp-0xA4]  (v15[2] = UIN)
	b.short(0x75, "next")                      // jnz next
	b.emit(0x80, 0x78, 0x20, 0x00)             // cmp byte [eax+0x20], 0
	b.short(0x74, "next")                      // jz next (empty node name)
	b.emit(0x56)                               // push esi
	b.emit(0x57)                               // push edi
	b.emit(0x8D, 0x70, 0x20)                   // lea esi, [eax+0x20]  (node nickname)
	b.emit(0x8D, 0xBD, 0x6C, 0xFF, 0xFF, 0xFF) // lea edi, [ebp-0x94]  (v15[6])
	b.emit(0xB9, 0x40, 0x00, 0x00, 0x00)       // mov ecx, 0x40        (max 64 bytes)
	b.mark("copy")
	b.emit(0x8A, 0x06)        // mov al, [esi]
	b.emit(0x88, 0x07)        // mov [edi], al
	b.emit(0x46)              // inc esi
	b.emit(0x47)              // inc edi
	b.emit(0x84, 0xC0)        // test al, al
	b.short(0x74, "copydone") // jz copydone
	b.emit(0xE2, 0xF4)        // loop copy            (dec ecx; jnz copy)
	b.emit(0xC6, 0x07, 0x00)  // mov byte [edi], 0    (guarantee NUL terminator)
	b.mark("copydone")
	b.emit(0x5F) // pop edi
	b.emit(0x5E) // pop esi
	b.short(0xEB, "done") // jmp done
	b.mark("next")
	b.emit(0x8B, 0x00)          // mov eax, [eax]       (next node)
	b.short(0xEB, "scan")       // jmp scan
	b.mark("done")
	// Restore the overwritten prologue and resume into sub_10001FD7.
	b.emit(0x8D, 0x85, 0x54, 0xFF, 0xFF, 0xFF) // lea eax, [ebp-0xAC]
	b.emit(0x8D, 0x4B, 0x70)                   // lea ecx, [ebx+0x70]
	b.emit(0x50)                               // push eax
	b.near(0xE9, resumeRVA)                    // jmp resumeRVA
	return b.finish()
}

// buildFriendNicknameRefreshCave emits the diversion stub for the
// NOTIFY_UPDATE_FRIEND handler (Site C). caveRVA is where the stub lives;
// resumeRVA is the instruction that follows the overwritten
// `add esp, 14h; mov ecx, ebx` pair.
//
// On entry: [ebp-4] = this (the CFriendHandler), [ebp+8] = the decoded 0x00A5
// packet, ebx = this, esi = packet, edi = packet+0x0D. The nickname lives at
// packet+0x86 and FriendUIN at packet+4; the roster list hangs off this+0x74
// and each node carries its entry at node+8, i.e. the UIN at node+0x10 and the
// 20-byte display name at node+0x20.
func buildFriendNicknameRefreshCave(caveRVA, resumeRVA uint32) []byte {
	b := newX86Builder(caveRVA)
	b.emit(0x60)             // pushad (the whole handler keeps running afterwards)
	b.emit(0x8B, 0x4D, 0xFC) // mov ecx, [ebp-4]      (this)
	b.emit(0x85, 0xC9)       // test ecx, ecx
	b.short(0x74, "done")    // jz done
	b.emit(0x8B, 0x41, 0x74) // mov eax, [ecx+0x74]   (first roster node)
	b.emit(0x8B, 0x75, 0x08) // mov esi, [ebp+8]      (packet)
	b.emit(0x8B, 0x56, 0x04) // mov edx, [esi+4]      (FriendUIN)
	b.mark("scan")
	b.emit(0x85, 0xC0)       // test eax, eax
	b.short(0x74, "done")    // jz done
	b.emit(0x39, 0x50, 0x10) // cmp [eax+0x10], edx   (node UIN vs FriendUIN)
	b.short(0x74, "found")   // jz found
	b.emit(0x8B, 0x00)       // mov eax, [eax]        (next node)
	b.short(0xEB, "scan")    // jmp scan
	b.mark("found")
	b.emit(0x8D, 0xB6, 0x86, 0x00, 0x00, 0x00) // lea esi, [esi+0x86] (nickname)
	b.emit(0x80, 0x3E, 0x00)                   // cmp byte [esi], 0
	b.short(0x74, "done")                      // jz done (never blank a known name)
	b.emit(0x8D, 0x78, 0x20)                   // lea edi, [eax+0x20] (node name)
	b.emit(0x33, 0xC9)                         // xor ecx, ecx
	b.mark("copy")
	b.emit(0x8A, 0x14, 0x0E) // mov dl, [esi+ecx]
	b.emit(0x88, 0x14, 0x0F) // mov [edi+ecx], dl
	b.emit(0x41)             // inc ecx
	b.emit(0x84, 0xD2)       // test dl, dl
	b.short(0x74, "done")    // jz done (NUL copied)
	b.emit(0x83, 0xF9, 0x14) // cmp ecx, 20   (FriendNicknameSlotSize)
	b.short(0x72, "copy")    // jb copy
	b.emit(0xC6, 0x47, 0x13, 0x00) // mov byte [edi+19], 0
	b.mark("done")
	b.emit(0x61)               // popad
	b.emit(0x83, 0xC4, 0x14)   // add esp, 14h   (restore overwritten prologue)
	b.emit(0x8B, 0xCB)         // mov ecx, ebx
	b.near(0xE9, resumeRVA)    // jmp resumeRVA
	return b.finish()
}

// PatchStaticFriendNickname writes the nickname-projection cave into
// QQTSection.dll in-place. It is idempotent: if every hook site and every cave
// already matches it returns without modifying the file. It also supports a
// non-destructive upgrade from the earlier 2-hook version (Site A/B) by adding
// the Site C refresh hook when the older hooks are already present.
func PatchStaticFriendNickname(clientRoot string) (FriendNicknamePatchResult, error) {
	result := FriendNicknamePatchResult{
		ClientRoot: clientRoot,
		DLLPath:    filepath.Join(clientRoot, "QQTSection.dll"),
	}
	data, err := os.ReadFile(result.DLLPath)
	if err != nil {
		return result, fmt.Errorf("read QQTSection.dll: %w", err)
	}
	result.BeforeSHA256 = sha256Hex(data)
	image, err := pe.NewFile(bytes.NewReader(data))
	if err != nil {
		return result, fmt.Errorf("parse QQTSection.dll: %w", err)
	}
	if image.FileHeader.Machine != pe.IMAGE_FILE_MACHINE_I386 {
		image.Close()
		return result, fmt.Errorf("QQTSection.dll is not x86")
	}

	firstCave := buildFriendNicknameCave(friendNicknameFirstCaveRVA, friendNicknameFirstResumeRVA)
	secondCave := buildFriendNicknameCave(friendNicknameSecondCaveRVA, friendNicknameSecondResumeRVA)
	refreshCave := buildFriendNicknameRefreshCave(friendNicknameRefreshCaveRVA, friendNicknameRefreshResumeRVA)

	firstHookOffset, err := peRVAFileOffset(image, "QQTSection.dll", friendNicknameFirstHookRVA, uint32(len(friendNicknameHookOriginal)))
	if err != nil {
		image.Close()
		return result, err
	}
	secondHookOffset, err := peRVAFileOffset(image, "QQTSection.dll", friendNicknameSecondHookRVA, uint32(len(friendNicknameHookOriginal)))
	if err != nil {
		image.Close()
		return result, err
	}
	refreshHookOffset, err := peRVAFileOffset(image, "QQTSection.dll", friendNicknameRefreshHookRVA, 5)
	if err != nil {
		image.Close()
		return result, err
	}
	firstCaveOffset, err := peRVAFileOffset(image, "QQTSection.dll", friendNicknameFirstCaveRVA, uint32(len(firstCave)))
	if err != nil {
		image.Close()
		return result, err
	}
	secondCaveOffset, err := peRVAFileOffset(image, "QQTSection.dll", friendNicknameSecondCaveRVA, uint32(len(secondCave)))
	if err != nil {
		image.Close()
		return result, err
	}
	refreshCaveOffset, err := peRVAFileOffset(image, "QQTSection.dll", friendNicknameRefreshCaveRVA, uint32(len(refreshCave)))
	if err != nil {
		image.Close()
		return result, err
	}
	legacyOffset, err := peRVAFileOffset(image, "QQTSection.dll", friendNicknameLegacyRefreshHookRVA, uint32(len(friendNicknameLegacyRefreshOriginal)))
	if err != nil {
		image.Close()
		return result, err
	}

	// Drop the legacy Site C diversion before the idempotency check: it hooked
	// the handler epilogue, which is only reached after the sub_10001CFD gate,
	// so it never projected anything for the friends this patch targets.
	restoredLegacy := false
	if data[legacyOffset] == 0xE9 {
		if !bytes.Equal(data[legacyOffset:legacyOffset+5],
			relativeJump(friendNicknameLegacyRefreshHookRVA, friendNicknameLegacyRefreshCaveRVA, 5)) {
			image.Close()
			return result, fmt.Errorf("QQTSection.dll legacy friend-nickname hook site is occupied by another patch")
		}
		copy(data[legacyOffset:], friendNicknameLegacyRefreshOriginal)
		restoredLegacy = true
	}

	firstHookPatched := bytes.Equal(data[firstHookOffset:firstHookOffset+uint32(len(friendNicknameHookOriginal))],
		relativeJump(friendNicknameFirstHookRVA, friendNicknameFirstCaveRVA, len(friendNicknameHookOriginal)))
	secondHookPatched := bytes.Equal(data[secondHookOffset:secondHookOffset+uint32(len(friendNicknameHookOriginal))],
		relativeJump(friendNicknameSecondHookRVA, friendNicknameSecondCaveRVA, len(friendNicknameHookOriginal)))
	refreshHookPatched := bytes.Equal(data[refreshHookOffset:refreshHookOffset+5],
		relativeJump(friendNicknameRefreshHookRVA, friendNicknameRefreshCaveRVA, 5))
	firstCavePatched := bytes.Equal(data[firstCaveOffset:firstCaveOffset+uint32(len(firstCave))], firstCave)
	secondCavePatched := bytes.Equal(data[secondCaveOffset:secondCaveOffset+uint32(len(secondCave))], secondCave)
	refreshCavePatched := bytes.Equal(data[refreshCaveOffset:refreshCaveOffset+uint32(len(refreshCave))], refreshCave)

	allPatched := firstHookPatched && secondHookPatched && firstCavePatched && secondCavePatched && refreshHookPatched && refreshCavePatched
	if allPatched && !restoredLegacy {
		result.AlreadyPatched = true
		result.AfterSHA256 = result.BeforeSHA256
		image.Close()
		return result, nil
	}
	// A hook byte that is already a jump but not ours means a different patch
	// occupies the site; refuse rather than clobber it. The cave regions are
	// scratch space inside .text's zero padding and can always be overwritten,
	// so a stale cave body (e.g. an older revision) is fine.
	foreign := (data[firstHookOffset] == 0xE9 && !firstHookPatched) ||
		(data[secondHookOffset] == 0xE9 && !secondHookPatched) ||
		(data[refreshHookOffset] == 0xE9 && !refreshHookPatched)
	if foreign {
		image.Close()
		return result, fmt.Errorf("QQTSection.dll friend-nickname hook site is occupied by another patch")
	}

	copy(data[firstHookOffset:], relativeJump(friendNicknameFirstHookRVA, friendNicknameFirstCaveRVA, len(friendNicknameHookOriginal)))
	copy(data[secondHookOffset:], relativeJump(friendNicknameSecondHookRVA, friendNicknameSecondCaveRVA, len(friendNicknameHookOriginal)))
	copy(data[refreshHookOffset:], relativeJump(friendNicknameRefreshHookRVA, friendNicknameRefreshCaveRVA, 5))
	copy(data[firstCaveOffset:], firstCave)
	copy(data[secondCaveOffset:], secondCave)
	copy(data[refreshCaveOffset:], refreshCave)

	header, currentTextVirtualSize, textVA, err := peSectionHeader(data, ".text")
	if err != nil {
		image.Close()
		return result, err
	}
	// VirtualSize is a byte count relative to the section start, so the
	// required size is (endRVA - VA), never the absolute RVA.
	requiredTextVirtualSize := friendNicknameCaveTextEndRVA - textVA
	if currentTextVirtualSize < requiredTextVirtualSize {
		binary.LittleEndian.PutUint32(data[header+8:header+12], requiredTextVirtualSize)
	}
	if err := os.WriteFile(result.DLLPath, data, 0o755); err != nil {
		image.Close()
		return result, fmt.Errorf("write QQTSection friend-nickname patch: %w", err)
	}
	result.AfterSHA256 = sha256Hex(data)
	image.Close()
	return result, nil
}

// CheckStaticFriendNickname verifies the patch is fully applied.
func CheckStaticFriendNickname(clientRoot string) (FriendNicknamePatchResult, error) {
	result := FriendNicknamePatchResult{
		ClientRoot: clientRoot,
		DLLPath:    filepath.Join(clientRoot, "QQTSection.dll"),
	}
	data, err := os.ReadFile(result.DLLPath)
	if err != nil {
		return result, fmt.Errorf("read QQTSection.dll: %w", err)
	}
	image, err := pe.NewFile(bytes.NewReader(data))
	if err != nil {
		return result, fmt.Errorf("parse QQTSection.dll: %w", err)
	}
	defer image.Close()

	firstCave := buildFriendNicknameCave(friendNicknameFirstCaveRVA, friendNicknameFirstResumeRVA)
	secondCave := buildFriendNicknameCave(friendNicknameSecondCaveRVA, friendNicknameSecondResumeRVA)
	refreshCave := buildFriendNicknameRefreshCave(friendNicknameRefreshCaveRVA, friendNicknameRefreshResumeRVA)

	firstHookOffset, err := peRVAFileOffset(image, "QQTSection.dll", friendNicknameFirstHookRVA, uint32(len(friendNicknameHookOriginal)))
	if err != nil {
		return result, err
	}
	secondHookOffset, err := peRVAFileOffset(image, "QQTSection.dll", friendNicknameSecondHookRVA, uint32(len(friendNicknameHookOriginal)))
	if err != nil {
		return result, err
	}
	refreshHookOffset, err := peRVAFileOffset(image, "QQTSection.dll", friendNicknameRefreshHookRVA, 5)
	if err != nil {
		return result, err
	}
	firstCaveOffset, err := peRVAFileOffset(image, "QQTSection.dll", friendNicknameFirstCaveRVA, uint32(len(firstCave)))
	if err != nil {
		return result, err
	}
	secondCaveOffset, err := peRVAFileOffset(image, "QQTSection.dll", friendNicknameSecondCaveRVA, uint32(len(secondCave)))
	if err != nil {
		return result, err
	}
	refreshCaveOffset, err := peRVAFileOffset(image, "QQTSection.dll", friendNicknameRefreshCaveRVA, uint32(len(refreshCave)))
	if err != nil {
		return result, err
	}
	legacyOffset, err := peRVAFileOffset(image, "QQTSection.dll", friendNicknameLegacyRefreshHookRVA, uint32(len(friendNicknameLegacyRefreshOriginal)))
	if err != nil {
		return result, err
	}

	firstHookPatched := bytes.Equal(data[firstHookOffset:firstHookOffset+uint32(len(friendNicknameHookOriginal))],
		relativeJump(friendNicknameFirstHookRVA, friendNicknameFirstCaveRVA, len(friendNicknameHookOriginal)))
	secondHookPatched := bytes.Equal(data[secondHookOffset:secondHookOffset+uint32(len(friendNicknameHookOriginal))],
		relativeJump(friendNicknameSecondHookRVA, friendNicknameSecondCaveRVA, len(friendNicknameHookOriginal)))
	refreshHookPatched := bytes.Equal(data[refreshHookOffset:refreshHookOffset+5],
		relativeJump(friendNicknameRefreshHookRVA, friendNicknameRefreshCaveRVA, 5))
	firstCavePatched := bytes.Equal(data[firstCaveOffset:firstCaveOffset+uint32(len(firstCave))], firstCave)
	secondCavePatched := bytes.Equal(data[secondCaveOffset:secondCaveOffset+uint32(len(secondCave))], secondCave)
	refreshCavePatched := bytes.Equal(data[refreshCaveOffset:refreshCaveOffset+uint32(len(refreshCave))], refreshCave)
	// The superseded epilogue hook must be gone again, otherwise an upgraded
	// DLL would still divert the handler a second time.
	legacyRestored := bytes.Equal(data[legacyOffset:legacyOffset+uint32(len(friendNicknameLegacyRefreshOriginal))],
		friendNicknameLegacyRefreshOriginal)

	if !(firstHookPatched && secondHookPatched && firstCavePatched && secondCavePatched && refreshHookPatched && refreshCavePatched && legacyRestored) {
		return result, fmt.Errorf("QQTSection.dll friend-nickname patch is not fully applied")
	}
	result.AlreadyPatched = true
	return result, nil
}
