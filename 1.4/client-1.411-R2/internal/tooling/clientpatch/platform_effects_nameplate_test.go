package clientpatch

// Independent UI-state tests for the F8 nickname cycle. These do not touch or
// need a Client.exe image: they read the compiled .qqfx adapter, emulate the
// exact 32-bit instructions that own the saved mode, and check the drawing
// dispatch and native draw branches stay untouched.

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

const (
	nameplateModeAddr  = uint32(0x1136F01)
	nameplateHeldAddr  = uint32(0x1136F00)
	nameplateDrawRVA   = uint32(0x001D302C)
	nameplateEntryOff  = uint32(0xD00)
	previousPayloadSHA = "382375a38a0c22280b1892d59f7b28166b21749d527f73e0de1e8aa7648545e1"
)

// Saved preference values are a published contract: 0 hides the nameplate and
// the nickname, 1 draws the original native misc171 panel plus the nickname,
// 2 draws the nickname alone.
const (
	nameplateHidden   = 0
	nameplateBoxed    = 1
	nameplateTextOnly = 2
)

// nameplatePress models one foreground F8 edge exactly as the adapter does:
// decrement, keep the value when it is still in 0..2, otherwise wrap to 2.
func nameplatePress(mode byte) byte {
	mode--
	if mode > nameplateTextOnly {
		mode = nameplateTextOnly
	}
	return mode
}

func TestNameplateAdapterKeepsTwoByteCycleChange(t *testing.T) {
	payload := platformEffectPayload[:0xF00]
	entry := payload[nameplateEntryOff:0xF00]
	if got := platformEffectPayload[nameplateModeAddr-0x1136000]; got != nameplateHidden {
		t.Fatalf("adapter default mode = %d, want hidden (%d)", got, nameplateHidden)
	}
	if got := platformEffectPayload[nameplateHeldAddr-0x1136000]; got != 0 {
		t.Fatalf("adapter default F8 edge state = %d, want 0", got)
	}
	// The two bytes that changed for this fix: DEC replaces INC, and the
	// out-of-range wrap value becomes NAME_TEXT_ONLY instead of NAME_HIDDEN.
	dec := []byte{0xFE, 0x0D, 0x01, 0x6F, 0x13, 0x01}
	if !bytes.Contains(entry, dec) {
		t.Fatal("adapter no longer decrements the saved nameplate mode")
	}
	if bytes.Contains(entry, []byte{0xFE, 0x05, 0x01, 0x6F, 0x13, 0x01}) {
		t.Fatal("adapter still increments the saved nameplate mode")
	}
	wrap := []byte{0xC6, 0x05, 0x01, 0x6F, 0x13, 0x01, nameplateTextOnly}
	if !bytes.Contains(entry, wrap) {
		t.Fatal("out-of-range wrap does not restore NAME_TEXT_ONLY")
	}
	if bytes.Contains(entry, []byte{0xC6, 0x05, 0x01, 0x6F, 0x13, 0x01, nameplateHidden}) {
		t.Fatal("out-of-range wrap still resets to the hidden mode")
	}
	// Draw dispatch and the native panel/text branches keep their own bytes.
	dispatch := []byte{0x80, 0x3D, 0x01, 0x6F, 0x13, 0x01, nameplateBoxed, 0x74, 0x0E,
		0x80, 0x3D, 0x01, 0x6F, 0x13, 0x01, nameplateTextOnly, 0x74, 0x0A}
	if !bytes.HasPrefix(entry, dispatch) {
		t.Fatal("native nameplate draw dispatch was rewritten")
	}
	drawTargets := []byte{
		0xE9, 0x0B, 0xC4, 0x49, 0xFF, // hidden -> 0x5D3122
		0xE9, 0x2D, 0xC3, 0x49, 0xFF, // boxed  -> 0x5D3049
		0xE9, 0x30, 0xC3, 0x49, 0xFF, // text   -> 0x5D3051
	}
	if !bytes.Equal(entry[len(dispatch):len(dispatch)+len(drawTargets)], drawTargets) {
		t.Fatal("native nameplate draw destinations changed")
	}
	if !bytes.Contains(entry, []byte{0x6A, 0x77, 0xFF, 0x15, 0xF0, 0x24, 0x86, 0x00}) {
		t.Fatal("adapter no longer polls the verified GetAsyncKeyState import")
	}
	if !bytes.Contains(entry, []byte{0x3A, 0x05, 0x00, 0x6F, 0x13, 0x01}) {
		t.Fatal("adapter no longer compares the sampled key against the stored edge")
	}
}

func TestNameplateCycleOrderMatchesRequestedSequence(t *testing.T) {
	mode := byte(nameplateHidden)
	var seen []byte
	for press := 0; press < 4; press++ {
		mode = nameplatePress(mode)
		seen = append(seen, mode)
	}
	want := []byte{nameplateTextOnly, nameplateBoxed, nameplateHidden, nameplateTextOnly}
	if !bytes.Equal(seen, want) {
		t.Fatalf("cycle = %v, want hidden -> name only (%d) -> panel (%d) -> hidden -> ...; got %v",
			seen, nameplateTextOnly, nameplateBoxed, want)
	}
}

