package probe

import (
	"fmt"
	"testing"
	"time"

	"qqtang/internal/game/activities"
	"qqtang/internal/protocol/game"
)

func TestStarfleeceActivityBossGroundDropsAndPickup(t *testing.T) {
	catalog := bossLimitClientCatalog(t)
	for _, tc := range []struct {
		mapID uint32
		boss  string
		count int
	}{
		{217, "jie_prince", 2}, {311, "jie_prince", 2}, {218, "golden_prince", 4}, {310, "golden_prince", 4}, {219, "jie_prince", 0},
	} {
		t.Run(fmt.Sprint(tc.mapID), func(t *testing.T) {
			f := newActivityProbeFixture(t, tc.boss)
			cleanupTestTCPSenders(t, f.server)
			f.server.mapCatalog = catalog
			f.startRound(t, 78, tc.mapID, tc.boss)
			ctx := t.Context()
			cfg, err := f.server.playerStore.GetActivityConfig(ctx, activities.StarfleeceActivityID)
			if err != nil {
				t.Fatal(err)
			}
			now := time.Now()
			cfg.StartsAt, cfg.EarnEndsAt, cfg.ClaimEndsAt = now.Add(-time.Hour), now.Add(time.Hour), now.Add(2*time.Hour)
			cfg.CleanupAt = cfg.ClaimEndsAt
			for i := range cfg.BossDrops.Bosses {
				for j := range cfg.BossDrops.Bosses[i].Drops {
					cfg.BossDrops.Bosses[i].Drops[j].ChanceBPS = 10000
				}
			}
			if _, err = f.server.playerStore.SaveActivityConfig(ctx, cfg, "test"); err != nil {
				t.Fatal(err)
			}
			// Simulate a solo encounter by leaving just the owner routed to the game.
			f.peer.liveRoomID.Store(0)
			death := game.PlayerDeathEvent{PlayerID: 30001}
			f.server.dropBossActivity(f.round.roomID, f.round.matchID, death)
			f.server.dropBossActivity(f.round.roomID, f.round.matchID, death)
			if len(f.round.items) != tc.count {
				t.Fatalf("solo map %d: %d items, want %d", tc.mapID, len(f.round.items), tc.count)
			}
			for _, entry := range f.round.items {
				if entry.Item.ItemID != uint32(activities.StarfleeceStarID) {
					t.Fatal(entry)
				}
				f.recordEarlyActivityLanding(t, f.owner, entry)
				entry.NotBefore = now
				args := nativePickupArgs(f, entry.Item)
				if err = f.server.requestActivityPickup(f.owner, fmt.Sprintf("star-%d-%d", entry.Item.Row, entry.Item.Col), args, time.Now()); err != nil {
					t.Fatal(err)
				}
				_, changed, err := f.server.confirmActivityPickup(f.owner, append(args, fmt.Sprint(f.owner.Profile.PlayerID)), time.Now())
				if err != nil || len(changed) != 1 || changed[0] != activities.StarfleeceStarID {
					t.Fatalf("pickup %v %v", changed, err)
				}
			}
			profile, err := f.server.playerStore.Load(ctx, f.owner.UIN)
			if err != nil || inventoryQuantity(profile.Inventory, activities.StarfleeceStarID) != uint32(tc.count) {
				t.Fatalf("inventory %v %v", profile.Inventory, err)
			}
		})
	}
}
