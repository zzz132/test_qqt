package practice

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"qqtang/internal/game/mapdata"
)

func installedCatalog(t *testing.T) *mapdata.Catalog {
	t.Helper()
	root := filepath.Join("..", "..", "..", "client", "original")
	if _, err := os.Stat(filepath.Join(root, "map", "mapDesc.py")); os.IsNotExist(err) {
		t.Skip("client resources are not installed")
	}
	catalog, err := mapdata.LoadCatalog(root)
	if err != nil {
		t.Fatal(err)
	}
	rules, err := mapdata.LoadDefaultCompetitiveMapRules()
	if err != nil {
		t.Fatal(err)
	}
	if err := catalog.ApplyCompetitiveMapRules(rules); err != nil {
		t.Fatal(err)
	}
	return catalog
}

func TestInstalledRecipesMatchServerRules(t *testing.T) {
	catalog := installedCatalog(t)
	for _, id := range catalog.AllCompetitiveIDs() {
		entry, _ := catalog.CompetitiveMap(id)
		for seed := uint32(1); seed <= 32; seed++ {
			var output bytes.Buffer
			if err := WriteRecipe(&output, entry, seed); err != nil {
				t.Fatalf("map %d seed %d: %v", id, seed, err)
			}
			data := output.Bytes()
			if string(data[:4]) != "QPR1" || binary.LittleEndian.Uint32(data[4:]) != Version ||
				binary.LittleEndian.Uint32(data[8:]) != id || binary.LittleEndian.Uint32(data[12:]) != entry.NativeRule ||
				binary.LittleEndian.Uint32(data[16:]) != seed || !bytes.Equal(data[20:52], entry.MapHash[:]) {
				t.Fatalf("map %d invalid header", id)
			}
			digest := mapdata.DefaultCompetitiveMapRulesDigest()
			if !bytes.Equal(data[52:84], digest[:]) {
				t.Fatal("rule digest differs")
			}
			roll, err := entry.RollCompetitiveWallItems(mapdata.CompetitiveWallItemRollOptions{
				ItemSeed: seed, ParticipantCount: 1, LargestTeamSize: 1,
			})
			if err != nil {
				t.Fatal(err)
			}
			if entry.NativeRule == 8 {
				roll.FinalItems = roll.PendingItems
			}
			count := int(binary.LittleEndian.Uint16(data[148:]))
			got := make([]mapdata.CompetitiveWallItem, count)
			for i := range got {
				offset := 152 + i*6
				got[i] = mapdata.CompetitiveWallItem{SceneID: binary.LittleEndian.Uint32(data[offset:]), Quantity: int16(binary.LittleEndian.Uint16(data[offset+4:]))}
			}
			if !reflect.DeepEqual(got, roll.FinalItems) && !(len(got) == 0 && len(roll.FinalItems) == 0) {
				t.Fatalf("map %d seed %d recipe differs from server", id, seed)
			}
			objectives := int(binary.LittleEndian.Uint16(data[150:]))
			baseSize := 152 + count*6 + objectives*4
			wantSize := baseSize
			if entry.NativeRule == 4 || entry.NativeRule == 5 {
				wantSize += 6 + 6*len(roll.PendingItems)
				if string(data[baseSize:baseSize+4]) != "QPD1" || int(binary.LittleEndian.Uint16(data[baseSize+4:])) != len(roll.PendingItems) {
					t.Fatal("missing treasure reserve")
				}
				for i, item := range roll.PendingItems {
					offset := baseSize + 6 + 6*i
					if binary.LittleEndian.Uint32(data[offset:]) != item.SceneID || int16(binary.LittleEndian.Uint16(data[offset+4:])) != item.Quantity {
						t.Fatal("practice reserve differs from server")
					}
				}
			}
			if objectives != len(entry.ObjectiveCells) || len(data) != wantSize {
				t.Fatal("invalid recipe size")
			}
			for i, cell := range entry.ObjectiveCells {
				offset := 152 + count*6 + i*4
				if binary.LittleEndian.Uint16(data[offset:]) != uint16(cell.Row) || binary.LittleEndian.Uint16(data[offset+2:]) != uint16(cell.Col) {
					t.Fatalf("map %d objective coordinates differ", id)
				}
			}
			var repeated bytes.Buffer
			if err := WriteRecipe(&repeated, entry, seed); err != nil || !bytes.Equal(data, repeated.Bytes()) {
				t.Fatal("recipe is not deterministic")
			}
		}
	}
	t.Logf("verified %d installed maps at 32 seeds each", len(catalog.AllCompetitiveIDs()))
}

func TestObjectiveOnlyRecipeAndInvalidInputs(t *testing.T) {
	entry := mapdata.CompetitiveMap{ID: 1201, FileName: "sculpture01_8.map", NativeRule: 6, Rule: mapdata.CompetitiveRuleSculpture,
		ObjectiveCells: []mapdata.CompetitiveCell{{Row: 1, Col: 2}, {Row: 3, Col: 4}}}
	var output bytes.Buffer
	if err := WriteRecipe(&output, entry, 1); err != nil {
		t.Fatal(err)
	}
	if binary.LittleEndian.Uint16(output.Bytes()[148:]) != 2 || binary.LittleEndian.Uint32(output.Bytes()[152:]) != 161 {
		t.Fatal("missing objective-only pool")
	}
	for _, invalid := range []mapdata.CompetitiveMap{
		{ID: 1, FileName: "../escape.map", NativeRule: 1}, {ID: 1, FileName: "a.map", NativeRule: 12},
	} {
		output.Reset()
		if err := WriteRecipe(&output, invalid, 1); err == nil || output.Len() != 0 {
			t.Fatal("invalid recipe was written")
		}
	}
	if err := WriteRecipe(&output, entry, 0); err == nil {
		t.Fatal("zero seed accepted")
	}
}
