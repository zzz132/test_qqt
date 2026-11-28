package clientpatch

import (
	"bytes"
	"debug/pe"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func TestPatchedFrameRateContext(t *testing.T) {
	patched := patchedFrameRateContext()
	if bytes.Equal(patched, legacyRenderThrottleContext) {
		t.Fatal("frame-rate patch did not change the legacy throttle")
	}
	compare := legacyRenderThrottleCompareRVA - legacyRenderThrottleContextRVA
	if patched[compare] != 0 {
		t.Fatalf("render threshold = %d, want 0", patched[compare])
	}
	if got := patched[legacyRenderThrottleBranchRVA-legacyRenderThrottleContextRVA]; got != 0x72 {
		t.Fatalf("elapsed tick branch = 0x%X, want unsigned JB (0x72)", got)
	}
	target := legacyRenderThrottleTargetRVA - legacyRenderThrottleContextRVA
	if got, want := patched[target:target+4], []byte{0, 0, 0, 0}; !bytes.Equal(got, want) {
		t.Fatalf("render wait target = % X, want % X", got, want)
	}
	if len(frameRatePatchHex()) != len(patched)*2 {
		t.Fatal("hex report length does not match patch length")
	}
}

func TestFrameRateThrottleRecognizesOnlyKnownVersions(t *testing.T) {
	image := &pe.File{Sections: []*pe.Section{{SectionHeader: pe.SectionHeader{
		VirtualAddress: legacyRenderThrottleContextRVA, Size: uint32(len(legacyRenderThrottleContext)),
		Characteristics: pe.IMAGE_SCN_MEM_EXECUTE,
	}}}}
	for _, input := range []struct {
		name    string
		code    []byte
		patched bool
	}{
		{"native", legacyRenderThrottleContext, false},
		{"previous-1ms", previousFrameRateContext(), false},
		{"previous-0ms-signed", previousSignedFrameRateContext(), false},
		{"unsigned", patchedFrameRateContext(), true},
	} {
		t.Run(input.name, func(t *testing.T) {
			var result FrameRatePatchResult
			_, code, patched, err := inspectFrameRateThrottle(input.code, image, &result)
			if err != nil || patched != input.patched || !bytes.Equal(code, patchedFrameRateContext()) {
				t.Fatalf("inspect patched=%v err=%v", patched, err)
			}
		})
	}
	unknown := previousSignedFrameRateContext()
	unknown[4] = 0x73
	if _, _, _, err := inspectFrameRateThrottle(unknown, image, &FrameRatePatchResult{}); err == nil {
		t.Fatal("accepted an unknown throttle instruction sequence")
	}
}

func TestStaticFrameRatePatchUpgradesSignedThrottle(t *testing.T) {
	source := filepath.Join("..", "..", "..", "build-assets", "client-no-tp", "Client.exe")
	data, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "Client.exe")
	if err := os.WriteFile(target, data, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := PatchStaticPlatformEffects(target); err != nil {
		t.Fatal(err)
	}
	if _, err := PatchStaticFrameRate(target); err != nil {
		t.Fatal(err)
	}
	image, err := pe.Open(target)
	if err != nil {
		t.Fatal(err)
	}
	offset, err := peRVAFileOffset(image, "Client.exe", legacyRenderThrottleBranchRVA, 1)
	image.Close()
	if err != nil {
		t.Fatal(err)
	}
	data, err = os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	data[offset] = 0x7C // emulate the released zero-wait patch with signed JL
	if err := os.WriteFile(target, data, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := CheckStaticFrameRate(target); err == nil {
		t.Fatal("release checker accepted the previous signed throttle")
	}
	upgraded, err := PatchStaticFrameRate(target)
	if err != nil || upgraded.AlreadyPatched {
		t.Fatalf("upgrade result=%+v err=%v", upgraded, err)
	}
	after, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	data[offset] = 0x72
	if !bytes.Equal(after, data) {
		t.Fatal("signed-throttle upgrade changed unrelated client bytes")
	}
	if _, err := CheckStaticFrameRate(target); err != nil {
		t.Fatal(err)
	}
	again, err := PatchStaticFrameRate(target)
	if err != nil || !again.AlreadyPatched || again.BeforeSHA256 != upgraded.AfterSHA256 || again.BeforeSHA256 != again.AfterSHA256 {
		t.Fatalf("repeat result=%+v err=%v", again, err)
	}
}

func TestFrameRatePayloadKeepsPhantomRenderingSeparateFromSampling(t *testing.T) {
	if got, want := len(frameRatePayload), 0x1000; got != want {
		t.Fatalf("timing payload size = 0x%X, want 0x%X", got, want)
	}
	if !bytes.Equal(frameRatePayload[:len(frameRateMagic)], frameRateMagic) {
		t.Fatalf("timing payload magic = %q, want %q", frameRatePayload[:len(frameRateMagic)], frameRateMagic)
	}
	entry := frameRatePayload[frameRatePhantomEntryOffset:]
	if !bytes.Contains(entry, []byte{0x83, 0xF8, 0x21}) {
		t.Fatal("phantom adapter has no 33 ms sampling comparison")
	}
	// The draw-only path must return to Client+0x4B53B rather than returning
	// from the object update. This is what preserves per-frame clone and
	// lightning/fire overlay rendering between history samples.
	drawTarget := frameRateImageBase + 0x4B53B
	found := false
	for offset := 0; offset+5 <= len(entry); offset++ {
		if entry[offset] != 0xE9 {
			continue
		}
		displacement := int32(binary.LittleEndian.Uint32(entry[offset+1 : offset+5]))
		sourceNext := int64(frameRateImageBase+frameRateSectionRVA+frameRatePhantomEntryOffset) + int64(offset+5)
		if uint32(sourceNext+int64(displacement)) == drawTarget {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("phantom adapter has no draw-only jump to VA 0x%X", drawTarget)
	}
}

func TestFrameRatePayloadSamplesBananaStopDetectionAtLegacyCadence(t *testing.T) {
	if got, want := frameRatePayload[frameRateBananaCtorEntry:frameRateBananaCtorEntry+13], []byte{
		0xC7, 0x06, 0x94, 0x34, 0x7A, 0x00,
		0xC7, 0x46, 0x08, 0x21, 0x00, 0x00, 0x00,
	}; !bytes.Equal(got, want) {
		t.Fatalf("banana constructor adapter = % X, want % X", got, want)
	}

	entry := frameRatePayload[frameRateBananaTickEntry:]
	// Read elapsed milliseconds from the existing update argument, subtract it
	// from the reserved +8 sampling field, and reload 33 ms after every native
	// position comparison. This must remain periodic rather than startup-only.
	for _, want := range [][]byte{
		{0x8B, 0x44, 0x24, 0x04},
		{0x29, 0x41, 0x08},
		{0xC7, 0x41, 0x08, 0x21, 0x00, 0x00, 0x00},
		{0xC2, 0x04, 0x00},
	} {
		if !bytes.Contains(entry, want) {
			t.Fatalf("banana update adapter has no % X sequence", want)
		}
	}
	assertRelativeJumpTarget(t, entry, frameRateBananaTickEntry, frameRateImageBase+0x1DB531)
}

func assertRelativeJumpTarget(t *testing.T, code []byte, entryOffset uint32, target uint32) {
	t.Helper()
	for offset := 0; offset+5 <= len(code); offset++ {
		if code[offset] != 0xE9 {
			continue
		}
		displacement := int32(binary.LittleEndian.Uint32(code[offset+1 : offset+5]))
		sourceNext := int64(frameRateImageBase+frameRateSectionRVA+entryOffset) + int64(offset+5)
		if uint32(sourceNext+int64(displacement)) == target {
			return
		}
	}
	t.Fatalf("adapter at +0x%X has no jump to VA 0x%X", entryOffset, target)
}
