package clientpatch

import (
	"bytes"
	"debug/pe"
	"encoding/hex"
	"fmt"
	"os"
)

// The section chat input (QQTSection, caller near RVA 0x24DC8) feeds every line
// through a slash-command parser. When the parser recognizes no native command
// the caller walks an alias/validator path that ends in the "输入无效命令"
// popup and the text is never sent. That blocks the server-side staff command
// "/解散房间 <id>", which must reach the server as an ordinary REQUEST_SECTION_CHAT.
//
// The dispatch has two sites that must both be rerouted:
//
//  1. RVA 0x24E07 — the legacy id==0 branch. The decision there is:
//
//	39 BD D8 F7 FF FF    cmp dword ptr [ebp-0x828],edi   ; parsed command id
//	75 47                jne 0x24E56                      ; known -> native
//	                     ; fallthrough: id==0 -> "输入无效命令" validator
//
//	Patched to:
//
//	0F 84 87 00 00 00    je 0x24E94                        ; id==0 -> chat
//	EB 47                jmp 0x24E56                       ; known -> native
//
//  2. RVA 0x24E66 — the real recognition-failure branch. The released 0x24E07
//     replacement removes the id comparison and reuses the parser-return
//     flags (nonzero for any slash line, including one with command id zero).
//     Thus an unknown command still reaches the native block at 0x24E56,
//     which calls the command handler (0x10001212). When that
//     returns 0 (command not recognized) the validator proceeds to the
//     "输入无效命令" popup. The decision is:
//
//	85 C0                test eax,eax
//	75 7A                jne 0x24EE2                       ; recognized -> ok
//	                     ; fallthrough: eax==0 -> popup
//
//	Patched to:
//
//	85 C0                test eax,eax
//	75 7A                jne 0x24EE2                       ; recognized -> done
//	EB 2A                jmp 0x24E94                       ; unrecognized -> chat
//	90 90 90 90          nop                              ; replaced mov ecx
//
// The first released patch only changed jne to je. Its recognized case fell
// through into the error renderer, so successful /kinchat off printed
// "输入无效命令" each time the spectator source started. Accept that released
// form during migration, but never regard it as an already-correct patch.
//
// Both reroutes land on the ordinary-chat send at 0x24E94 — the exact path a
// line with no leading slash already takes — so the send buffer (esi = session,
// [ebp+0x8] = the typed text) is in a proven-good state there. Native commands
// keep their native execution when the recognizer returns non-zero.
type staffDissolveCommandPatchSite struct {
	rva      uint32
	original []byte
	patched  []byte
	legacy   []byte
}

var staffDissolveCommandSites = []staffDissolveCommandPatchSite{
	{
		rva:      0x00024E07,
		original: []byte{0x39, 0xBD, 0xD8, 0xF7, 0xFF, 0xFF, 0x75, 0x47},
		patched:  []byte{0x0F, 0x84, 0x87, 0x00, 0x00, 0x00, 0xEB, 0x47},
	},
	{
		rva:      0x00024E66,
		original: []byte{0x75, 0x7A, 0x8B, 0x8E, 0x58, 0xC5, 0x00, 0x00},
		patched:  []byte{0x75, 0x7A, 0xEB, 0x2A, 0x90, 0x90, 0x90, 0x90},
		legacy:   []byte{0x74, 0x2C, 0x8B, 0x8E, 0x58, 0xC5, 0x00, 0x00},
	},
}

type StaffDissolveCommandPatchResult struct {
	Path           string                                `json:"path"`
	BeforeSHA256   string                                `json:"before_sha256"`
	AfterSHA256    string                                `json:"after_sha256"`
	AlreadyPatched bool                                  `json:"already_patched"`
	HookRVA        string                                `json:"hook_rva"`
	OriginalBytes  string                                `json:"original_bytes"`
	PatchedBytes   string                                `json:"patched_bytes"`
	Behavior       string                                `json:"behavior"`
	Sites          []StaffDissolveCommandPatchSiteResult `json:"sites"`
}

type StaffDissolveCommandPatchSiteResult struct {
	HookRVA       string `json:"hook_rva"`
	OriginalBytes string `json:"original_bytes"`
	PatchedBytes  string `json:"patched_bytes"`
	Patched       bool   `json:"patched"`
}

