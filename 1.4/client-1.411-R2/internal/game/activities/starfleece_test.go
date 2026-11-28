package activities

import (
	"testing"
	"time"
)

func TestStarfleeceActivityDefaults(t *testing.T) {
	c := StarfleeceActivity()
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		id       uint32
		boss     string
		quantity uint32
	}{
		{217, "jie_prince", 2}, {311, "jie_prince", 2}, {218, "golden_prince", 4}, {310, "golden_prince", 4},
	} {
		sources := c.BossSourcesForMap(tc.boss, tc.id)
		if len(sources) != 1 {
			t.Fatalf("map %d has %d rolls", tc.id, len(sources))
		}
		rule, ok := c.Drop(sources[0])
		if !ok || rule.ItemID != StarfleeceStarID || rule.Quantity != tc.quantity || rule.ChanceBPS != 5000 || rule.MinRealPlayers != 1 || rule.DailyLimit != 0 {
			t.Fatalf("map %d: %+v", tc.id, rule)
		}
	}
	if len(c.BossSourcesForMap("jie_prince", 219)) != 0 || len(c.BossSourcesForMap("golden_prince", 217)) != 0 || len(c.BossSourcesForMap("sailor", 11)) != 0 {
		t.Fatal("star drop escaped the confirmed encounters")
	}
	c.BossDrops.Bosses[0].Drops[0].Enabled = false
	if len(c.BossSourcesForMap("jie_prince", 217)) != 0 || len(c.BossSourcesForMap("jie_prince", 311)) != 1 {
		t.Fatal("one map switch affected the other map")
	}
	if !c.DropOpen(c.EarnEndsAt.Add(-time.Second)) || c.DropOpen(c.EarnEndsAt) || !c.ClaimOpen(c.EarnEndsAt) || c.ClaimOpen(c.ClaimEndsAt) || !c.CleanupAt.Equal(c.ClaimEndsAt) {
		t.Fatal("wrong activity boundary")
	}
	if c.Login.Quantity != 5 || c.Buy.UnitPrice != 5000 || c.Buy.DailyLimit != 3 || c.EarnEndsAt.Day() != 4 || c.ClaimEndsAt.Day() != 7 {
		t.Fatal("wrong prices or deadlines")
	}
	cost := []uint32{120, 20, 20, 20, 20, 15, 15, 15, 15, 15, 10}
	if len(c.Offers) != len(cost) {
		t.Fatal(c.Offers)
	}
	for i, o := range c.Offers {
		if o.Costs[0].Quantity != cost[i] || o.Costs[0].ItemID != StarfleeceStarID {
			t.Fatal(o)
		}
		if i == 0 {
			if o.PeriodLimit() != 2 || o.DurationDays != 0 || o.Reward.Items[0].ItemID != 28086 {
				t.Fatal(o)
			}
		} else if o.PeriodLimit() != 1 || o.DurationDays != 30 {
			t.Fatal(o)
		}
	}
}
