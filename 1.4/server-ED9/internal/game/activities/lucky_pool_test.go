package activities

import (
	"encoding/json"
	"os"
	"testing"
)

// The shipped default Lucky Star period now carries the reviewed 29-prize
// November pool. The retired 13-prize weights are asserted by the migration
// helpers instead (internal/server/persistence/lucky_monthly_rewards.go), so
// this test guards the default configuration itself.
func TestLuckyStarReviewedPool20261028(t *testing.T) {
	c := DefaultConfigs()[1]
	if c.ID != LuckyStarID {
		t.Fatalf("default config index 1 is %q", c.ID)
	}
	if path := os.Getenv("QQT_LUCKY_POOL_TEMPLATE_FIXTURE"); path != "" {
		data, err := json.Marshal(c)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if c.Lottery.Price != 5000 || c.Lottery.FirstRarePity != 200 || c.Lottery.RarePrizeID != "night-cat" {
		t.Fatal(c.Lottery)
	}
	if len(c.Lottery.Prizes) != 29 || c.Lottery.TotalWeight() != 10000 {
		t.Fatalf("pool %d prizes, %d weight", len(c.Lottery.Prizes), c.Lottery.TotalWeight())
	}
	want := map[string]struct {
		grade           string
		weight          uint32
		item            uint16
		quantity, money uint32
		days            uint32
	}{
		"night-cat":    {"S", 50, 28084, 1, 0, 0},
		"satan-bubble": {"A", 250, 32010, 1, 0, 30}, "satan-background": {"A", 250, 32011, 1, 0, 30}, "satan-namecard": {"A", 250, 32012, 1, 0, 30},
		"true-tome": {"B", 300, 4055, 1, 0, 0}, "vip-three-day": {"B", 300, 30123, 1, 0, 0}, "stamina-large": {"B", 300, 20043, 8, 0, 0}, "hazelnut-chocolate": {"B", 300, 26010, 1, 0, 0},
		"small-bugle": {"C", 1000, 294, 2, 0, 0}, "money-6888": {"B", 500, 0, 0, 6888, 0}, "stamina-big": {"C", 1000, 20043, 2, 0, 0},
		"money-3333": {"D", 1049, 0, 0, 3333, 0}, "rescue-pack": {"D", 2500, 20036, 6, 0, 0},
		"bubble-4034": {"A", 250, 4034, 1, 0, 30},
		"bubble-1487": {"A", 250, 1487, 1, 0, 30}, "bubble-1365": {"A", 250, 1365, 1, 0, 30},
		"boss-32990": {"A", 100, 32990, 1, 0, 30}, "boss-32991": {"A", 100, 32991, 1, 0, 30},
		"boss-32992": {"A", 100, 32992, 1, 0, 30}, "boss-32993": {"A", 100, 32993, 1, 0, 30},
		"boss-32994": {"A", 100, 32994, 1, 0, 30}, "boss-32995": {"A", 100, 32995, 1, 0, 30},
		"boss-32996": {"A", 100, 32996, 1, 0, 30}, "boss-32997": {"A", 100, 32997, 1, 0, 30},
		"boss-32998": {"A", 100, 32998, 1, 0, 30}, "boss-32999": {"A", 100, 32999, 1, 0, 30},
		"boss-34000": {"A", 100, 34000, 1, 0, 30}, "boss-34001": {"A", 100, 34001, 1, 0, 30},
		"starfleece-pet": {"S", 1, 28086, 1, 0, 0},
	}
	if len(c.Lottery.Prizes) != len(want) {
		t.Fatal(len(c.Lottery.Prizes))
	}
	for _, prize := range c.Lottery.Prizes {
		x, ok := want[prize.ID]
		if !ok || prize.Grade != x.grade || prize.Weight != x.weight || prize.Reward.Money != x.money || prize.DurationDays != x.days {
			t.Fatal(prize)
		}
		if prize.UniquePerRound {
			t.Fatalf("prize %q must keep a fixed pool weight", prize.ID)
		}
		if x.item != 0 {
			if len(prize.Reward.Items) != 1 || prize.Reward.Items[0] != (ItemAmount{x.item, x.quantity}) {
				t.Fatal(prize)
			}
		} else if len(prize.Reward.Items) != 0 {
			t.Fatal(prize)
		}
	}
	// The 28083 frost-moon card belongs to the Halloween period only.
	for _, prize := range c.Lottery.Prizes {
		for _, item := range prize.Reward.Items {
			if item.ItemID == 28083 {
				t.Fatal("frost-moon card remains in new default pool")
			}
		}
	}
}
