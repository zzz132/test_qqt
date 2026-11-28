package probe

import (
	"reflect"
	"testing"

	"qqtang/internal/game/mapdata"
)

func TestAdventureDropPriorityKeepsPetCoinMaterialQuantitiesAndStableOrder(t *testing.T) {
	input := []mapdata.AdventureNPCDropItem{
		{ItemID: 32001, Quantity: 3, Kind: "material", DropTime: 7},
		{ItemID: 82, Quantity: 2},
		{ItemID: 28002, Quantity: 1, Kind: "pet-card"},
		{ItemID: 32002, Quantity: 4, Kind: "material"},
		{ItemID: 83, Quantity: 5},
		{ItemID: 28001, Quantity: 2, Kind: "pet-card"},
	}
	original := append([]mapdata.AdventureNPCDropItem(nil), input...)
	got := prioritizeAdventureDropItems(input)
	want := []uint32{28002, 28001, 82, 83, 32001, 32002}
	if !reflect.DeepEqual(input, original) {
		t.Fatal("modified the weighted selection")
	}
	for i, id := range want {
		if got[i].ItemID != id {
			t.Fatalf("priority %d = %d, want %d", i, got[i].ItemID, id)
		}
		for _, old := range original {
			if old.ItemID == id && !reflect.DeepEqual(got[i], old) {
				t.Fatal("quantity or metadata changed", got[i], old)
			}
		}
	}
	if got[0].ItemID != 28002 || got[1].ItemID != 28001 {
		t.Fatal("two-slot budget did not retain both selected pets")
	}
}

func TestAdventureWirePriorityPreservesEachSeededInventory(t *testing.T) {
	rules, err := mapdata.LoadAdventureRules("../../../configs/adventure-rules.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, stage := range rules.Maps {
		for seed := uint32(0); seed < 40; seed++ {
			wire := adventurePVEBossData(stage, seed)
			for index, group := range stage.NPCDropGroups {
				selected := stage.SelectNPCDropInventory(group, seed)
				items := wire.Bosses[index].NormalItems
				if len(items) != len(selected) {
					t.Fatal("inventory length changed", stage.MapID, seed)
				}
				remaining := map[uint32]mapdata.AdventureNPCDropItem{}
				for _, item := range selected {
					remaining[item.ItemID] = item
				}
				previous := -1
				for _, item := range items {
					old, ok := remaining[item.ItemID]
					if !ok || item.ItemCount != old.Quantity || item.DropTime != old.DropTime {
						t.Fatal("seeded item changed", stage.MapID, seed, item)
					}
					rank := adventureDropPriority(old)
					if rank < previous {
						t.Fatal("wire priority reversed", stage.MapID, seed)
					}
					previous = rank
					delete(remaining, item.ItemID)
				}
			}
		}
	}
}