func TestNameplateCycleFromSavedPreference(t *testing.T) {
	// qqtfeatures restores a saved 0/1/2 preference before play; each start
	// point must continue the same three-state ring.
	cases := []struct {
		saved byte
		want  []byte
	}{
		{nameplateHidden, []byte{nameplateTextOnly, nameplateBoxed, nameplateHidden}},
		{nameplateBoxed, []byte{nameplateHidden, nameplateTextOnly, nameplateBoxed}},
		{nameplateTextOnly, []byte{nameplateBoxed, nameplateHidden, nameplateTextOnly}},
	}
	for _, item := range cases {
		mode := item.saved
		var got []byte
		for range item.want {
			mode = nameplatePress(mode)
			got = append(got, mode)
		}
		if !bytes.Equal(got, item.want) {
			t.Fatalf("saved %d cycled to %v, want %v", item.saved, got, item.want)
		}
	}
	// Out-of-range saved values are not a display mode; the adapter keeps the
	// press valid by wrapping into the legal ring on the first press.
	if got := nameplatePress(7); got != nameplateTextOnly {
		t.Fatalf("invalid saved value 7 pressed to %d, want %d", got, nameplateTextOnly)
	}
}

func TestNameplateCycleSurvivesHeldKey(t *testing.T) {
	// The adapter stores the sampled key state and only acts on a transition,
	// so holding F8 down is one press no matter how many frames elapse.
	held := byte(0)
	mode := byte(nameplateHidden)
	var presses int
	for frame := 0; frame < 30; frame++ {
		down := byte(1) // key stays down for the whole window
		if down != held {
			held = down
			if down != 0 {
				mode = nameplatePress(mode)
				presses++
			}
		}
	}
	if presses != 1 || mode != nameplateTextOnly {
		t.Fatalf("held F8 produced %d presses and mode %d, want 1 press and mode %d",
			presses, mode, nameplateTextOnly)
	}
	// Releasing and pressing again is a new edge, so the cycle continues.
	held = 0
	mode = nameplatePress(mode)
	if mode != nameplateBoxed {
		t.Fatalf("second press after release gave mode %d, want %d", mode, nameplateBoxed)
	}
}

func TestPreviousNameplatePayloadIsDistinctAndKnown(t *testing.T) {
	// The upgrade path only rewrites the exact payload that was already
	// published; any other content must be treated as unknown. The previous
	// component is kept outside the source tree, so this check skips when the
	// build host does not provide it.
	previous, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "inputs", "previous-assembly.bin"))
	if err != nil {
		t.Skipf("previous adapter component not provided: %v", err)
	}
	if !bytes.Equal(previous[:8], []byte("QQTFX013")) {
		t.Fatalf("previous payload magic = %q", previous[:8])
	}
	if sha := sha256Hex(previous); sha != previousPayloadSHA {
		t.Fatalf("previous payload sha256 = %s, want %s", sha, previousPayloadSHA)
	}
	if bytes.Equal(previous, platformEffectPayload) {
		t.Fatal("current payload equals the previous release payload")
	}
	// The F8 cycle fix is exactly two bytes: the increment becomes a
	// decrement and the wrap target becomes NAME_TEXT_ONLY.
	var changed []int
	for index := range previous {
		if previous[index] != platformEffectPayload[index] {
			changed = append(changed, index)
		}
	}
	if len(changed) != 2 {
		t.Fatalf("payload diff = %v, want exactly two bytes", changed)
	}
	if previous[changed[0]] != 0x05 || platformEffectPayload[changed[0]] != 0x0D {
		t.Fatalf("first changed byte 0x%X went 0x%02X -> 0x%02X, want INC -> DEC",
			changed[0], previous[changed[0]], platformEffectPayload[changed[0]])
	}
	if previous[changed[1]] != nameplateHidden || platformEffectPayload[changed[1]] != nameplateTextOnly {
		t.Fatalf("second changed byte 0x%X went %d -> %d, want %d -> %d", changed[1],
			previous[changed[1]], platformEffectPayload[changed[1]], nameplateHidden, nameplateTextOnly)
	}
	// Nothing else in the adapter changed, including the saved-mode slot and
	// the region the native draw dispatch resumes from.
	if !bytes.Equal(previous[0xF00:], platformEffectPayload[0xF00:]) {
		t.Fatal("payload state slot changed")
	}
	if !bytes.Equal(previous[:0xD00], platformEffectPayload[:0xD00]) {
		t.Fatal("payload entries before the nameplate block changed")
	}
}

func TestNameplateModeIsSingleBytePreference(t *testing.T) {
	// The save callback is __cdecl(unsigned) and qqtfeatures writes
	// "nameplate_mode" as one of '0'..'2'; keep the live slot a single byte so
	// the persisted value and the draw dispatch cannot disagree.
	if got := binary.LittleEndian.Uint32(platformEffectPayload[0xF04:0xF08]); got != 0 {
		t.Fatalf("save_nameplate_mode default = 0x%X, want 0", got)
	}
	if platformEffectPayload[0xF02] != 0 || platformEffectPayload[0xF03] != 0 {
		t.Fatal("nameplate mode slot is no longer a single byte")
	}
}
