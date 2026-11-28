package application

import (
	"strings"
	"testing"
	"time"

	"qqtang/internal/game/moneyreward"
)

func TestAdventureSettlementNeverCreditsCurrency(t *testing.T) {
	service, store, _ := adventureRewardFixture(t, 2)
	for _, uin := range []uint32{1, 2} {
		profile, err := store.Load(t.Context(), uin)
		if err != nil {
			t.Fatal(err)
		}
		profile.GameInfo.Money = 10
		if err = store.Save(t.Context(), uin, profile); err != nil {
			t.Fatal(err)
		}
	}
	// A battle pinned before the direct-payment switch retains its ground mode.
	legacyGround := moneyreward.Default().Adventure(12)
	legacyGround.Ground = true
	_, credit, err := service.ClaimAdventureCoin(t.Context(), 1, strings.Repeat("a", 64), strings.Repeat("b", 32), legacyGround, time.Now())
	if err != nil || credit.Awarded != 100 {
		t.Fatal("pickup did not pay", credit, err)
	}
	winner := finalAdventure(1, 77, 100, 50000, 12000, true)
	winner.Settlement.Reward.Final = false
	if _, err = service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{winner}); err != nil {
		t.Fatal(err)
	}
	loser := finalAdventure(2, 77, 100, 50000, 12000, false)
	for range 2 {
		if _, err = service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{loser}); err != nil {
			t.Fatal(err)
		}
	}
	newWinner := finalAdventure(2, 78, 100, 50000, 12000, true)
	if _, err = service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{newWinner}); err != nil {
		t.Fatal(err)
	}
	for uin, want := range map[uint32]uint32{1: 110, 2: 10} {
		profile, err := store.Load(t.Context(), uin)
		if err != nil || profile.GameInfo.Money != want {
			t.Fatalf("account %d wallet=%d want=%d err=%v", uin, profile.GameInfo.Money, want, err)
		}
		if profile.GameInfo.ExtPoint <= 100000 {
			t.Fatal("route experience was not settled", uin, profile.GameInfo.ExtPoint)
		}
	}
}