// PatchStaticStaffDissolveCommand lets unrecognized slash commands fall through
// to the ordinary section-chat send, so the server can intercept
// "/解散房间 <id>" itself.
func PatchStaticStaffDissolveCommand(path string) (StaffDissolveCommandPatchResult, error) {
	result, data, image, states, err := inspectStaticStaffDissolveCommand(path)
	if err != nil {
		return result, err
	}
	defer image.Close()
	allPatched := true
	for i, state := range states {
		if state.patched {
			continue
		}
		copy(data[state.offset:], staffDissolveCommandSites[i].patched)
		allPatched = false
	}
	if !allPatched {
		if err := os.WriteFile(path, data, 0o755); err != nil {
			return result, fmt.Errorf("write QQTSection staff dissolve patch: %w", err)
		}
	}
	result.AfterSHA256 = sha256Hex(data)
	result.AlreadyPatched = allPatched
	return result, nil
}

func CheckStaticStaffDissolveCommand(path string) (StaffDissolveCommandPatchResult, error) {
	result, _, image, states, err := inspectStaticStaffDissolveCommand(path)
	if err != nil {
		return result, err
	}
	defer image.Close()
	for i, state := range states {
		if !state.patched {
			return result, fmt.Errorf("QQTSection.dll staff dissolve command patch is not installed (site 0x%X)", staffDissolveCommandSites[i].rva)
		}
	}
	return result, nil
}

type staffDissolveCommandPatchState struct {
	offset  uint32
	patched bool
}

func inspectStaticStaffDissolveCommand(path string) (StaffDissolveCommandPatchResult, []byte, *pe.File, []staffDissolveCommandPatchState, error) {
	result := StaffDissolveCommandPatchResult{
		Path:          path,
		HookRVA:       fmt.Sprintf("0x%X", staffDissolveCommandSites[0].rva),
		OriginalBytes: hex.EncodeToString(staffDissolveCommandSites[0].original),
		PatchedBytes:  hex.EncodeToString(staffDissolveCommandSites[0].patched),
		Behavior:      "forward unknown slash commands to ordinary section chat; retain the successful native-command exit so /kinchat off does not print 输入无效命令; migrate the earlier fallthrough patch without changing server permissions",
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return result, nil, nil, nil, fmt.Errorf("read QQTSection.dll: %w", err)
	}
	result.BeforeSHA256, result.AfterSHA256 = sha256Hex(data), sha256Hex(data)
	image, err := pe.NewFile(bytes.NewReader(data))
	if err != nil {
		return result, nil, nil, nil, fmt.Errorf("parse QQTSection.dll: %w", err)
	}
	if image.FileHeader.Machine != pe.IMAGE_FILE_MACHINE_I386 {
		image.Close()
		return result, nil, nil, nil, fmt.Errorf("QQTSection.dll is not x86")
	}
	states := make([]staffDissolveCommandPatchState, 0, len(staffDissolveCommandSites))
	for _, site := range staffDissolveCommandSites {
		offset, err := peRVAFileOffset(image, "QQTSection.dll", site.rva, uint32(len(site.original)))
		if err != nil {
			image.Close()
			return result, nil, nil, nil, err
		}
		current := data[offset : offset+uint32(len(site.original))]
		if !bytes.Equal(current, site.original) && !bytes.Equal(current, site.patched) && !bytes.Equal(current, site.legacy) {
			image.Close()
			return result, nil, nil, nil, fmt.Errorf("QQTSection slash-command dispatch signature mismatch at RVA 0x%X: %s", site.rva, hex.EncodeToString(current))
		}
		patched := bytes.Equal(current, site.patched)
		states = append(states, staffDissolveCommandPatchState{offset: offset, patched: patched})
		result.Sites = append(result.Sites, StaffDissolveCommandPatchSiteResult{
			HookRVA:       fmt.Sprintf("0x%X", site.rva),
			OriginalBytes: hex.EncodeToString(site.original),
			PatchedBytes:  hex.EncodeToString(site.patched),
			Patched:       patched,
		})
	}
	return result, data, image, states, nil
}
