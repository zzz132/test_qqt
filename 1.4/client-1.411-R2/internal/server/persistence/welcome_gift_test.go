package persistence

import (
	"context"
	"math"
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
)

func testOpeningGift() WelcomeGiftCampaign {
	return WelcomeGiftCampaign{
		ID: "opening-test", PetTypeID: 25040, PetName: "嫦娥玉兔",
		Money:                 10_000,
		PurpleDiamondDuration: 30 * 24 * time.Hour,
		Items: []game.ItemInfo{
			game.NewPermanentItemInfo(20044, 100),
			game.NewPermanentItemInfo(20050, 100),
			game.NewPermanentItemInfo(402, 10),
			game.NewPermanentItemInfo(436, 10),
		},
	}
}

func testWelcomeProfile() game.PlayerProfile {
	profile := game.DefaultPlayerProfile()
	profile.GameInfo.Money = 0
	return profile
}

func TestWelcomeGiftClaimsOnceForExistingAccount(t *testing.T) {
	ctx := context.Background()
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	const uin = 1_000_001
	if err := store.Save(ctx, uin, testWelcomeProfile()); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 9, 25, 12, 0, 0, 0, time.UTC)
	for index := range 2 {
		result, claimErr := store.ClaimWelcomeGift(ctx, uin, testOpeningGift(), now.Add(time.Duration(index)*time.Hour))
		if claimErr != nil || result.Claimed != (index == 0) || result.PetPending {
			t.Fatalf("claim %d = %+v, %v", index, result, claimErr)
		}
	}
	profile, err := store.Load(ctx, uin)
	if err != nil {
		t.Fatal(err)
	}
	if profile.GameInfo.Money != 10_000 {
		t.Fatalf("gift money after repeat login = %d, want 10000", profile.GameInfo.Money)
	}
	for itemID, want := range map[uint16]uint32{20044: 100, 20050: 100, 402: 10, 436: 10} {
		found := false
		for _, item := range profile.Inventory {
			if item.ItemID == itemID {
				found = true
				if item.NumOfItem != want || item.AvailPeriod != game.LocalPermanentAvailablePeriod {
					t.Fatalf("gift item %d = %+v, want %d permanent", itemID, item, want)
				}
			}
		}
		if !found {
			t.Fatalf("gift item %d missing", itemID)
		}
	}
	pets, err := store.ListPets(ctx, uin)
	if err != nil || len(pets) != 1 || pets[0].PetTypeID != 25040 {
		t.Fatalf("gift pets = %+v, %v", pets, err)
	}
	if profile.Identity&uint32(game.IdentityPurpleDiamond) != 0 {
		t.Fatal("temporary purple diamond became permanent")
	}
	active, err := store.EffectiveIdentity(ctx, uin, profile.Identity, now.Add(29*24*time.Hour))
	if err != nil || active&uint32(game.IdentityPurpleDiamond) == 0 {
		t.Fatalf("30-day purple diamond missing: %d, %v", active, err)
	}
	expired, err := store.EffectiveIdentity(ctx, uin, profile.Identity, now.Add(30*24*time.Hour))
	if err != nil || expired&uint32(game.IdentityPurpleDiamond) != 0 {
		t.Fatalf("30-day purple diamond did not expire: %d, %v", expired, err)
	}
}

