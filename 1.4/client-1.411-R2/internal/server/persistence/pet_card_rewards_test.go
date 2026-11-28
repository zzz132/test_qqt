package persistence

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"qqtang/internal/protocol/game"
)

func TestDuplicatePetCardsStackWithoutChangingMoneyOrDailyCap(t *testing.T) {
	ctx := context.Background()
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	const uin = uint32(1_000_001)
	seed := game.DefaultPlayerProfile()
	seed.GameInfo.Money = 0
	if _, err := store.LoadOrCreate(ctx, uin, seed); err != nil {
		t.Fatal(err)
	}
	if amount, err := store.ReserveDailyMoney(ctx, uin, "2026-09-25", 50_000, 50_000); err != nil || amount != 50_000 {
		t.Fatalf("fill daily limit: amount=%d err=%v", amount, err)
	}
	check := func(cardID uint16, quantity, money uint32) {
		t.Helper()
		profile, loadErr := store.Load(ctx, uin)
		if loadErr != nil || profile.GameInfo.Money != money {
			t.Fatalf("balance after card %d = %d, err=%v, want %d", cardID, profile.GameInfo.Money, loadErr, money)
		}
		item, found, itemErr := store.InventoryItem(ctx, uin, cardID)
		if itemErr != nil || found != (quantity != 0) || (found && item.NumOfItem != quantity) {
			t.Fatalf("card %d item=%+v found=%t err=%v, want quantity %d", cardID, item, found, itemErr, quantity)
		}
	}
	grant := func(cardID uint16, quantity uint32) {
		t.Helper()
		if _, grantErr := store.ExchangeInventoryItems(ctx, uin, nil, []game.ItemInfo{game.NewPermanentItemInfo(cardID, quantity)}); grantErr != nil {
			t.Fatal(grantErr)
		}
	}
	// The first unadopted S card remains usable. A save of the committed
	// profile cannot produce another reward.
	grant(28047, 1)
	check(28047, 1, 0)
	profile, err := store.Load(ctx, uin)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Save(ctx, uin, profile); err != nil {
		t.Fatal(err)
	}
	check(28047, 1, 0)
	grant(28047, 2)
	check(28047, 3, 0)
	// All grades keep their physical cards; none award duplicate currency.
	grant(28017, 2)
	check(28017, 2, 0)
	grant(28029, 2)
	check(28029, 2, 0)
	if amount, err := store.ReserveDailyMoney(ctx, uin, "2026-09-25", 1, 50_000); err != nil || amount != 0 {
		t.Fatalf("daily ledger changed by card stacking: amount=%d err=%v", amount, err)
	}
}

func TestOwnedAndReleasedCodexPetCardsKeepAllStock(t *testing.T) {
	ctx := context.Background()
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	const uin = uint32(1_000_001)
	seed := game.DefaultPlayerProfile()
	seed.GameInfo.Money = 0
	if _, err := store.LoadOrCreate(ctx, uin, seed); err != nil {
		t.Fatal(err)
	}
	pet, err := store.GrantPet(ctx, uin, 25057, "独角兽")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.ExchangeInventoryItems(ctx, uin, nil, []game.ItemInfo{game.NewPermanentItemInfo(28057, 2)}); err != nil {
		t.Fatal(err)
	}
	if item, found, err := store.InventoryItem(ctx, uin, 28057); err != nil || !found || item.NumOfItem != 2 {
		t.Fatalf("owned pet card did not stack: item=%+v found=%t err=%v", item, found, err)
	}
	profile, err := store.Load(ctx, uin)
	if err != nil || profile.GameInfo.Money != 0 {
		t.Fatalf("owned pet duplicate balance=%d err=%v, want 0", profile.GameInfo.Money, err)
	}
	// Releasing a pet preserves its acquired codex entry and allows new cards.
	if removed, err := store.DeletePet(ctx, uin, pet.PetID); err != nil || !removed {
		t.Fatalf("release pet: removed=%t err=%v", removed, err)
	}
	entries, err := store.ListSPetCodex(ctx, uin)
	if err != nil || !entries[8].Acquired {
		t.Fatalf("released pet lost codex entry: entries=%+v err=%v", entries, err)
	}
	if _, err := store.ExchangeInventoryItems(ctx, uin, nil, []game.ItemInfo{game.NewPermanentItemInfo(28057, 1)}); err != nil {
		t.Fatal(err)
	}
	item, found, err := store.InventoryItem(ctx, uin, 28057)
	if err != nil || !found || item.NumOfItem != 3 {
		t.Fatalf("legacy stock lost: item=%+v found=%t err=%v", item, found, err)
	}
	profile, err = store.Load(ctx, uin)
	if err != nil || profile.GameInfo.Money != 0 {
		t.Fatalf("later copy balance=%d err=%v, want 0", profile.GameInfo.Money, err)
	}
}

