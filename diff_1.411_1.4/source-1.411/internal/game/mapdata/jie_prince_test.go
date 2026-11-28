package mapdata

import (
	"os"
	"path/filepath"
	"testing"
)

func TestJiePrinceOuterCityResource(t *testing.T) {
	root := os.Getenv("QQT_TEST_CLIENT_ROOT")
	if root == "" {
		t.Skip("explicit client resource root required")
	}
	elements, err := loadCompetitiveMapElements(filepath.Join(root, "object", "mapElem", "mapElem.py"))
	if err != nil {
		t.Fatal(err)
	}
	m, err := loadCompetitiveMapMetadata(filepath.Join(root, "map"), elements, 217, "town16_8.map")
	if err != nil {
		t.Fatal(err)
	}
	if m.nativeRule != 1 || m.battlefield.Width != 15 || m.battlefield.Height != 13 || len(m.airborneCells) < 25 {
		t.Fatalf("unexpected outer city rule %d, dimensions %dx%d, drop cells %d",
			m.nativeRule, m.battlefield.Width, m.battlefield.Height, len(m.airborneCells))
	}
}

func TestJiePrinceDesertArenaResources(t *testing.T) {
	root := os.Getenv("QQT_TEST_CLIENT_ROOT")
	if root == "" {
		t.Skip("explicit client resource root required")
	}
	catalog, err := LoadCatalog(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		id, points      uint32
		row, col, boxes int
	}{
		{310, 13000, 4, 7, 0},
		{311, 0, 9, 7, 26},
	} {
		arena, ok := catalog.CompetitiveMap(tc.id)
		if !ok || arena.NativeRule != 1 || arena.RequiredPoints != tc.points || len(arena.AirborneCells) < 32 {
			t.Fatalf("unexpected alternate Boss arena %d", tc.id)
		}
		spawn, ok := arena.Battlefield.Cell(tc.row, tc.col)
		if !ok || spawn.MapElementOccupied || spawn.Collision != CompetitiveCellOpen {
			t.Fatalf("alternate Boss arena %d has an obstructed spawn", tc.id)
		}
		boxes := 0
		for _, cell := range arena.Battlefield.Cells {
			if cell.NormalPushable {
				boxes++
			}
		}
		if boxes != tc.boxes {
			t.Fatalf("alternate Boss arena %d has %d pushable boxes, want %d", tc.id, boxes, tc.boxes)
		}
	}
}
