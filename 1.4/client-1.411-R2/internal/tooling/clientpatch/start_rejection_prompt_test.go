package clientpatch

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func TestStartRejectionPromptCavePreservesOrdinaryRoomChat(t *testing.T) {
	cave := buildStartRejectionPromptCave()
	if !bytes.Contains(cave, []byte{0x66, 0x83, 0x3B, 0xFF}) {
		t.Fatalf("system SourcePlayerID comparison is missing: %X", cave)
	}
	ordinary := bytes.Index(cave, startRejectionPromptHookOriginal)
	if ordinary < 0 {
		t.Fatalf("ordinary native instructions are missing: %X", cave)
	}
	jump := cave[ordinary+len(startRejectionPromptHookOriginal):]
	if len(jump) < 5 || jump[0] != 0xE9 {
		t.Fatalf("ordinary path has no resume jump: %X", jump)
	}
	displacement := int32(binary.LittleEndian.Uint32(jump[1:5]))
	got := uint32(int64(startRejectionPromptCaveRVA+uint32(ordinary+len(startRejectionPromptHookOriginal)+5)) + int64(displacement))
	if got != startRejectionPromptResumeRVA {
		t.Fatalf("ordinary path resumes at 0x%X, want 0x%X", got, startRejectionPromptResumeRVA)
	}
	if len(cave) > int(startRejectionPromptTextEndRVA-startRejectionPromptCaveRVA) {
		t.Fatalf("cave length %d exceeds reserved tail", len(cave))
	}
}

func TestStartRejectionPromptHookSignature(t *testing.T) {
	if !bytes.Equal(startRejectionPromptHookOriginal, []byte{0x66, 0x8B, 0x03, 0x8B, 0x8F, 0x58, 0xC5, 0x00, 0x00}) {
		t.Fatalf("unexpected room-chat hook signature: %X", startRejectionPromptHookOriginal)
	}
	patched := relativeJump(startRejectionPromptHookRVA, startRejectionPromptCaveRVA, len(startRejectionPromptHookOriginal))
	if len(patched) != 9 || patched[0] != 0xE9 || !bytes.Equal(patched[5:], []byte{0x90, 0x90, 0x90, 0x90}) {
		t.Fatalf("unexpected room-chat hook: %X", patched)
	}
}

func TestSystemChatPatchUpgradeAndSceneMode(t *testing.T) {
	var expected []byte
	for _, legacy := range []bool{false, true} {
		before := staffBadgeFixture(false)
		copy(before[startRejectionPromptHookRVA:], startRejectionPromptHookOriginal)
		if legacy {
			copy(before[startRejectionPromptHookRVA:], relativeJump(startRejectionPromptHookRVA, startRejectionPromptCaveRVA, len(startRejectionPromptHookOriginal)))
			copy(before[startRejectionPromptCaveRVA:], buildStartRejectionPromptCaveVersion(false))
		}
		// Adjacent staff-title bytes must not be overwritten by the expanded cave.
		copy(before[startRejectionPromptTextEndRVA:], []byte("KEEP-NEXT-CAVE"))
		path := filepath.Join(t.TempDir(), "QQTSection.dll")
		if err := os.WriteFile(path, before, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := PatchStaticStartRejectionPrompt(path); err != nil {
			t.Fatal(err)
		}
		after, _ := os.ReadFile(path)
		if !bytes.Equal(after[startRejectionPromptTextEndRVA:], before[startRejectionPromptTextEndRVA:]) {
			t.Fatal("adjacent cave/overlay modified")
		}
		if expected != nil && !bytes.Equal(expected, after) {
			t.Fatal("incremental and clean output differ")
		}
		expected = after
		result, err := PatchStaticStartRejectionPrompt(path)
		if err != nil || !result.AlreadyPatched {
			t.Fatal("not idempotent", err)
		}
		if _, err := CheckStaticStartRejectionPrompt(path); err != nil {
			t.Fatal(err)
		}
	}
	cave := buildStartRejectionPromptCave()
	at := bytes.Index(cave, []byte{0x8B, 0x8F, 0x58, 0xC5, 0, 0, 0xE8})
	if at < 0 {
		t.Fatal("native display-mode getter missing")
	}
	target := int64(startRejectionPromptCaveRVA) + int64(at+11) + int64(int32(binary.LittleEndian.Uint32(cave[at+7:at+11])))
	if target != 0x198D {
		t.Fatalf("wrong getter: %x", target)
	}
	if !bytes.Equal(cave[at+11:at+18], []byte{0x50, 0x8B, 0x45, 8, 0x8B, 8, 0x50}) {
		t.Fatal("mode not forwarded to renderer")
	}
}
