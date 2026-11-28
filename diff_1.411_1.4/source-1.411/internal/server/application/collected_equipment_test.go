package application

import (
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/game/authoreditems"
	"qqtang/internal/game/equipment"
	"qqtang/internal/game/itemcatalog"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestTigerArmorAllTwelveRemainThirtyDaysWithoutCatalogExtension(t *testing.T) {
	for _, inner := range []bool{false, true} {
		for _, id := range authoreditems.TigerArmorPool(inner) {
			profile := game.DefaultPlayerProfile()
			profile.Inventory = nil
			if err := addCollectedInventoryItems(&profile, map[uint32]uint32{id: 1}, nil); err != nil {
				t.Fatal(err)
			}
			item := profile.Inventory[0]
			if item.ItemID != uint16(id) || item.NumOfItem != 1 || item.AvailPeriod != BossEquipmentPeriodSeconds || item.ToClientItemInfo().AvailPeriod != 30 {
				t.Fatalf("not 30-day gear: %+v", item)
			}
			if err := addCollectedInventoryItems(&profile, map[uint32]uint32{id: 1}, nil); err != nil {
				t.Fatal(err)
			}
			if renewed := profile.Inventory[0]; int64(renewed.BuyTime)+int64(renewed.AvailPeriod) != int64(item.BuyTime)+int64(item.AvailPeriod)+int64(BossEquipmentPeriodSeconds) || renewed.NumOfItem != 1 {
				t.Fatalf("bad renewal: %+v", renewed)
			}
		}
	}
}

func lootEquipmentCatalog(t *testing.T) *equipment.Catalog {
	t.Helper()
	catalog, err := equipment.NewCatalog([]itemcatalog.Entry{
		{ID: 81, RegistryCategory: "bomb", Name: "Boss bubble"},
		{ID: 92, RegistryCategory: "npack", Name: "Boss backpack"},
	})
	if err != nil {
		t.Fatal(err)
	}
	return catalog
}

func TestBossEquipmentBothSettlementsPersistThirtyDaysAndDeduplicate(t *testing.T) {
	for _, adventure := range []bool{false, true} {
		name := "competitive"
		if adventure {
			name = "adventure"
		}
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "players.sqlite")
			store, err := persistence.OpenPlayerStore(path)
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			service, err := NewPlayerService(store, lootEquipmentCatalog(t))
			if err != nil {
				t.Fatal(err)
			}
			seed := game.DefaultPlayerProfile()
			seed.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(451, 1), game.NewPermanentItemInfo(9026, 1)}
			if _, err = service.LoadOrCreate(t.Context(), 1000001, seed); err != nil {
				t.Fatal(err)
			}
			settle := func(event uint32) game.PlayerProfile {
				t.Helper()
				var profiles map[uint32]SettlementResult
				var err error
				loot := map[uint32]uint32{81: 1, 92: 1, 451: 2}
				petRound := PetRoundSettlement{GameID: event, ElapsedMS: 90000}
				if adventure {
					profiles, err = service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{{UIN: 1000001, Settlement: AdventureSettlement{Result: game.GameResultWin, CollectedItems: loot, PetRound: petRound}}})
				} else {
					profiles, err = service.ApplyCompetitiveSettlements(t.Context(), []CompetitiveSettlementRequest{{UIN: 1000001, Settlement: CompetitiveSettlement{Result: game.GameResultWin, CollectedItems: loot, PetRound: petRound}}})
				}
				if err != nil {
					t.Fatal(err)
				}
				return profiles[1000001].Profile
			}
			first := settle(101)
			initial := first.Inventory[inventoryIndex(first.Inventory, 81)]
			if initial.NumOfItem != 1 || initial.AvailPeriod != BossEquipmentPeriodSeconds || initial.BuyTime == 0 || initial.ToClientItemInfo().AvailPeriod != 30 {
				t.Fatalf("first Boss equipment=%+v", initial)
			}
			second := settle(102)
			renewed := second.Inventory[inventoryIndex(second.Inventory, 81)]
			if renewed.NumOfItem != 1 || int64(renewed.BuyTime)+int64(renewed.AvailPeriod) != int64(initial.BuyTime)+int64(initial.AvailPeriod)+int64(BossEquipmentPeriodSeconds) {
				t.Fatalf("repeat pickup did not add exactly 30 days: old=%+v new=%+v", initial, renewed)
			}
			replayed := settle(102)
			if replayed.Inventory[inventoryIndex(replayed.Inventory, 81)] != renewed {
				t.Fatal("duplicate settlement extended the rental twice")
			}
			if material := replayed.Inventory[inventoryIndex(replayed.Inventory, 451)]; material.NumOfItem != 5 || material.AvailPeriod != game.LocalPermanentAvailablePeriod {
				t.Fatalf("materials changed: %+v", material)
			}
			if err = store.Close(); err != nil {
				t.Fatal(err)
			}
			store, err = persistence.OpenPlayerStore(path)
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			loaded, err := store.Load(t.Context(), 1000001)
			if err != nil {
				t.Fatal(err)
			}
			if loaded.Inventory[inventoryIndex(loaded.Inventory, 81)] != renewed {
				t.Fatal("rental changed after restart")
			}
			expired := renewed
			expired.BuyTime = uint32(time.Now().Add(-61 * 24 * time.Hour).Unix())
			// Save the rental's timestamps, as settlement does. SetInventoryItem
			// is the GM permanent-grant API and deliberately discards durations.
			loaded.Inventory[inventoryIndex(loaded.Inventory, 81)] = expired
			if err = store.Save(t.Context(), 1000001, loaded); err != nil {
				t.Fatal(err)
			}
			loaded, err = store.Load(t.Context(), 1000001)
			if err != nil {
				t.Fatal(err)
			}
			if inventoryIndex(loaded.Inventory, 81) >= 0 {
				t.Fatal("expired Boss equipment still in active inventory")
			}
			if err = store.ApplyEquipmentChanges(t.Context(), 1000001, []equipment.Change{{RoleID: 1, Slot: equipment.SlotBubble, ItemID: 81, Equipped: true}}); err == nil {
				t.Fatal("expired Boss equipment can still be equipped")
			}
		})
	}
}

