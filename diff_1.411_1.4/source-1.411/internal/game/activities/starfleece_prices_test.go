package activities

import "testing"

func TestStarfleeceExchangeExactApprovedPrices(t *testing.T) {
	c := StarfleeceActivity()
	if c.ID != "starfleece-2026" || len(c.Offers) != 11 {
		t.Fatal("wrong exchange activity or offer count")
	}
	expected := map[string]struct {
		item uint16
		cost uint32
	}{
		"starfleece-pet": {28086, 500},
		"gold-helmet":    {32990, 100}, "gold-armor": {32992, 100}, "gold-cloak": {32994, 100}, "gold-spear": {32996, 100}, "gold-hall": {34000, 100},
		"silver-helmet": {32991, 100}, "silver-armor": {32993, 100}, "silver-cloak": {32995, 100}, "silver-spear": {32997, 100}, "silver-hall": {34001, 100},
	}
	for _, offer := range c.Offers {
		want, ok := expected[offer.ID]
		if !ok {
			t.Fatalf("unexpected/duplicate offer %s", offer.ID)
		}
		delete(expected, offer.ID)
		if len(offer.Costs) != 1 || offer.Costs[0].ItemID != 32738 || offer.Costs[0].Quantity != want.cost {
			t.Fatalf("offer %s wrong cost: %+v", offer.ID, offer.Costs)
		}
		if len(offer.Reward.Items) != 1 || offer.Reward.Items[0].ItemID != want.item || offer.Reward.Items[0].Quantity != 1 {
			t.Fatalf("offer %s reward changed", offer.ID)
		}
		if offer.ID == "starfleece-pet" {
			if offer.MaxPerPeriod != 2 || offer.DurationDays != 0 {
				t.Fatal("pet lifetime or claim limit changed")
			}
		} else if offer.MaxPerPeriod != 1 || offer.DurationDays != 30 {
			t.Fatal("equipment lifetime or claim limit changed")
		}
	}
	if len(expected) != 0 {
		t.Fatal("missing offers", expected)
	}
	for _, other := range DefaultConfigs() {
		if other.ID == LuckyStarID && (other.Kind != "lottery" || other.Lottery == nil || other.Lottery.Price != 5000) {
			t.Fatal("unrelated sugar lottery changed")
		}
	}
}
