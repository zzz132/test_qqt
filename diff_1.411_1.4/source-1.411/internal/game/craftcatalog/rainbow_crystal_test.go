package craftcatalog

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"qqtang/internal/game/itemresources"
	"qqtang/internal/protocol/game"
)

func TestRainbowCrystalExactDistributionAndLevelAcrossEveryClass(t *testing.T) {
	c, err := LoadForge(filepath.Join("..", "..", "..", "deployment", "9yue15", "runtime", "client-patched"))
	if err != nil {
		t.Fatal(err)
	}
	r := c.Materials[20065]
	if r.SuccessPercent != 100 || r.BlackPercentBasisPoints != 0 || !reflect.DeepEqual(r.LevelWeights, []LevelWeight{{Level: 5, Weight: 1}}) || len(r.ColorWeights) != 39 {
		t.Fatalf("rainbow rule = %+v", r)
	}
	total := uint64(0)
	for _, w := range r.ColorWeights {
		total += w.Weight
		if w.Color < 2 || w.Color > 40 || w.Weight == 0 {
			t.Fatalf("unexpected colour %+v", w)
		}
	}
	if total != 248 {
		t.Fatalf("total = %d", total)
	}
	for i, class := range []ForgeClass{ForgeCap, ForgeBody, ForgeWing, ForgeBomb, ForgeFace, ForgeEquip} {
		id := uint16(60000 + i)
		c.Items[id] = ForgeItem{ItemID: id, Class: class}
		counts := map[byte]uint64{}
		for bucket := uint64(0); bucket < total; bucket++ {
			plan, err := c.Plan(ForgeApply, game.NewPermanentItemInfo(id, 1), 20065, weightedEntropy(2*total+bucket))
			if err != nil {
				t.Fatal(err)
			}
			effect := c.Effects[plan.Effect]
			if !plan.Succeeded || plan.MaterialQuantity != 1 || effect.Class != class || effect.Level != 5 {
				t.Fatalf("%s plan = %+v", class, plan)
			}
			counts[plan.Color]++
		}
		if len(counts) != 39 || counts[40] != 7 || counts[0] != 0 || counts[1] != 0 {
			t.Fatalf("%s colours = %+v", class, counts)
		}
		for _, w := range r.ColorWeights {
			if counts[byte(w.Color)] != w.Weight {
				t.Fatalf("%s colour %d count = %d want %d", class, w.Color, counts[byte(w.Color)], w.Weight)
			}
		}
	}
}

func TestRainbowCrystalDoesNotChangeSevenExistingRecipes(t *testing.T) {
	rules, err := loadDefaultForgeMaterialRules()
	if err != nil {
		t.Fatal(err)
	}
	levels := [][]LevelWeight{{{1, 1}, {2, 1}}, {{2, 1}}, {{2, 1}, {3, 1}}, {{3, 1}}, {{3, 1}, {4, 1}}, {{4, 1}}, {{5, 1}}}
	colours := [][]ColorWeight{{{ForgeColorBlue, 1}, {ForgeColorRed, 1}}, {{ForgeColorRed, 1}, {ForgeColorGreen, 1}}, {{ForgeColorBlue, 1}, {ForgeColorGreen, 1}}, {{ForgeColorBlue, 1}, {ForgeColorGreen, 1}}, {{ForgeColorRed, 1}, {ForgeColorGreen, 1}}, {{ForgeColorBlue, 1}, {ForgeColorRed, 1}}, {{ForgeColorPurple, 1}}}
	for i := 0; i < 7; i++ {
		id := uint16(20051 + i)
		r := rules[id]
		if r.SuccessPercent != 50 || r.BlackPercentBasisPoints != (i+1)*250 || !reflect.DeepEqual(r.LevelWeights, levels[i]) || !reflect.DeepEqual(r.ColorWeights, colours[i]) {
			t.Fatalf("existing material %d changed: %+v", id, r)
		}
	}
}

func TestForgeRejectsClientColourIDMismatch(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "assets", "client-config", "avatarforge.ini"))
	if err != nil {
		t.Fatal(err)
	}
	rules, err := loadDefaultForgeMaterialRules()
	if err != nil {
		t.Fatal(err)
	}
	changed := bytes.Replace(data, []byte("color.40 = rainbow"), []byte("color.40 = orange"), 1)
	if bytes.Equal(changed, data) {
		t.Fatal("colour fixture not found")
	}
	_, err = parseForge(bytes.NewReader(changed), rules)
	if err == nil || !strings.Contains(err.Error(), "incompatible name") {
		t.Fatalf("error = %v", err)
	}
}

func TestRainbowCrystalArchiveIsNativeAndHasBothIconPaths(t *testing.T) {
	info, err := itemresources.InspectZip(filepath.Join("..", "..", "..", "build-assets", "resource-cache", "item-zips", "forge", "forge8.zip"))
	if err != nil {
		t.Fatal(err)
	}
	if len(info.Files) != 2 {
		t.Fatalf("archive = %+v", info)
	}
}