func TestBossEquipmentRenewsPaidRentalWithoutErasingAppearance(t *testing.T) {
	now := uint32(time.Now().Unix())
	profile := game.DefaultPlayerProfile()
	paid := game.ItemInfo{ItemID: 81, NumOfItem: 1, BuyTime: now - 3600, AvailPeriod: 180 * game.ItemPeriodSecondsPerDay, ItemStatus: 1, ItemRoleID: 2, ItemEffect: 3, ItemColor: 4}
	profile.Inventory = []game.ItemInfo{paid, game.NewPermanentItemInfo(92, 1)}
	if err := addCollectedInventoryItems(&profile, map[uint32]uint32{81: 2, 92: 1}, lootEquipmentCatalog(t)); err != nil {
		t.Fatal(err)
	}
	got := profile.Inventory[0]
	if int64(got.BuyTime)+int64(got.AvailPeriod) != int64(paid.BuyTime)+int64(paid.AvailPeriod)+2*int64(BossEquipmentPeriodSeconds) || got.NumOfItem != 1 {
		t.Fatalf("paid rental was shortened or made permanent: %+v", got)
	}
	if got.ItemStatus != paid.ItemStatus || got.ItemRoleID != paid.ItemRoleID || got.ItemEffect != paid.ItemEffect || got.ItemColor != paid.ItemColor {
		t.Fatal("equipment/forge metadata lost")
	}
	if profile.Inventory[1] != game.NewPermanentItemInfo(92, 1) {
		t.Fatal("existing permanent ownership downgraded")
	}
	if err := addCollectedInventoryItems(&profile, map[uint32]uint32{81: 0}, lootEquipmentCatalog(t)); err != nil || profile.Inventory[0] != got {
		t.Fatal("zero pickup changed rental")
	}
}
