package petcardassets

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestApprovedCatalogAllCardsAndLegacyAliases(t *testing.T) {
	root := t.TempDir()
	if err := Install(root, true); err == nil {
		t.Fatal("empty client passed check")
	}
	if err := Install(root, false); err != nil {
		t.Fatal(err)
	}
	if err := Install(root, true); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "res", "uiRes", "icon", "petcard")
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != cardCount+46 {
		t.Fatalf("installed files=%d err=%v", len(files), err)
	}
	for id := uint32(firstCardID); id <= lastCardID; id++ {
		data, err := Resource(id)
		if err != nil {
			t.Fatal(err)
		}
		if err := validate(data); err != nil {
			t.Fatalf("card %d: %v", id, err)
		}
		if binary.LittleEndian.Uint32(data[52:56]) != 3 {
			t.Fatalf("card %d is not legacy RGB565/alpha", id)
		}
		if id <= 28046 {
			old, err := os.ReadFile(filepath.Join(dir, fmt.Sprintf("petcard%d.img", id-28000)))
			if err != nil || !bytes.Equal(old, data) {
				t.Fatalf("legacy alias for %d differs: %v", id, err)
			}
		}
	}
	// A damaged installed image must fail verification without repairing it.
	path := filepath.Join(dir, "petcard28041.img")
	if err := os.WriteFile(path, []byte("corrupt"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := Install(root, true); err == nil {
		t.Fatal("corrupt icon passed verification")
	}
	current, _ := os.ReadFile(path)
	if string(current) != "corrupt" {
		t.Fatal("check mode modified the client")
	}
	if err := Install(root, false); err != nil {
		t.Fatal(err)
	}
	if err := Install(root, true); err != nil {
		t.Fatal(err)
	}
}

func TestVisiblePixelsOutsideInnerFrameRejected(t *testing.T) {
	data, err := Resource(28041)
	if err != nil {
		t.Fatal(err)
	}
	for _, point := range [][2]int{{5, 20}, {50, 20}, {20, 7}, {20, 50}} {
		damaged := bytes.Clone(data)
		damaged[68+56*56*2+point[1]*56+point[0]] = 32
		if err := validate(damaged); err == nil {
			t.Fatalf("border pixel %v accepted", point)
		}
	}
	// Callers cannot change subsequent installs by modifying a returned resource.
	data[0] = 0
	fresh, err := Resource(28041)
	if err != nil || fresh[0] != 'Q' {
		t.Fatal("caller mutated the resource cache")
	}
	if _, err := Resource(33000); err == nil {
		t.Fatal("unknown dynamic card accepted")
	}
}
