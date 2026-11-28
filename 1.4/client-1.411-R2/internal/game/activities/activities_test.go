package activities

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestActivityDefaultsAndBoundaries(t *testing.T) {
	configs := DefaultConfigs()
	for _, c := range configs {
		if err := c.Validate(); err != nil {
			t.Fatalf("%s: %v", c.ID, err)
		}
	}
	halloween := configs[0]
	lottery := configs[1]
	if len(halloween.Offers) != 6 || halloween.Buy.DailyLimit != 2 || halloween.Buy.UnitPrice != 5000 {
		t.Fatal("confirmed defaults changed")
	}
	costs := map[uint16]uint32{}
	for _, o := range halloween.Offers {
		for _, c := range o.Costs {
			costs[c.ItemID] += c.Quantity
		}
	}
	if costs[CandyID] != 250 || costs[GiftBoxID] != 180 {
		t.Fatal(costs)
	}
	if halloween.EarnOpen(time.Date(2026, 11, 20, 0, 0, 0, 0, Beijing)) || !halloween.ClaimOpen(time.Date(2026, 11, 22, 23, 59, 59, 0, Beijing)) || halloween.ClaimOpen(halloween.CleanupAt) {
		t.Fatal("period boundaries")
	}
	if lottery.ClaimOpen(time.Date(2026, 11, 24, 0, 0, 0, 0, Beijing)) {
		t.Fatal("lottery end inclusive")
	}
	if DayKey(time.Date(2026, 10, 24, 16, 0, 0, 0, time.UTC)) != "2026-10-25" {
		t.Fatal("Beijing midnight")
	}
	counts := map[string]int{}
	for i := uint32(0); i < 10000; i++ {
		p, g, err := lottery.Lottery.PrizeAt(i, 0, false)
		if err != nil || g {
			t.Fatal(err)
		}
		counts[p.ID]++
	}
	for _, p := range lottery.Lottery.Prizes {
		if counts[p.ID] != int(p.Weight) {
			t.Fatal(counts)
		}
	}
	p, g, err := lottery.Lottery.PrizeAt(500, 199, false)
	if err != nil || !g || p.ID != lottery.Lottery.RarePrizeID {
		t.Fatalf("200th: %+v %v %v", p, g, err)
	}
	p, g, err = lottery.Lottery.PrizeAt(500, 399, true)
	if err != nil || g || p.ID == lottery.Lottery.RarePrizeID {
		t.Fatal("pity restarted")
	}
	if configs[2].Status != "draft" || configs[2].ClaimOpen(time.Now()) {
		t.Fatal("gift draft available")
	}
}
func TestActivityConfigRejectsBadProbabilityAndDates(t *testing.T) {
	c := DefaultConfigs()[1]
	c.Lottery.Prizes[0].Weight++
	if c.Validate() == nil {
		t.Fatal("accepted >100% pool")
	}
	c = DefaultConfigs()[0]
	c.CleanupAt = c.StartsAt
	if c.Validate() == nil {
		t.Fatal("accepted premature cleanup")
	}
}

func TestActivityConfigClientCapacity(t *testing.T) {
	offers := func(n int) []Offer {
		result := make([]Offer, n)
		for i := range result {
			result[i] = Offer{ID: fmt.Sprintf("offer-%d", i), Title: "奖励", OncePerPeriod: true, Reward: Reward{Money: 1}}
		}
		return result
	}
	drops := func(n int) []DropRule {
		result := make([]DropRule, n)
		for i := range result {
			result[i] = DropRule{Source: fmt.Sprintf("source-%d", i), ItemID: CandyID, Quantity: 1, DailyLimit: 1, MinRealPlayers: 2}
		}
		return result
	}
	items := func(n int) []ItemAmount {
		result := make([]ItemAmount, n)
		for i := range result {
			result[i] = ItemAmount{ItemID: uint16(i + 1), Quantity: 1}
		}
		return result
	}
	prizes := func(n int) []Prize {
		result := make([]Prize, n)
		for i := range result {
			result[i] = Prize{ID: fmt.Sprintf("prize-%d", i), Title: "奖品", Weight: 1, Reward: Reward{Money: 1}}
		}
		result[0].Weight = uint32(10000 - n + 1)
		return result
	}
	tests := []struct {
		name   string
		mutate func(*Config)
		valid  bool
	}{
		{"max offers", func(c *Config) { c.Offers = offers(60) }, true},
		{"too many offers", func(c *Config) { c.Offers = offers(61) }, false},
		{"max sources", func(c *Config) { c.Adventure = nil; c.BossDrops = nil; c.DropSources = drops(8) }, true},
		{"too many sources", func(c *Config) { c.DropSources = drops(9) }, false},
		{"max costs and rewards", func(c *Config) { c.Offers[0].Costs = items(30); c.Offers[0].Reward.Items = items(30) }, true},
		{"too many costs", func(c *Config) { c.Offers[0].Costs = items(31) }, false},
		{"too many rewards", func(c *Config) { c.Offers[0].Reward.Items = items(31) }, false},
		{"max prizes", func(c *Config) {
			c.Lottery = &LotteryRule{Price: 1, FirstRarePity: 1, RarePrizeID: "prize-0", Prizes: prizes(32)}
		}, true},
		{"too many prizes", func(c *Config) {
			c.Lottery = &LotteryRule{Price: 1, FirstRarePity: 1, RarePrizeID: "prize-0", Prizes: prizes(33)}
		}, false},
		{"utf8 title budget", func(c *Config) { c.Title = strings.Repeat("万", 26) }, true},
		{"long title", func(c *Config) { c.Title = strings.Repeat("万", 27) }, false},
		{"long offer title", func(c *Config) { c.Offers[0].Title = strings.Repeat("a", 81) }, false},
		{"long prize title", func(c *Config) {
			c.Lottery = DefaultConfigs()[1].Lottery
			c.Lottery.Prizes[0].Title = strings.Repeat("a", 81)
		}, false},
		{"invalid utf8 title", func(c *Config) { c.Title = string([]byte{255}) }, false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			c := DefaultConfigs()[0]
			test.mutate(&c)
			err := c.Validate()
			if (err == nil) != test.valid {
				t.Fatalf("valid=%t err=%v", test.valid, err)
			}
		})
	}
}

func TestActivityHumanMinimumRange(t *testing.T) {
	for _, n := range []uint32{0, 1, 2, 8, 9} {
		for _, adventure := range []bool{false, true} {
			c := DefaultConfigs()[0]
			if adventure {
				c.Adventure.MinRealPlayers = n
			} else {
				for i := range c.DropSources {
					c.DropSources[i].MinRealPlayers = n
				}
			}
			if got := c.Validate(); (got == nil) != (n >= 1 && n <= 8) {
				t.Fatalf("minimum %d adventure %v: %v", n, adventure, got)
			}
		}
	}
}
