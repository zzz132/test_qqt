package clientpatch

import (
	"bytes"
	"debug/pe"
	"encoding/hex"
	"fmt"
	"os"
)

// The section chat consumer (QQTSection!FUN_1002b1fa, reached through the
// incremental-link thunk at RVA 0x247D from both the ordinary chat path and the
// bugle path) splits every message at the three-byte GBK marker "说:" and draws
// the parts as "<name><text starting at the marker>". When the marker is
// absent -- which is exactly how a server-authored broadcast arrives -- the
// fallback branch materializes the literal sentinel name "说:" and the rendered
// line grows a stray "说:" prefix:
//
//	BE 88 EA 05 10    mov esi,0x1005EA88    ; offset "说:"
//
// Pointing the same register one byte later (0x1005EA8B) selects the NUL that
// terminates that literal, so the fallback copies an empty name and the raw
// message text renders verbatim. Ordinary player messages always carry
// "<name>说:" and take the normal split branch, so they are unaffected.
const (
	systemBroadcastTextRVA     = uint32(0x0002B263)
	systemBroadcastTextPatchedLastByte = 0x8B // 0x1005EA88 ("说:") -> 0x1005EA8B ("" NUL)
)

var systemBroadcastTextOriginal = []byte{
	0xBE, 0x88, 0xEA, 0x05, 0x10, // mov esi,0x1005EA88
}

var systemBroadcastTextPatched = []byte{
	0xBE, 0x8B, 0xEA, 0x05, 0x10, // mov esi,0x1005EA8B
}

type SystemBroadcastTextPatchResult struct {
	Path           string `json:"path"`
	BeforeSHA256   string `json:"before_sha256"`
	AfterSHA256    string `json:"after_sha256"`
	AlreadyPatched bool   `json:"already_patched"`
	HookRVA        string `json:"hook_rva"`
	OriginalBytes  string `json:"original_bytes"`
	PatchedBytes   string `json:"patched_bytes"`
	Behavior       string `json:"behavior"`
}

// PatchStaticSystemBroadcastText removes the sentinel "说:" sender from
// QQTSection's no-marker chat fallback, so server-authored section broadcasts
// (lobby lines and the bugle banner alike) render their text verbatim.
func PatchStaticSystemBroadcastText(path string) (SystemBroadcastTextPatchResult, error) {
	result, data, image, state, err := inspectStaticSystemBroadcastText(path)
	if err != nil {
		return result, err
	}
	defer image.Close()
	if state.patched {
		return result, nil
	}
	data[state.offset+1] = systemBroadcastTextPatchedLastByte
	if err := os.WriteFile(path, data, 0o755); err != nil {
		return result, fmt.Errorf("write QQTSection system broadcast patch: %w", err)
	}
	result.AfterSHA256 = sha256Hex(data)
	return result, nil
}

func CheckStaticSystemBroadcastText(path string) (SystemBroadcastTextPatchResult, error) {
	result, _, image, state, err := inspectStaticSystemBroadcastText(path)
	if err != nil {
		return result, err
	}
	defer image.Close()
	if !state.patched {
		return result, fmt.Errorf("QQTSection.dll system broadcast patch is not installed")
	}
	return result, nil
}

type systemBroadcastTextPatchState struct {
	offset  uint32
	patched bool
}

func inspectStaticSystemBroadcastText(path string) (SystemBroadcastTextPatchResult, []byte, *pe.File, systemBroadcastTextPatchState, error) {
	result := SystemBroadcastTextPatchResult{
		Path:          path,
		HookRVA:       fmt.Sprintf("0x%X", systemBroadcastTextRVA),
		OriginalBytes: hex.EncodeToString(systemBroadcastTextOriginal),
		PatchedBytes:  hex.EncodeToString(systemBroadcastTextPatched),
		Behavior:      "point QQTSection!FUN_1002b1fa's no-marker fallback sender at the NUL after \"说:\" so server-authored section chat lines render without a stray 说: prefix; ordinary player chat keeps its native split rendering",
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return result, nil, nil, systemBroadcastTextPatchState{}, fmt.Errorf("read QQTSection.dll: %w", err)
	}
	result.BeforeSHA256, result.AfterSHA256 = sha256Hex(data), sha256Hex(data)
	image, err := pe.NewFile(bytes.NewReader(data))
	if err != nil {
		return result, nil, nil, systemBroadcastTextPatchState{}, fmt.Errorf("parse QQTSection.dll: %w", err)
	}
	if image.FileHeader.Machine != pe.IMAGE_FILE_MACHINE_I386 {
		image.Close()
		return result, nil, nil, systemBroadcastTextPatchState{}, fmt.Errorf("QQTSection.dll is not x86")
	}
	offset, err := peRVAFileOffset(image, "QQTSection.dll", systemBroadcastTextRVA, uint32(len(systemBroadcastTextOriginal)))
	if err != nil {
		image.Close()
		return result, nil, nil, systemBroadcastTextPatchState{}, err
	}
	current := data[offset : offset+uint32(len(systemBroadcastTextOriginal))]
	if !bytes.Equal(current, systemBroadcastTextOriginal) && !bytes.Equal(current, systemBroadcastTextPatched) {
		image.Close()
		return result, nil, nil, systemBroadcastTextPatchState{}, fmt.Errorf("QQTSection section-chat fallback signature mismatch at RVA 0x%X: %s", systemBroadcastTextRVA, hex.EncodeToString(current))
	}
	patched := bytes.Equal(current, systemBroadcastTextPatched)
	result.AlreadyPatched = patched
	return result, data, image, systemBroadcastTextPatchState{
		offset:  offset,
		patched: patched,
	}, nil
}
