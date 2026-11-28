package clientpatch

import (
	"bytes"
	"debug/pe"
	"encoding/hex"
	"fmt"
	"os"
)

const (
	startTeamGateHookRVA    = uint32(0x0000CC45)
	startTeamGateSuccessRVA = uint32(0x0000CDC3)
	startTeamGateCheckRVA   = uint32(0x0000CC65)
)

var (
	startTeamGateOriginal = []byte{0x6A, 0x10, 0x89, 0x4D, 0xF8}
	startTeamGateCheck    = []byte{0x83, 0x7D, 0xF8, 0x02, 0x7D, 0x13}
)

type StartTeamGatePatchResult struct {
	Path           string `json:"path"`
	BeforeSHA256   string `json:"before_sha256"`
	AfterSHA256    string `json:"after_sha256"`
	AlreadyPatched bool   `json:"already_patched"`
	HookRVA        string `json:"hook_rva"`
	SuccessRVA     string `json:"success_rva"`
	OriginalBytes  string `json:"original_bytes"`
	PatchedBytes   string `json:"patched_bytes"`
	Behavior       string `json:"behavior"`
}

// The native Start button checks readiness before this hook, then rejects
// same-color rosters before sending START_GAME. The server owns final topology
// validation and can assign blind-box teams only after receiving that request.
func PatchStaticStartTeamGate(path string) (StartTeamGatePatchResult, error) {
	result, data, hookOffset, patched, err := inspectStaticStartTeamGate(path)
	if err != nil || patched {
		return result, err
	}
	copy(data[hookOffset:], relativeJump(startTeamGateHookRVA, startTeamGateSuccessRVA, len(startTeamGateOriginal)))
	if err := os.WriteFile(path, data, 0o755); err != nil {
		return result, fmt.Errorf("write QQTSection start-team gate patch: %w", err)
	}
	result.AfterSHA256 = sha256Hex(data)
	return result, nil
}

func CheckStaticStartTeamGate(path string) (StartTeamGatePatchResult, error) {
	result, _, _, patched, err := inspectStaticStartTeamGate(path)
	if err != nil {
		return result, err
	}
	if !patched {
		return result, fmt.Errorf("QQTSection.dll still blocks a same-color room before START_GAME")
	}
	return result, nil
}

func inspectStaticStartTeamGate(path string) (StartTeamGatePatchResult, []byte, uint32, bool, error) {
	patchedBytes := relativeJump(startTeamGateHookRVA, startTeamGateSuccessRVA, len(startTeamGateOriginal))
	result := StartTeamGatePatchResult{
		Path: path, HookRVA: fmt.Sprintf("0x%X", startTeamGateHookRVA), SuccessRVA: fmt.Sprintf("0x%X", startTeamGateSuccessRVA),
		OriginalBytes: hex.EncodeToString(startTeamGateOriginal), PatchedBytes: hex.EncodeToString(patchedBytes),
		Behavior: "keep native member-count and readiness checks; delegate room-color topology to the server so random teammates can be assigned after START_GAME",
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return result, nil, 0, false, fmt.Errorf("read QQTSection.dll: %w", err)
	}
	result.BeforeSHA256, result.AfterSHA256 = sha256Hex(data), sha256Hex(data)
	image, err := pe.NewFile(bytes.NewReader(data))
	if err != nil {
		return result, nil, 0, false, fmt.Errorf("parse QQTSection.dll: %w", err)
	}
	defer image.Close()
	if image.FileHeader.Machine != pe.IMAGE_FILE_MACHINE_I386 {
		return result, nil, 0, false, fmt.Errorf("QQTSection.dll is not x86")
	}
	hookOffset, err := peRVAFileOffset(image, "QQTSection.dll", startTeamGateHookRVA, uint32(len(startTeamGateOriginal)))
	if err != nil {
		return result, nil, 0, false, err
	}
	checkOffset, err := peRVAFileOffset(image, "QQTSection.dll", startTeamGateCheckRVA, uint32(len(startTeamGateCheck)))
	if err != nil {
		return result, nil, 0, false, err
	}
	if !bytes.Equal(data[checkOffset:checkOffset+uint32(len(startTeamGateCheck))], startTeamGateCheck) {
		return result, nil, 0, false, fmt.Errorf("QQTSection.dll team-count check differs from the reviewed layout")
	}
	hook := data[hookOffset : hookOffset+uint32(len(startTeamGateOriginal))]
	patched := bytes.Equal(hook, patchedBytes)
	if !patched && !bytes.Equal(hook, startTeamGateOriginal) {
		return result, nil, 0, false, fmt.Errorf("QQTSection.dll start-team gate signature mismatch at RVA 0x%X: %s", startTeamGateHookRVA, hex.EncodeToString(hook))
	}
	result.AlreadyPatched = patched
	return result, data, hookOffset, patched, nil
}
