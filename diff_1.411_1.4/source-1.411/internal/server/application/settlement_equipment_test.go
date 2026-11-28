package application

import (
	"testing"
	"time"

	"qqtang/internal/game/equipment"
	"qqtang/internal/game/itemcatalog"
	"qqtang/internal/protocol/game"
)

// Every returned profile replaces the online session's inventory. Equipment
// assignments live separately in SQLite and must survive each reward refresh,
// including a journal-rejected duplicate event.
func TestRewardProfilesKeepCurrentEquipmentAcrossRounds(t *testing.T) {
	for _, mode := range []string{"adventure", "competitive", "chat"} {
		t.Run(mode, func(t *testing.T) {
			service, store, _ := adventureRewardFixture(t, 1)
			catalog, err := equipment.NewCatalog([]itemcatalog.Entry{{ID: 3939, RegistryCategory: "npack"}})
			if err != nil {
				t.Fatal(err)
			}
			service.equipment = catalog
			profile, err := store.Load(t.Context(), 1)
			if err != nil {
				t.Fatal(err)
			}
			item := game.NewPermanentItemInfo(3939, 1)
			item.BuyTime = uint32(time.Now().Add(-time.Hour).Unix())
			item.AvailPeriod = 30 * game.ItemPeriodSecondsPerDay
			profile.Inventory = []game.ItemInfo{item}
			if err := store.Save(t.Context(), 1, profile); err != nil {
				t.Fatal(err)
			}
			equip := func(worn bool) {
				t.Helper()
				if err := service.ApplyEquipmentChanges(t.Context(), 1, []equipment.Change{{ItemID: 3939, RoleID: 7, Slot: equipment.SlotBackPack, Equipped: worn}}); err != nil {
					t.Fatal(err)
				}
			}
			equip(true)
			settle := func(event uint32) SettlementResult {
				t.Helper()
				var results map[uint32]SettlementResult
				var err error
				switch mode {
				case "adventure":
					results, err = service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{{UIN: 1, Settlement: AdventureSettlement{Result: game.GameResultWin, AdventurePoints: 210, PetRound: PetRoundSettlement{GameID: event}}}})
				case "competitive":
					results, err = service.ApplyCompetitiveSettlements(t.Context(), []CompetitiveSettlementRequest{{UIN: 1, Settlement: CompetitiveSettlement{Result: game.GameResultWin, Points: 210, PetRound: PetRoundSettlement{GameID: event}}}})
				case "chat":
					var loaded game.PlayerProfile
					loaded, err = service.GrantChatIdleReward(t.Context(), 1, 3, 3)
					results = map[uint32]SettlementResult{1: {Profile: loaded}}
				}
				if err != nil {
					t.Fatal(err)
				}
				return results[1]
			}
			assertItem := func(profile game.PlayerProfile, status byte) {
				t.Helper()
				if len(profile.Inventory) != 1 {
					t.Fatalf("lost equipment ownership: %+v", profile.Inventory)
				}
				want := item
				want.ItemStatus = status
				if status == game.ItemStatusActive {
					want.ItemRoleID = 7
				}
				if profile.Inventory[0] != want {
					t.Fatalf("reward profile changed equipment: %+v, want %+v", profile.Inventory[0], want)
				}
			}
			for event := uint32(101); event <= 103; event++ {
				result := settle(event)
				assertItem(result.Profile, game.ItemStatusActive)
				if mode != "chat" {
					replayed := settle(event)
					assertItem(replayed.Profile, game.ItemStatusActive)
					if replayed.Profile.GameInfo != result.Profile.GameInfo || replayed.Progression.AppliedPoints != 0 {
						t.Fatal("replayed event awarded extra points")
					}
				}
			}
			// A later refresh must use the current SQL assignment, rather than
			// restoring a cached inventory from before the player unequipped it.
			equip(false)
			assertItem(settle(104).Profile, game.ItemStatusAvailable)
			equip(true)
			if _, err := service.UpdateItemStatuses(t.Context(), 1, 7, profile, []game.ItemStatusChange{{ItemID: 3939, NewStatus: game.ItemStatusCollected}}); err != nil {
				t.Fatal(err)
			}
			assertItem(settle(105).Profile, game.ItemStatusCollected)
			if _, err := service.UpdateItemStatuses(t.Context(), 1, 7, profile, []game.ItemStatusChange{{ItemID: 3939, NewStatus: game.ItemStatusAvailable}}); err != nil {
				t.Fatal(err)
			}
			equip(true)
			current, err := store.Load(t.Context(), 1)
			if err != nil {
				t.Fatal(err)
			}
			current.Inventory[0].BuyTime = uint32(time.Now().Add(-31 * 24 * time.Hour).Unix())
			if err := store.Save(t.Context(), 1, current); err != nil {
				t.Fatal(err)
			}
			if result := settle(106); len(result.Profile.Inventory) != 0 {
				t.Fatalf("expired rental revived by reward refresh: %+v", result.Profile.Inventory)
			}
		})
	}
}

func TestPreparedPropConsumptionKeepsEquipmentForSettlement(t *testing.T) {
	service, store, _ := adventureRewardFixture(t, 1)
	catalog, err := equipment.NewCatalog([]itemcatalog.Entry{{ID: 3939, RegistryCategory: "npack"}})
	if err != nil {
		t.Fatal(err)
	}
	service.equipment = catalog
	profile, err := store.Load(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	backpack := game.NewPermanentItemInfo(3939, 1)
	prop := game.NewPermanentItemInfo(20043, 2)
	prop.ItemStatus, prop.ItemRoleID = game.ItemStatusActive, 7
	profile.Inventory = []game.ItemInfo{backpack, prop}
	if err := store.Save(t.Context(), 1, profile); err != nil {
		t.Fatal(err)
	}
	if err := service.ApplyEquipmentChanges(t.Context(), 1, []equipment.Change{{ItemID: 3939, RoleID: 7, Slot: equipment.SlotBackPack, Equipped: true}}); err != nil {
		t.Fatal(err)
	}
	for use := 1; use <= 2; use++ {
		updated, remaining, err := service.ConsumePreparedItem(t.Context(), 1, 7, profile, 20043)
		if err != nil {
			t.Fatal(err)
		}
		index := inventoryIndex(updated.Inventory, 3939)
		if index < 0 || updated.Inventory[index].ItemStatus != game.ItemStatusActive || updated.Inventory[index].ItemRoleID != 7 {
			t.Fatalf("using a prepared prop cleared equipment before settlement: %+v", updated.Inventory)
		}
		if remaining.NumOfItem != uint32(2-use) || updated.GameInfo != profile.GameInfo {
			t.Fatalf("unexpected prop count or balance: remaining=%+v, info=%+v", remaining, updated.GameInfo)
		}
		profile = updated
	}
	if _, _, err := service.ConsumePreparedItem(t.Context(), 1, 7, profile, 20043); err == nil {
		t.Fatal("an exhausted prop could be consumed again")
	}
	loaded, err := service.Load(t.Context(), 1)
	if err != nil || len(loaded.Inventory) != 1 || loaded.Inventory[0] != profile.Inventory[0] {
		t.Fatalf("prop use changed equipment ownership at rest: %+v / %v", loaded.Inventory, err)
	}
}
