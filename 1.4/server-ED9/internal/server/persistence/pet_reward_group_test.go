package persistence

import (
	"errors"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
)

func TestPetRewardGroupMaterialSQLiteAndReplay(t *testing.T) {
	store, _ := codexTestStore(t)
	const uin uint32 = 1000401
	profile := game.DefaultPlayerProfile()
	profile.Inventory = nil
	if err := store.Save(t.Context(), uin, profile); err != nil {
		t.Fatal(err)
	}
	at := time.Now()
	petTestDailyRaw(t, store, uin, at, 0, 5000)
	profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(21001, 10)}
	growth := map[uint32]PetGrowth{uin: {CodexAt: at, CodexMaterials: map[uint32]uint32{21001: 10}, MaterialEffects: map[uint32]PetRewardBonus{21001: {BasisPoints: 5000, DoubleApplied: true}}}}
	apply := func() error {
		return store.SaveMatchProfilesWithPetGrowth(t.Context(), map[uint32]game.PlayerProfile{uin: profile}, growth, map[uint32]uint32{uin: 701}, c29Nonce)
	}
	if err := apply(); err != nil {
		t.Fatal(err)
	}
	check := func() {
		got, err := store.Load(t.Context(), uin)
		if err != nil || len(got.Inventory) != 1 || got.Inventory[0].NumOfItem != 30 {
			t.Fatalf("10*(1+.5+.5+1) got%+v err%v", got.Inventory, err)
		}
	}
	check()
	if err := apply(); !errors.Is(err, ErrMatchSettlementAlreadyApplied) {
		t.Fatalf("duplicate event=%v", err)
	}
	check()
}

func TestPetRewardGroupIntimacyPreservesMaximumSpouse(t *testing.T) {
	store, _ := c29Store(t)
	at := time.Now()
	petTestDailyRaw(t, store, 1000001, at, 7500, 0)
	petTestDailyRaw(t, store, 1000002, at, 5000, 0)
	m, err := store.LoadMarriage(t.Context(), 1000001)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := store.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	value, err := applyPetMarriageBonusTx(t.Context(), tx, m, 100, PetRewardBonus{BasisPoints: 5000, DoubleApplied: true}, PetRewardBonus{BasisPoints: 10000, DoubleApplied: true}, at)
	if err != nil || value != 230 {
		t.Fatalf("max(15+10,10+20)%% plus proc100%% got%d want230 err%v", value, err)
	}
}
