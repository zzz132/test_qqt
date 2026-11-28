package application

import (
	"errors"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestInventoryCapacityMarriageOutboxRetainsAward(t *testing.T) {
	for _, drain := range []bool{false, true} {
		name := "worker"
		if drain {
			name = "shutdown-drain"
		}
		t.Run(name, func(t *testing.T) {
			service, store, _, _ := c29MarriageFixture(t, 2)
			if _, _, err := store.SetMarriageLoyalty(t.Context(), 1, 349); err != nil {
				t.Fatal(err)
			}
			if _, err := service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{
				finalAdventure(1, 7, 100, 40000, 11000, true),
				finalAdventure(2, 7, 100, 40000, 11000, true),
			}); err != nil {
				t.Fatal(err)
			}
			profile, err := store.Load(t.Context(), 2)
			if err != nil {
				t.Fatal(err)
			}
			profile.Inventory = make([]game.ItemInfo, game.MaxInventoryKindCount)
			for i := range profile.Inventory {
				profile.Inventory[i] = game.NewPermanentItemInfo(uint16(1000+i), 1)
			}
			if err := store.Save(t.Context(), 2, profile); err != nil {
				t.Fatal(err)
			}
			at := time.Now()
			if drain {
				n, err := service.DrainAdventureMarriageRewards(t.Context(), 32)
				if n != 1 || !errors.Is(err, persistence.ErrInventoryKindLimitReached) {
					t.Fatalf("drain full backpack: n=%d err=%v", n, err)
				}
				if n, err := service.DrainAdventureMarriageRewards(t.Context(), 32); n != 0 || err != nil {
					t.Fatalf("drain hot-looped on a full backpack: n=%d err=%v", n, err)
				}
			} else {
				// The ordinary failure budget is eight. Capacity must not exhaust it.
				for i := 0; i < persistence.AdventureMarriageMaxAttempts+2; i++ {
					if n, err := service.ProcessAdventureMarriageRewards(t.Context(), at, 32); n != 1 || !errors.Is(err, persistence.ErrInventoryKindLimitReached) {
						t.Fatalf("full backpack pass %d: n=%d err=%v", i, n, err)
					}
					if jobs, err := store.PendingAdventureMarriageRewards(t.Context(), at.Add(30*time.Second), 32); err != nil || len(jobs) != 0 {
						t.Fatalf("capacity deferral polled too soon: jobs=%+v err=%v", jobs, err)
					}
					at = at.Add(time.Minute)
				}
			}
			jobs, err := store.PendingAdventureMarriageRewards(t.Context(), at.Add(48*time.Hour), 32)
			if err != nil || len(jobs) != 1 || jobs[0].Attempts != 0 || jobs[0].State != "pending" {
				t.Fatalf("capacity lost pending award: jobs=%+v err=%v", jobs, err)
			}
			c29MarriageLoyalty(t, store, 349)
			for _, id := range []uint16{1000, 1001} {
				if err := store.SetInventoryItem(t.Context(), 2, game.NewPermanentItemInfo(id, 0)); err != nil {
					t.Fatal(err)
				}
			}
			if drain {
				// Normal startup requeues a shutdown-deferred job without spending
				// attempts; this fixture calls the same store recovery directly.
				if err := store.RecoverAdventureMarriageRewards(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			if n, err := service.ProcessAdventureMarriageRewards(t.Context(), at, 32); n != 1 || err != nil {
				t.Fatalf("delivery after freeing capacity: n=%d err=%v", n, err)
			}
			c29MarriageLoyalty(t, store, 352)
			if n, err := service.ProcessAdventureMarriageRewards(t.Context(), at.Add(time.Minute), 32); n != 0 || err != nil {
				t.Fatalf("completed award replay: n=%d err=%v", n, err)
			}
			for _, uin := range []uint32{1, 2} {
				if _, err := store.Load(t.Context(), uin); err != nil {
					t.Fatalf("awarded account %d became unloadable: %v", uin, err)
				}
				for _, id := range []uint16{persistence.MarriageSmallHornItemID, persistence.MarriageHeartFireworkItemID} {
					item, found, err := store.InventoryItem(t.Context(), uin, id)
					if err != nil || !found || item.NumOfItem != 5 {
						t.Fatalf("UIN=%d item=%d: found=%t item=%+v err=%v", uin, id, found, item, err)
					}
				}
			}
		})
	}
}
