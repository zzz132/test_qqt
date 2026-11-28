package probe

import (
	"fmt"
	"testing"

	"qqtang/internal/game/moneyreward"
)

func TestAdventureDenominationTransportPaysOnceWithoutInventoryItems(t *testing.T) {
	for _, value := range []uint32{100, 200, 500} {
		t.Run(fmt.Sprint(value), func(t *testing.T) {
			f, sc := adventureCoinFixture(t, 1, value)
			if _, err := sc.battle.RecordNPCDeath(0); err != nil {
				t.Fatal(err)
			}
			if _, err := sc.battle.BeginFinalStageVictory(); err != nil {
				t.Fatal(err)
			}
			f.server.dropAdventureCoins(sc)
			if len(f.round.items) != 2 {
				t.Fatal("coin count", len(f.round.items))
			}
			var entry *activitySceneItem
			for _, item := range f.round.items {
				entry = item
			}
			want := moneyreward.GroundCoinID
			if value == 500 {
				want = moneyreward.GroundGoldCoinID
			}
			if entry.Item.ItemID != want {
				t.Fatal("wrong visual identity", entry.Item)
			}
			args := nativePickupArgs(f, entry.Item)
			wrong := entry.Item
			if want == moneyreward.GroundCoinID {
				wrong.ItemID = moneyreward.GroundGoldCoinID
			} else {
				wrong.ItemID = moneyreward.GroundCoinID
			}
			forged := append([]string(nil), args...)
			forged[1] = fmt.Sprint(wrong.ItemID)
			if err := f.server.requestActivityPickup(f.peer, "forged-denomination", forged, entry.NotBefore); err == nil {
				t.Fatal("switched denomination accepted")
			}
			f.recordEarlyActivityLanding(t, f.peer, entry)
			if err := f.server.requestActivityPickup(f.peer, "denomination", args, entry.NotBefore); err != nil {
				t.Fatal(err)
			}
			for i := 0; i < 2; i++ {
				if _, _, err := f.server.confirmActivityPickup(f.owner, append(args, "2"), entry.NotBefore); err != nil {
					t.Fatal(err)
				}
			}
			got, err := f.server.playerStore.Load(t.Context(), f.peer.UIN)
			if err != nil || got.GameInfo.Money != 100000+value {
				t.Fatal(got.GameInfo.Money, err)
			}
			for _, item := range got.Inventory {
				if moneyreward.IsGroundCoin(uint32(item.ItemID)) {
					t.Fatal("coin shell entered bag")
				}
			}
		})
	}
}