func TestWelcomeGiftRollbackAllowsRetry(t *testing.T) {
	ctx := context.Background()
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	const uin = 1_000_002
	profile := testWelcomeProfile()
	profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(20044, math.MaxUint32)}
	if err := store.Save(ctx, uin, profile); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 9, 25, 12, 0, 0, 0, time.UTC)
	if _, err := store.ClaimWelcomeGift(ctx, uin, testOpeningGift(), now); err == nil {
		t.Fatal("expected overflow to reject entire gift")
	}
	var claims int
	if err := store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM player_welcome_claims WHERE uin = ?`, uin).Scan(&claims); err != nil || claims != 0 {
		t.Fatalf("failed grant left claim count %d, %v", claims, err)
	}
	if pets, err := store.ListPets(ctx, uin); err != nil || len(pets) != 0 {
		t.Fatalf("failed grant left pet %+v, %v", pets, err)
	}
	if identity, err := store.EffectiveIdentity(ctx, uin, 0, now); err != nil || identity != 0 {
		t.Fatalf("failed grant left identity %d, %v", identity, err)
	}
	if unchanged, err := store.Load(ctx, uin); err != nil || unchanged.GameInfo.Money != 0 {
		t.Fatalf("failed grant left money %d, %v", unchanged.GameInfo.Money, err)
	}
	profile.Inventory[0].NumOfItem = 1
	if err := store.Save(ctx, uin, profile); err != nil {
		t.Fatal(err)
	}
	if result, err := store.ClaimWelcomeGift(ctx, uin, testOpeningGift(), now); err != nil || !result.Claimed {
		t.Fatalf("retry after repair = %+v, %v", result, err)
	}
}

func TestWelcomeGiftMoneyCapacityDefersWholeClaim(t *testing.T) {
	ctx := context.Background()
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	const uin = 1_000_005
	profile := testWelcomeProfile()
	profile.GameInfo.Money = game.MaxGameMoney - 5_000
	if err := store.Save(ctx, uin, profile); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ClaimWelcomeGift(ctx, uin, testOpeningGift(), time.Now()); err == nil {
		t.Fatal("money-capacity shortage must defer the entire gift")
	}
	loaded, err := store.Load(ctx, uin)
	if err != nil || loaded.GameInfo.Money != profile.GameInfo.Money || len(loaded.Inventory) != 0 {
		t.Fatalf("deferred gift changed profile: money=%d items=%d error=%v", loaded.GameInfo.Money, len(loaded.Inventory), err)
	}
	profile.GameInfo.Money = 0
	if err := store.Save(ctx, uin, profile); err != nil {
		t.Fatal(err)
	}
	if result, err := store.ClaimWelcomeGift(ctx, uin, testOpeningGift(), time.Now()); err != nil || !result.Claimed {
		t.Fatalf("deferred gift retry = %+v, %v", result, err)
	}
}

func TestWelcomeGiftPetPendingRetriesWithoutDuplicatingItems(t *testing.T) {
	ctx := context.Background()
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	const uin = 1_000_003
	if err := store.Save(ctx, uin, testWelcomeProfile()); err != nil {
		t.Fatal(err)
	}
	for index := range game.PlayerPetsBaseCapacity {
		if _, err := store.GrantPet(ctx, uin, uint32(25001+index), "测试宠物"); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Date(2026, 9, 25, 12, 0, 0, 0, time.UTC)
	if result, err := store.ClaimWelcomeGift(ctx, uin, testOpeningGift(), now); err != nil || !result.Claimed || !result.PetPending {
		t.Fatalf("full pet slots claim = %+v, %v", result, err)
	}
	pets, err := store.ListPets(ctx, uin)
	if err != nil || len(pets) != game.PlayerPetsBaseCapacity {
		t.Fatalf("pets while pending = %d, %v", len(pets), err)
	}
	if _, err := store.DeletePet(ctx, uin, pets[0].PetID); err != nil {
		t.Fatal(err)
	}
	if result, err := store.ClaimWelcomeGift(ctx, uin, testOpeningGift(), now.Add(time.Hour)); err != nil || result.Claimed || result.PetPending {
		t.Fatalf("pending pet retry = %+v, %v", result, err)
	}
	profile, err := store.Load(ctx, uin)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range profile.Inventory {
		if item.ItemID == 20044 && item.NumOfItem != 100 {
			t.Fatalf("retry duplicated stamina item: %+v", item)
		}
	}
	pets, err = store.ListPets(ctx, uin)
	if err != nil || len(pets) != game.PlayerPetsBaseCapacity {
		t.Fatalf("pets after retry = %d, %v", len(pets), err)
	}
	found := false
	for _, pet := range pets {
		found = found || pet.PetTypeID == 25040
	}
	if !found {
		t.Fatal("pending Moon Rabbit was not delivered")
	}
}

func TestWelcomeGiftClaimSurvivesAccountDeletion(t *testing.T) {
	ctx := context.Background()
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	const uin = 1_000_004
	if err := store.Save(ctx, uin, testWelcomeProfile()); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 9, 25, 12, 0, 0, 0, time.UTC)
	if result, err := store.ClaimWelcomeGift(ctx, uin, testOpeningGift(), now); err != nil || !result.Claimed {
		t.Fatalf("first claim = %+v, %v", result, err)
	}
	if deleted, err := store.Delete(ctx, uin); err != nil || !deleted {
		t.Fatalf("delete account = %t, %v", deleted, err)
	}
	if err := store.Save(ctx, uin, testWelcomeProfile()); err != nil {
		t.Fatal(err)
	}
	if result, err := store.ClaimWelcomeGift(ctx, uin, testOpeningGift(), now.Add(time.Hour)); err != nil || result.Claimed {
		t.Fatalf("recreated account claimed again = %+v, %v", result, err)
	}
}

func TestWelcomeGiftTimedItemsStartAtClaimAndNeverBecomePermanent(t *testing.T) {
	ctx := context.Background()
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	const uin = 1_000_006
	if err := store.Save(ctx, uin, testWelcomeProfile()); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	gift := WelcomeGiftCampaign{ID: "timed-opening", TimedItems: []WelcomeTimedItem{
		{ItemID: 121, DurationDays: 7}, {ItemID: 99, DurationDays: 7},
		{ItemID: 1666, DurationYears: 10}, {ItemID: 400, DurationDays: 180},
	}}
	if result, err := store.ClaimWelcomeGift(ctx, uin, gift, now); err != nil || !result.Claimed {
		t.Fatalf("first timed grant = %+v, %v", result, err)
	}
	if result, err := store.ClaimWelcomeGift(ctx, uin, gift, now.Add(time.Hour)); err != nil || result.Claimed {
		t.Fatalf("repeat timed grant = %+v, %v", result, err)
	}
	for _, timed := range gift.TimedItems {
		var quantity, buyTime, period uint32
		if err := store.db.QueryRowContext(ctx, `SELECT quantity, buy_time, available_period FROM player_inventory WHERE uin = ? AND item_id = ?`, uin, timed.ItemID).Scan(&quantity, &buyTime, &period); err != nil {
			t.Fatal(err)
		}
		want, err := timed.periodAt(now)
		if err != nil || quantity != 1 || buyTime != uint32(now.Unix()) || period != want || period == game.LocalPermanentAvailablePeriod {
			t.Fatalf("timed gift %d = quantity %d, bought %d, period %d; want %d, err %v", timed.ItemID, quantity, buyTime, period, want, err)
		}
	}
	loaded, err := store.Load(ctx, uin)
	if err != nil || len(loaded.Inventory) != len(gift.TimedItems) {
		t.Fatalf("timed gift login inventory = %+v, %v", loaded.Inventory, err)
	}
	if err := store.Save(ctx, uin, loaded); err != nil {
		t.Fatal(err)
	}
	for _, timed := range gift.TimedItems {
		var period uint32
		if err := store.db.QueryRowContext(ctx, `SELECT available_period FROM player_inventory WHERE uin = ? AND item_id = ?`, uin, timed.ItemID).Scan(&period); err != nil || period == game.LocalPermanentAvailablePeriod {
			t.Fatalf("saved timed gift %d became permanent: %d, %v", timed.ItemID, period, err)
		}
	}
}
