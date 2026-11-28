package clientpatch

import (
	"bytes"
	"debug/pe"
	"encoding/hex"
	"fmt"
	"os"
)

// Server 0x009B refresh already includes persisted pickup rewards. Retail cleanup
// adds actor+0x39c again through CGameData::UpdateQQTMoney, inflating the local
// wallet if refresh arrived first. Skip only that prediction and pop its argument.
// Pickup receipts, result points and all other wallet operations are unchanged.
const settlementWalletHookRVA = uint32(0x1A2D98)

var settlementWalletOriginal = []byte{0xff, 0x50, 0x4c}
var settlementWalletPatched = []byte{0x83, 0xc4, 0x04}
var settlementWalletGuards = []struct {
	rva uint32
	hex string
}{
	{0x1A2D53, "83bed0070000000f84e100000083bee06e0500030f84d4000000"},
	{0x1A2D6D, "8b8ed4070000668b872803000003cb50e8411fe6ff84c00f84b7000000"},
	{0x1A2D8A, "8b8ed0070000ffb79c0300008b01"},
	{0x1A2D9B, "a104af7f0033db8d55e8895de88b08526808a9790050ff5114"},
}

type SettlementWalletPatchResult struct {
	MetadataPath   string `json:"metadata_path,omitempty"`
	MetadataSHA256 string `json:"metadata_sha256,omitempty"`
	Path           string `json:"path"`
	BeforeSHA256   string `json:"before_sha256"`
	AfterSHA256    string `json:"after_sha256"`
	AlreadyPatched bool   `json:"already_patched"`
	HookRVA        string `json:"hook_rva"`
	Behavior       string `json:"behavior"`
}

func settlementWalletBytes(data []byte, check bool) ([]byte, bool, error) {
	image, err := pe.NewFile(bytes.NewReader(data))
	if err != nil {
		return nil, false, err
	}
	defer image.Close()
	opt, ok := image.OptionalHeader.(*pe.OptionalHeader32)
	if image.Machine != pe.IMAGE_FILE_MACHINE_I386 || !ok || opt.ImageBase != 0x00400000 {
		return nil, false, fmt.Errorf("settlement wallet patch requires retail x86 PE32 Client")
	}
	for _, guard := range settlementWalletGuards {
		expected, e := hex.DecodeString(guard.hex)
		if e != nil {
			return nil, false, e
		}
		at, e := peRVAFileOffset(image, "Client.exe", guard.rva, uint32(len(expected)))
		if e != nil {
			return nil, false, e
		}
		if !bytes.Equal(data[at:at+uint32(len(expected))], expected) {
			return nil, false, fmt.Errorf("settlement wallet continuation signature mismatch at 0x%X", guard.rva)
		}
	}
	at, err := peRVAFileOffset(image, "Client.exe", settlementWalletHookRVA, uint32(len(settlementWalletOriginal)))
	if err != nil {
		return nil, false, err
	}
	current := data[at : at+uint32(len(settlementWalletOriginal))]
	if bytes.Equal(current, settlementWalletPatched) {
		return data, true, nil
	}
	if !bytes.Equal(current, settlementWalletOriginal) {
		return nil, false, fmt.Errorf("unknown settlement wallet dispatch at 0x%X", settlementWalletHookRVA)
	}
	if check {
		return nil, false, fmt.Errorf("settlement wallet server-authoritative wallet is not installed")
	}
	out := append([]byte{}, data...)
	copy(out[at:], settlementWalletPatched)
	return out, false, nil
}

func patchSettlementWallet(path string, check bool) (SettlementWalletPatchResult, error) {
	result := SettlementWalletPatchResult{
		Path: path, HookRVA: fmt.Sprintf("0x%X", settlementWalletHookRVA),
		Behavior: "Use server absolute balance; skip redundant local match-end coin addition. Requires server settlement 0x009B refresh.",
	}
	before, err := os.ReadFile(path)
	if err != nil {
		return result, err
	}
	result.BeforeSHA256 = sha256Hex(before)
	after, present, err := settlementWalletBytes(before, check)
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

func PatchStaticSettlementWallet(path string) (SettlementWalletPatchResult, error) {
	return patchSettlementWallet(path, false)
}

func CheckStaticSettlementWallet(path string) (SettlementWalletPatchResult, error) {
	return patchSettlementWallet(path, true)
}
