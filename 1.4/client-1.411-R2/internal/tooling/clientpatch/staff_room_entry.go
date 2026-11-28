package clientpatch

import (
	"bytes"
	"debug/pe"
	"encoding/hex"
	"fmt"
	"os"
)

// The retail room-member callback copies the new seat before RVA 0xA897,
// then optionally emits a room-entry chat line, and resumes member/UI updates
// at 0xA915. Its two staff formats are 游戏管理员 and 巡察员; the latter also
// covers the retail referee/legacy staff bits. Ordinary entry text is separate.
//
// Replace only the 16-byte initial identity dispatch. Staff skips the entire
// formatting/output block before any arguments are pushed. Ordinary identities
// go to the original ordinary-format dispatch at 0xA8DB. Neither identity data,
// member updates, nor chat/bugle badge routines is changed. The replacement has
// no absolute addresses, and covers no HIGHLOW fixup, so it needs no relocation
// edits or code cave.
const staffRoomEntryHookRVA = uint32(0xA897)

var staffRoomEntryOriginal = []byte{
	0x8B, 0x43, 0x20, // mov eax,[ebx+0x20]: entering member's identity
	0xBA, 0x00, 0x00, 0x04, 0x00, // mov edx,0x40000
	0x85, 0xC2, 0x74, 0x04, // test edx,eax; je patrol selector
	0x8B, 0xC2, 0xEB, 0x25, // mov eax,edx; jmp format selector
}

var staffRoomEntryPatched = []byte{
	0x8B, 0x43, 0x20, // mov eax,[ebx+0x20]
	0xA9, 0x06, 0x00, 0x07, 0x00, // test eax,0x70006: both native staff messages
	0x0F, 0x85, 0x70, 0x00, 0x00, 0x00, // jne 0xA915: member-update continuation
	0xEB, 0x34, // jmp 0xA8DB: preserve ordinary entry message
}

var staffRoomEntryGuards = []struct {
	rva uint32
	hex string
}{
	{0xA882, "ff750c8bcfe8a072ffff8bcfe84c79ffff85c0757e"},
	{0xA8DB, "a9060003008d4304507407685ced0510eb05684ced05108d458050ff15a03d07108b450883c40c8d55808b08" +
		"6879ffb800526a006a0250ff5118"},
	{0xA915, "8b0b3b8fe41f01007428"},
	{0xA968, "5f5e5bc9c20800"},
}

type StaffRoomEntryPatchResult struct {
	Path           string `json:"path"`
	BeforeSHA256   string `json:"before_sha256"`
	AfterSHA256    string `json:"after_sha256"`
	AlreadyPatched bool   `json:"already_patched"`
	HookRVA        string `json:"hook_rva"`
	Behavior       string `json:"behavior"`
}

func staffRoomEntryBytes(data []byte, check bool) ([]byte, bool, error) {
	image, err := pe.NewFile(bytes.NewReader(data))
	if err != nil {
		return nil, false, err
	}
	defer image.Close()
	opt, ok := image.OptionalHeader.(*pe.OptionalHeader32)
	if image.Machine != pe.IMAGE_FILE_MACHINE_I386 || !ok || opt.ImageBase != 0x10000000 {
		return nil, false, fmt.Errorf("staff room-entry patch requires retail x86 PE32 QQTSection")
	}
	for _, guard := range staffRoomEntryGuards {
		expected, e := hex.DecodeString(guard.hex)
		if e != nil {
			return nil, false, e
		}
		at, e := peRVAFileOffset(image, "QQTSection.dll", guard.rva, uint32(len(expected)))
		if e != nil {
			return nil, false, e
		}
		if !bytes.Equal(data[at:at+uint32(len(expected))], expected) {
			return nil, false, fmt.Errorf("staff room-entry continuation signature mismatch at 0x%X", guard.rva)
		}
	}
	at, err := peRVAFileOffset(image, "QQTSection.dll", staffRoomEntryHookRVA, uint32(len(staffRoomEntryOriginal)))
	if err != nil {
		return nil, false, err
	}
	current := data[at : at+uint32(len(staffRoomEntryOriginal))]
	if bytes.Equal(current, staffRoomEntryPatched) {
		return data, true, nil
	}
	if !bytes.Equal(current, staffRoomEntryOriginal) {
		return nil, false, fmt.Errorf("unknown staff room-entry dispatch at 0x%X", staffRoomEntryHookRVA)
	}
	if check {
		return nil, false, fmt.Errorf("staff room-entry announcement suppression is not installed")
	}
	out := append([]byte{}, data...)
	copy(out[at:], staffRoomEntryPatched)
	return out, false, nil
}

func patchStaffRoomEntry(path string, check bool) (StaffRoomEntryPatchResult, error) {
	result := StaffRoomEntryPatchResult{
		Path: path, HookRVA: fmt.Sprintf("0x%X", staffRoomEntryHookRVA),
		Behavior: "Suppress native patrol/net-admin room-entry help announcements; preserve ordinary entry text, member updates, identities, rights and badges.",
	}
	before, err := os.ReadFile(path)
	if err != nil {
		return result, err
	}
	result.BeforeSHA256 = sha256Hex(before)
	after, present, err := staffRoomEntryBytes(before, check)
	if err != nil {
		return result, err
	}
	result.AlreadyPatched = present
	result.AfterSHA256 = sha256Hex(after)
	if !check && !present {
		err = os.WriteFile(path, after, 0755)
	}
	return result, err
}

func PatchStaticStaffRoomEntry(path string) (StaffRoomEntryPatchResult, error) {
	return patchStaffRoomEntry(path, false)
}

func CheckStaticStaffRoomEntry(path string) (StaffRoomEntryPatchResult, error) {
	return patchStaffRoomEntry(path, true)
}
