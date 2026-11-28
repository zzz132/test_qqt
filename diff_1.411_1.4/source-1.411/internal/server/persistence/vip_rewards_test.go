package persistence

import (
	"errors"
	"testing"
	"time"

	"qqtang/internal/game/activities"
	"qqtang/internal/protocol/game"
)

func TestVIPPermanentRewardFormatsRejectActiveEntitlement(t *testing.T) {
	for _, id := range []uint16{VIPActiveItemID, VIPOneDayStockID, VIPSevenDayStockID} {
		items := []RewardItem{{ItemID: id, Quantity: 1}}
		for _, err := range []error{(RewardGrant{Money: 1, Items: items}).ValidateContents(), (RegistrationRewardTemplate{Enabled: true, Items: items}).Validate()} {
			if errors.Is(err, ErrInvalidReward) != (id == VIPActiveItemID) {
				t.Fatalf("id=%d: %v", id, err)
			}
		}
	}
}

func TestActivityVIPEntitlementRejectsWithoutCostsOrLotteryProgress(t *testing.T) {
	s := activityTestStore(t, 10000, game.NewPermanentItemInfo(activities.CandyID, 40))
	ctx, at := t.Context(), activityTime(24)
	cfg, _ := s.GetActivityConfig(ctx, activities.HalloweenID)
	cfg.Offers[0].Reward.Items[0].ItemID = VIPActiveItemID
	if _, err := s.SaveActivityConfig(ctx, cfg, "legacy-config"); err != nil {
		t.Fatal(err)
	}
	req := activityReq("redeem", "vip-invalid")
	req.OfferID = cfg.Offers[0].ID
	if _, err := s.ApplyActivityAction(ctx, 101, req, at); !errors.Is(err, activities.ErrInvalid) {
		t.Fatal(err)
	}
	item, _, err := s.InventoryItem(ctx, 101, activities.CandyID)
	if err != nil || item.NumOfItem != 40 {
		t.Fatalf("failed grant consumed materials: %+v %v", item, err)
	}
	cfg, _ = s.GetActivityConfig(ctx, activities.LuckyStarID)
	cfg.Lottery.Prizes[0].Reward = activities.Reward{Items: []activities.ItemAmount{{ItemID: VIPActiveItemID, Quantity: 1}}}
	if _, err := s.SaveActivityConfig(ctx, cfg, "legacy-config"); err != nil {
		t.Fatal(err)
	}
	req = activities.Request{ActivityID: cfg.ID, Action: "draw", RequestID: "vip-invalid-draw"}
	if _, err := s.applyActivityAction(ctx, 101, req, at, func() (uint32, error) { return 0, nil }); !errors.Is(err, activities.ErrInvalid) {
		t.Fatal(err)
	}
	state, err := s.ActivityState(ctx, 101, cfg.ID, at)
	if err != nil || state.Balance != 10000 || state.DrawCount != 0 || state.FirstRareObtained {
		t.Fatalf("failed grant changed lottery: %+v %v", state, err)
	}
	if _, found, err := s.InventoryItem(ctx, 101, VIPActiveItemID); err != nil || found {
		t.Fatalf("unexpected active VIP: found=%t %v", found, err)
	}
}

func TestVIPRewardStockCanBeUsedOnceAndReportsRejectionKinds(t *testing.T) {
	s := activityTestStore(t, 0)
	ctx, now := t.Context(), time.Now()
	if _, _, err := s.ActivateVIPCard(ctx, 101, VIPActiveItemID, now); !errors.Is(err, ErrInvalidVIPCard) {
		t.Fatal(err)
	}
	if _, _, err := s.ActivateVIPCard(ctx, 101, VIPOneDayStockID, now); !errors.Is(err, ErrInventoryItemMissing) {
		t.Fatal(err)
	}
	if err := s.GrantRewards(ctx, RewardGrant{UINs: []uint32{101}, Items: []RewardItem{{ItemID: VIPOneDayStockID, Quantity: 2}}}); err != nil {
		t.Fatal(err)
	}
	stock, _, _ := s.InventoryItem(ctx, 101, VIPOneDayStockID)
	if stock.BuyTime != 0 || stock.AvailPeriod != game.LocalPermanentAvailablePeriod {
		t.Fatal(stock)
	}
	changed, expiry, err := s.ActivateVIPCard(ctx, 101, VIPOneDayStockID, now)
	if err != nil || len(changed) != 2 || changed[0].NumOfItem != 1 || !expiry.Equal(now.Add(24*time.Hour)) {
		t.Fatalf("activation %+v %s %v", changed, expiry, err)
	}
	if _, _, err := s.ActivateVIPCard(ctx, 101, VIPOneDayStockID, now); !errors.Is(err, ErrVIPAlreadyActive) {
		t.Fatal(err)
	}
	stock, _, _ = s.InventoryItem(ctx, 101, VIPOneDayStockID)
	if stock.NumOfItem != 1 {
		t.Fatal("duplicate activation consumed another card", stock)
	}
}

func TestVIPWelcomeGiftRequiresExplicitEntitlementDuration(t *testing.T) {
	s := activityTestStore(t, 0)
	ctx, now := t.Context(), time.Now()
	gift := WelcomeGiftCampaign{ID: "vip-bundle", Money: 1000, Items: []game.ItemInfo{
		game.NewPermanentItemInfo(20044, 1), game.NewPermanentItemInfo(VIPActiveItemID, 1),
	}}
	if _, err := s.ClaimWelcomeGift(ctx, 101, gift, now); err == nil {
		t.Fatal("permanent VIP bundle accepted")
	}
	profile, err := s.Load(ctx, 101)
	if err != nil || profile.GameInfo.Money != 0 || len(profile.Inventory) != 0 {
		t.Fatalf("partial bundle: %+v %v", profile, err)
	}
	// Correcting the same campaign must remain claimable and preserve the
	// explicitly configured welcome entitlement instead of requiring stock.
	gift.Items = gift.Items[:1]
	gift.TimedItems = []WelcomeTimedItem{{ItemID: VIPActiveItemID, DurationDays: 7}}
	if result, err := s.ClaimWelcomeGift(ctx, 101, gift, now); err != nil || !result.Claimed {
		t.Fatalf("timed VIP gift: %+v %v", result, err)
	}
	item, found, err := s.InventoryItem(ctx, 101, VIPActiveItemID)
	if err != nil || !found || item.BuyTime != uint32(now.Unix()) || item.AvailPeriod != 7*24*60*60 {
		t.Fatalf("timed VIP: %+v %v", item, err)
	}
}
