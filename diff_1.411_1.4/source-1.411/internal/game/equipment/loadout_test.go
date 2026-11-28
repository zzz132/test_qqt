package equipment

import (
	"os"
	"path/filepath"
	"testing"

	"qqtang/internal/game/authoreditems"
	"qqtang/internal/game/itemcatalog"
	"qqtang/internal/protocol/game"
)

func TestProjectInventoryUsesLastCurrentRoleDefensively(t *testing.T) {
	catalog, err := NewCatalog([]itemcatalog.Entry{{ID: 22, Index: 4, RegistryCategory: "cap", Name: "hat", Categories: []string{"材料", "cap"}}})
	if err != nil {
		t.Fatal(err)
	}
	inventory := []game.ItemInfo{{ItemID: 22, NumOfItem: 1, AvailPeriod: game.LocalPermanentAvailablePeriod}}
	projected := catalog.ProjectInventory(inventory, []Assignment{
		{RoleID: 1, Slot: SlotHeadFront, ItemID: 22},
		{RoleID: 7, Slot: SlotHeadFront, ItemID: 22},
	})
	if projected[0].ItemStatus != 1 || projected[0].ItemRoleID != 7 || projected[0].NumOfItem != 1 {
		t.Fatalf("single-role projection = %+v", projected[0])
	}
	if inventory[0].ItemStatus != 0 {
		t.Fatalf("projection mutated ownership input: %+v", inventory[0])
	}
}

func TestItemIDsForRoleAreDeterministicAndRoleScoped(t *testing.T) {
	catalog, err := NewCatalog([]itemcatalog.Entry{
		{ID: 22, Index: 4, Name: "hat", Categories: []string{"cap"}},
		{ID: 12087, Index: 92, Name: "card", Categories: []string{"namecard"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	got := catalog.ItemIDsForRole([]Assignment{
		{RoleID: 7, Slot: SlotNamecard, ItemID: 12087},
		{RoleID: 7, Slot: SlotHeadFront, ItemID: 22},
	}, 7)
	if len(got) != 2 || got[0] != 22 || got[1] != 12087 {
		t.Fatalf("role 7 external items = %v", got)
	}
}

func TestProjectInventoryForRoomUsesSingleCurrentRole(t *testing.T) {
	catalog, err := NewCatalog([]itemcatalog.Entry{{ID: 22, Index: 4, Name: "hat", Categories: []string{"cap"}}})
	if err != nil {
		t.Fatal(err)
	}
	inventory := []game.ItemInfo{game.NewPermanentItemInfo(22, 1)}
	assignments := []Assignment{
		{RoleID: 7, Slot: SlotHeadFront, ItemID: 22},
	}
	projected := catalog.ProjectInventoryForRoom(inventory, assignments)
	if len(projected) != 1 || projected[0].ItemStatus != 1 || projected[0].ItemRoleID != 7 {
		t.Fatalf("room role projection = %+v", projected)
	}
}

func TestProjectInventoryForRoomKeepsAuthoredHighIDsOnTheWire(t *testing.T) {
	var entries []itemcatalog.Entry
	for _, item := range authoreditems.List() {
		if item.ID >= 34002 && item.ID <= 34007 || item.ID >= 34010 && item.ID <= 34013 {
			entries = append(entries, itemcatalog.Entry{ID: item.ID, Index: item.ResourceID, RegistryCategory: item.Category, Name: item.Name})
		}
	}
	if len(entries) != 10 {
		t.Fatalf("got %d authored equipment definitions", len(entries))
	}
	catalog, err := NewCatalog(entries)
	if err != nil {
		t.Fatal(err)
	}
	for _, resourceID := range []uint32{1600, 1601, 1700} {
		var inventory []game.ItemInfo
		var assignments []Assignment
		for _, entry := range entries {
			if entry.Index != resourceID {
				continue
			}
			id := uint16(entry.ID)
			definition, ok := catalog.Lookup(id)
			if !ok {
				t.Fatalf("missing equipment definition %d", id)
			}
			inventory = append(inventory, game.NewPermanentItemInfo(id, 1))
			assignments = append(assignments, Assignment{RoleID: 9, Slot: definition.Slot, ItemID: id})
		}
		projected := catalog.ProjectInventoryForRoom(inventory, assignments)
		wantCount := 3
		if resourceID == 1700 {
			wantCount = 4
		}
		if len(projected) != wantCount {
			t.Fatalf("room projection = %+v", projected)
		}
		for i, record := range projected {
			decoded, err := game.ParseItemInfoNetwork(record.AppendClientNetworkBinary(nil))
			if err != nil || decoded.ItemID != inventory[i].ItemID || decoded.ItemStatus != game.ItemStatusActive || decoded.ItemRoleID != 9 {
				t.Fatalf("room item %d: %+v, %v", inventory[i].ItemID, decoded, err)
			}
		}
	}
}

func TestPlatformRoleEffectsShareOneNativeSlot(t *testing.T) {
	catalog, err := NewCatalog([]itemcatalog.Entry{
		{ID: 199, Index: 18, RegistryCategory: "platform", Name: "lightning"},
		{ID: 467, Index: 19, RegistryCategory: "platform", Name: "scimitar"},
		{ID: 468, Index: 20, RegistryCategory: "platform", Name: "kick"},
		{ID: 294, Index: 1, RegistryCategory: "platform", Name: "bugle"},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, itemID := range []uint16{199, 467, 468} {
		item, ok := catalog.Lookup(itemID)
		if !ok || item.Slot != SlotPlatformEffect {
			t.Fatalf("platform effect %d = %+v, found %v", itemID, item, ok)
		}
	}
	if _, ok := catalog.Lookup(294); ok {
		t.Fatal("active bugle operation was misclassified as role equipment")
	}
}

func TestLoadSeedsRejectsCategorySlotMismatch(t *testing.T) {
	catalog, err := NewCatalog([]itemcatalog.Entry{{ID: 22, Index: 4, Name: "hat", Categories: []string{"cap"}}})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "loadouts.json")
	if err := os.WriteFile(path, []byte(`{"schema_version":1,"seeds":[{"key":"v1","uin":1,"inventory":[{"item_id":22,"quantity":1,"name":"hat"}],"assignments":[{"role_id":7,"slot":"foot","item_id":22}]}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadSeeds(path, catalog); err == nil {
		t.Fatal("LoadSeeds accepted a cap in the foot slot")
	}
}

func TestBlastWaveUsesIndependentSlot(t *testing.T) {
	entries := []itemcatalog.Entry{
		{ID: 34002, RegistryCategory: "bomb"},
		{ID: 34008, RegistryCategory: "blastwave"},
		{ID: 34009, RegistryCategory: "blastwave"},
	}
	catalog, err := NewCatalog(entries)
	if err != nil {
		t.Fatal(err)
	}
	for index, want := range []Slot{SlotBubble, SlotBlastWave, SlotBlastWave} {
		item, ok := catalog.Lookup(uint16(entries[index].ID))
		if !ok || item.Slot != want {
			t.Fatalf("item %d slot = %q, want %q", entries[index].ID, item.Slot, want)
		}
	}
}
