package mapdata

import (
	"os"
	"testing"
)

func TestAdventureReplayGeometryActualRoutes(t *testing.T) {
	root := os.Getenv("QQT_TEST_CLIENT_ROOT")
	if root == "" {
		t.Fatal("explicit candidate resource root required")
	}
	catalog, err := LoadCatalog(root)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[uint32]bool{}
	maxCells, maxID := 0, uint32(0)
	for _, id := range catalog.SelectableIDs() {
		for current := id; !seen[current]; {
			seen[current] = true
			stage, ok := catalog.Map(current)
			if !ok {
				t.Fatalf("map%d missing", current)
			}
			field, err := AdventureReplayGeometry(root, stage)
			if err != nil {
				t.Fatalf("map%d: %v", current, err)
			}
			if len(field.Cells) > maxCells {
				maxCells, maxID = len(field.Cells), current
			}
			if field.Width > 256 || field.Height > 256 || len(field.Cells) > 3600 {
				t.Fatalf("native map%d %dx%d outside bounded replay", current, field.Width, field.Height)
			}
			next, ok := catalog.Next(current)
			if !ok {
				break
			}
			current = next.ID
		}
	}
	t.Logf("actual %d routes, %d unique maps, maximum map%d cells%d", len(catalog.SelectableIDs()), len(seen), maxID, maxCells)
}
