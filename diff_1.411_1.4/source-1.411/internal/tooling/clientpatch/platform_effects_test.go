package clientpatch

import (
	"bytes"
	"debug/pe"
	"os"
	"path/filepath"
	"testing"
)

func TestPlatformEffectPatchKeepsNameplateModeAcrossMatches(t *testing.T) {
	source := filepath.Join("..", "..", "..", "build-assets", "client-no-tp", "Client.exe")
	original, err := os.ReadFile(source)
	if err != nil {
		t.Fatalf("read prepared client: %v", err)
	}
	client := filepath.Join(t.TempDir(), "Client.exe")
	if err := os.WriteFile(client, original, 0o600); err != nil {
		t.Fatalf("write test client: %v", err)
	}
	result, err := PatchStaticPlatformEffects(client)
	if err != nil {
		t.Fatalf("patch prepared client: %v", err)
	}
	if _, err := CheckStaticPlatformEffects(client); err != nil {
		t.Fatalf("verify patched client: %v", err)
	}
	found := false
	for _, hook := range result.Hooks {
		if hook.Name == "f8-nameplate-mode" {
			if hook.RVA != "0x1D302C" || hook.TargetVA != "0x1136D00" {
				t.Fatalf("unexpected F8 hook addresses: %+v", hook)
			}
			found = true
		}
	}
	if !found {
		t.Fatal("missing F8 nameplate hook")
	}
	patched, err := os.ReadFile(client)
	if err != nil {
		t.Fatalf("read patched client: %v", err)
	}
	basePE, err := pe.NewFile(bytes.NewReader(original))
	if err != nil {
		t.Fatalf("parse prepared client: %v", err)
	}
	defer basePE.Close()
	const drawBytes = 0x5D3122 - 0x5D3038
	drawOffset, err := peRVAFileOffset(basePE, "Client.exe", 0x001D3038, drawBytes)
	if err != nil {
		t.Fatalf("locate native nickname draw: %v", err)
	}
	if !bytes.Equal(original[drawOffset:drawOffset+drawBytes], patched[drawOffset:drawOffset+drawBytes]) {
		t.Fatal("F8 patch changed the native arrow, background or nickname draw instructions")
	}
	matchBegin, err := peRVAFileOffset(basePE, "Client.exe", 0x001C8253, 5)
	if err != nil {
		t.Fatalf("locate native match constructor: %v", err)
	}
	if !bytes.Equal(original[matchBegin:matchBegin+5], patched[matchBegin:matchBegin+5]) {
		t.Fatal("match constructor still hooks the F8 preference")
	}
	if platformEffectPayload[0xF01] != 0 {
		t.Fatal("F8 nameplates must start hidden")
	}
	if !bytes.Contains(platformEffectPayload[platformEffectNameplateEntryOffset:0xF00],
		[]byte{0x6A, 0x77, 0xFF, 0x15, 0xF0, 0x24, 0x86, 0x00}) {
		t.Fatal("F8 adapter no longer polls the verified GetAsyncKeyState import")
	}
}
