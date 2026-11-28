package mapdata

import (
	"reflect"
	"testing"
)

var qqt4TransformationIDs = map[uint32]bool{109: true, 104: true, 108: true, 110: true, 101: true, 114: true, 107: true}

func qqt4SupplyCount(t *testing.T, items []CompetitiveWallItem, minimum, maximum int, mine bool) (int, int) {
	t.Helper()
	seen := map[uint32]bool{}
	transformations, forks := 0, 0
	for _, item := range items {
		if item.Quantity <= 0 || seen[item.SceneID] {
			t.Fatalf("invalid/duplicate scene quantity: %+v", items)
		}
		seen[item.SceneID] = true
		if item.SceneID >= 101 && item.SceneID <= 115 {
			if !qqt4TransformationIDs[item.SceneID] {
				t.Fatalf("unsupported transformation %d in %+v", item.SceneID, items)
			}
			transformations += int(item.Quantity)
		}
		if item.SceneID == 24 {
			forks += int(item.Quantity)
		}
	}
	if transformations < minimum || transformations > maximum || mine && (forks < 2 || forks > 3) {
		t.Fatalf("whole-map supply transformations=%d forks=%d, want %d..%d (mine=%v): %+v", transformations, forks, minimum, maximum, mine, items)
	}
	return transformations, forks
}

func qqt4ScopedMap(id uint32, family string, capacity int) CompetitiveMap {
	return CompetitiveMap{ID: id, Family: family, NativeRule: 1, HiddenItemCells: competitiveTestCells(capacity),
		WallItemPipelineProfile: CompetitiveWallItemPipelineLiteralWall,
		WallItemRules:           []CompetitiveWallItemRule{{SceneID: 1, Probability: 1, Minimum: 2, Maximum: 2}, {SceneID: 115, Probability: 1, Minimum: 6, Maximum: 6}}}
}

func TestQQT4ScopedSupplyReachesLegacyOrdinaryAndBossEntries(t *testing.T) {
	for _, sample := range []struct {
		id       uint32
		family   string
		min, max int
	}{{201, "snow", 3, 6}, {104, "field", 3, 6}, {411, "mine", 2, 3}} {
		entry := qqt4ScopedMap(sample.id, sample.family, 40)
		for seed := uint32(1); seed <= 128; seed++ {
			for _, boss := range []bool{false, true} {
				items := entry.RollFinalCompetitiveOrdinaryWallItems(seed, 4, 40, 20)
				if boss {
					items = entry.RollFinalCompetitiveBossWallItems(seed, 4, 40, 20)
				}
				qqt4SupplyCount(t, items, sample.min, sample.max, sample.id == 411)
			}
		}
	}
}

func TestQQT4FieldSupplyPreservesOtherItemsUntilActualCapacityLimit(t *testing.T) {
	entry := qqt4ScopedMap(104, "field", 8)
	entry.WallItemRules[0].Minimum, entry.WallItemRules[0].Maximum = 4, 4
	for seed := uint32(1); seed <= 64; seed++ {
		roll, err := entry.RollCompetitiveWallItems(CompetitiveWallItemRollOptions{ItemSeed: seed, ParticipantCount: 2, LargestTeamSize: 1})
		if err != nil {
			t.Fatal(err)
		}
		transforms, _ := qqt4SupplyCount(t, roll.FinalItems, 3, 6, false)
		counts := competitiveWallItemQuantities(roll.FinalItems)
		if want := min(8, 8-transforms); counts[1] != want {
			t.Fatalf("seed %d: old transformations consumed capacity before replacement: basic=%d want=%d, items=%+v", seed, counts[1], want, roll.FinalItems)
		}
	}
}

func TestQQT4ScopedWallSupplyFailsClosedWhenMinimumCannotFit(t *testing.T) {
	for _, sample := range []struct {
		id       uint32
		family   string
		capacity int
	}{{201, "snow", 2}, {104, "field", 2}, {411, "mine", 3}} {
		entry := qqt4ScopedMap(sample.id, sample.family, sample.capacity)
		for seed := uint32(1); seed <= 16; seed++ {
			_, err := entry.RollCompetitiveWallItems(CompetitiveWallItemRollOptions{ItemSeed: seed, ParticipantCount: 2, LargestTeamSize: 1})
			if err == nil {
				t.Fatalf("map %d silently started a map with insufficient fixed-supply capacity", sample.id)
			}
			if items := entry.RollFinalCompetitiveOrdinaryWallItems(seed, 2, sample.capacity, sample.capacity/2); len(items) != 0 {
				t.Fatalf("legacy admitted impossible supply: %+v", items)
			}
		}
	}
	box := qqt4ScopedMap(411, "snow", 40)
	box.NativeRule = 8
	if got := box.RollFinalCompetitiveOrdinaryWallItems(1, 2, 40, 20); len(got) != 0 {
		t.Fatalf("rule 8 unexpectedly acquired wall items: %+v", got)
	}
}

func TestQQT4NonTargetWallItemsKeepOriginalRules(t *testing.T) {
	for _, family := range []string{"town", "sea", "mine", "pig"} {
		entry := qqt4ScopedMap(999, family, 40)
		for seed := uint32(1); seed <= 32; seed++ {
			before := entry.RollWallItems(seed, 2, 40, 20)
			got := entry.RollFinalCompetitiveOrdinaryWallItems(seed, 2, 40, 20)
			if !reflect.DeepEqual(before, got) {
				t.Fatalf("unrequested map changed: family=%s seed=%d: %v -> %v", family, seed, before, got)
			}
		}
	}
}
