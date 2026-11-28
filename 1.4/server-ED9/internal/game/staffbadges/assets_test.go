package staffbadges

import (
	"bytes"
	"os"
	"path/filepath"
	"qqtang/internal/game/adventureicons"
	"qqtang/internal/game/petassets"
	"testing"
)

func TestStaffBadgesCoexistRepeatAndRejectForeignArt(t *testing.T) {
	if _, err := Validate(); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	if _, err := adventureicons.Install(root); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(filepath.Join(root, "res/qqt-hd/index.bin"))
	badge, _ := Resource("res/qqt-hd/index.bin")
	expected, err := petassets.MergeIndex(before, badge)
	if err != nil {
		t.Fatal(err)
	}
	n, err := Install(root)
	if err != nil || n != 11 {
		t.Fatalf("first install %d %v", n, err)
	}
	n, err = Install(root)
	if err != nil || n != 0 {
		t.Fatalf("repeat install %d %v", n, err)
	}
	after, _ := os.ReadFile(filepath.Join(root, "res/qqt-hd/index.bin"))
	if !bytes.Equal(after, expected) {
		t.Fatal("unrelated adventure badge index changed")
	}
	captain := "object/ui/level/staff/captain.img"
	wantCaptain, err := Resource(captain)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(captain))); err != nil || !bytes.Equal(got, wantCaptain) {
		t.Fatalf("captain badge install: %v", err)
	}
	path := filepath.Join(root, "object/ui/level/staff/admin.img")
	if err = os.WriteFile(path, []byte("foreign artwork"), 0644); err != nil {
		t.Fatal(err)
	}
	if n, err = Install(root); err == nil || n != 0 {
		t.Fatal("foreign badge silently overwritten")
	}
	got, _ := os.ReadFile(path)
	if string(got) != "foreign artwork" {
		t.Fatal("foreign image changed")
	}
}
