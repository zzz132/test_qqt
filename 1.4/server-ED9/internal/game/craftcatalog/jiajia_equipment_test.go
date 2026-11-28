package craftcatalog

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	"qqtang/internal/protocol/game"
)

func TestJiajiaEquipmentForgeUsesHeadBodyAndFaceEffects(t *testing.T) {
	config, err := os.ReadFile(filepath.Join("..", "..", "..", "assets", "client-config", "avatarforge.ini"))
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "config"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "config", "avatarforge.ini"), config, 0644); err != nil {
		t.Fatal(err)
	}
	catalog, err := LoadForge(root)
	if err != nil {
		t.Fatal(err)
	}
	for id, class := range map[uint16]ForgeClass{34010: ForgeCap, 34011: ForgeFace, 34012: ForgeBody, 34013: ForgeFace} {
		if definition, found := catalog.Items[id]; !found || definition.Class != class {
			t.Fatalf("item %d forge registration = %+v, found=%t", id, definition, found)
		}
		entropy := make([]byte, 8)
		binary.LittleEndian.PutUint64(entropy, 2*248+247)
		plan, err := catalog.Plan(ForgeApply, game.NewPermanentItemInfo(id, 1), 20065, bytes.NewReader(entropy))
		if err != nil {
			t.Fatal(err)
		}
		form := catalog.Effects[plan.Effect]
		if !plan.Succeeded || form.Class != class || form.Level != 5 {
			t.Fatalf("item %d forge plan=%+v effect=%+v", id, plan, form)
		}
	}
}