func TestPetCardSettlementSaveAndExchangeKeepCardsAndRejectReplay(t *testing.T) {
	ctx := context.Background()
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	const uin = uint32(1_000_001)
	seed := game.DefaultPlayerProfile()
	seed.GameInfo.Money = 0
	if _, err := store.LoadOrCreate(ctx, uin, seed); err != nil {
		t.Fatal(err)
	}
	profile, err := store.Load(ctx, uin)
	if err != nil {
		t.Fatal(err)
	}
	if err := profile.SetPermanentInventoryItem(28047, 2); err != nil {
		t.Fatal(err)
	}
	staleMatchProfile := profile
	const nonce = "00112233445566778899aabbccddeeff"
	if err := store.SaveMatchProfilesWithPetGrowth(ctx, map[uint32]game.PlayerProfile{uin: profile}, nil, map[uint32]uint32{uin: 42}, nonce); err != nil {
		t.Fatal(err)
	}
	profile, err = store.Load(ctx, uin)
	if err != nil || profile.GameInfo.Money != 0 {
		t.Fatalf("settlement duplicate balance=%d err=%v, want 0", profile.GameInfo.Money, err)
	}
	item, found, err := store.InventoryItem(ctx, uin, 28047)
	if err != nil || !found || item.NumOfItem != 2 {
		t.Fatalf("settlement retained card=%+v found=%t err=%v", item, found, err)
	}
	if err := store.SaveMatchProfilesWithPetGrowth(ctx, map[uint32]game.PlayerProfile{uin: staleMatchProfile}, nil, map[uint32]uint32{uin: 42}, nonce); !errors.Is(err, ErrMatchSettlementAlreadyApplied) {
		t.Fatalf("stale match replay was accepted: %v", err)
	}
	if err := store.SaveProfiles(ctx, map[uint32]game.PlayerProfile{uin: profile}); err != nil {
		t.Fatal(err)
	}
	profile, err = store.Load(ctx, uin)
	if err != nil || profile.GameInfo.Money != 0 {
		t.Fatalf("repeated save re-awarded duplicate: money=%d err=%v", profile.GameInfo.Money, err)
	}
	changed, err := store.ExchangeInventoryItems(ctx, uin, nil, []game.ItemInfo{game.NewPermanentItemInfo(28047, 1)})
	if err != nil {
		t.Fatal(err)
	}
	if len(changed) != 1 || changed[0].NumOfItem != 3 {
		t.Fatalf("exchange returned incorrect committed inventory: %+v", changed)
	}
	profile, err = store.Load(ctx, uin)
	if err != nil || profile.GameInfo.Money != 0 {
		t.Fatalf("exchange duplicate balance=%d err=%v, want 0", profile.GameInfo.Money, err)
	}
}

func TestAbsoluteGMInventorySetCannotMintDuplicateCardCompensationOnRetry(t *testing.T) {
	ctx := context.Background()
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	const uin = uint32(1_000_001)
	seed := game.DefaultPlayerProfile()
	seed.GameInfo.Money = 0
	if _, err := store.LoadOrCreate(ctx, uin, seed); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := store.SetInventoryItem(ctx, uin, game.NewPermanentItemInfo(28047, 3)); err != nil {
			t.Fatal(err)
		}
	}
	profile, err := store.Load(ctx, uin)
	if err != nil || profile.GameInfo.Money != 0 {
		t.Fatalf("absolute GM retry minted money=%d err=%v", profile.GameInfo.Money, err)
	}
	item, found, err := store.InventoryItem(ctx, uin, 28047)
	if err != nil || !found || item.NumOfItem != 3 {
		t.Fatalf("absolute GM inventory changed: item=%+v found=%t err=%v", item, found, err)
	}
}

func TestOwnedPetCardUsesNormalInventoryCapacity(t *testing.T) {
	ctx := context.Background()
	const uin = uint32(1_000_001)
	profile := game.DefaultPlayerProfile()
	profile.GameInfo.Money = 100_000
	store := openInventoryKindLimitStore(t, uin, profile)
	defer store.Close()
	if _, err := store.GrantPet(ctx, uin, 25057, "独角兽"); err != nil {
		t.Fatal(err)
	}
	for _, grant := range []struct {
		name string
		run  func() error
	}{
		{"exchange", func() error {
			_, err := store.ExchangeInventoryItems(ctx, uin, nil, []game.ItemInfo{game.NewPermanentItemInfo(28057, 1)})
			return err
		}},
		{"purchase", func() error {
			_, err := store.PurchaseInventoryItem(ctx, uin, game.NewPermanentItemInfo(28057, 1), 1_000, true)
			return err
		}},
	} {
		if err := grant.run(); !errors.Is(err, ErrInventoryKindLimitReached) {
			t.Fatalf("%s full bag accepted a new card kind: %v", grant.name, err)
		}
		committed, err := store.Load(ctx, uin)
		if err != nil || committed.GameInfo.Money != 100_000 || len(committed.Inventory) != game.MaxInventoryKindCount {
			t.Fatalf("%s changed balance or inventory: %+v err=%v", grant.name, committed, err)
		}
	}
	// An existing card stack can still grow with a full inventory.
	if _, err := store.ExchangeInventoryItems(ctx, uin, []InventoryConsumption{{UIN: uin, ItemID: 1_000, Quantity: 1}}, []game.ItemInfo{game.NewPermanentItemInfo(28057, 1)}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ExchangeInventoryItems(ctx, uin, nil, []game.ItemInfo{game.NewPermanentItemInfo(28057, 2)}); err != nil {
		t.Fatal(err)
	}
	if item, found, err := store.InventoryItem(ctx, uin, 28057); err != nil || !found || item.NumOfItem != 3 {
		t.Fatalf("full-bag existing stack: item=%+v found=%t err=%v", item, found, err)
	}

	if _, err := store.ExchangeInventoryItems(ctx, uin, nil, []game.ItemInfo{game.NewPermanentItemInfo(20_001, 1)}); !errors.Is(err, ErrInventoryKindLimitReached) {
		t.Fatalf("ordinary 501st item was accepted: %v", err)
	}
}
