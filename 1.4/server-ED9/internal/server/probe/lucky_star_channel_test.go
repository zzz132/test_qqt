package probe

import (
	"fmt"
	"qqtang/internal/game/activities"
	"strings"
	"testing"
	"time"
)

func TestLuckyStarChannelSeparatedBeforePagination(t *testing.T) {
	// Both channels must be open; production event dates can move in GM/defaults.
	at := activities.DefaultConfigs()[0].StartsAt.Add(time.Hour)
	configs := []activities.Config{}
	for i := 0; i < 18; i++ {
		for j, c := range activities.DefaultConfigs()[:2] {
			c.ID = fmt.Sprintf("period-%d-%d", j, i)
			configs = append(configs, c)
		}
	}
	for _, lottery := range []bool{false, true} {
		total := 0
		for _, offset := range []int{0, 16} {
			rows := activityChannelRows(configs, at, offset, lottery)
			for _, row := range rows {
				if strings.HasPrefix(row, "activity\t") {
					total++
					want := "period-0-"
					if lottery {
						want = "period-1-"
					}
					if !strings.Contains(row, want) {
						t.Fatal("cross-channel", row)
					}
				}
			}
			if offset == 0 && rows[len(rows)-1] != "more\t16" {
				t.Fatal(rows)
			}
		}
		if total != 18 {
			t.Fatal(total)
		}
	}
}

func TestLuckyStarStateIncludesConfiguredGrade(t *testing.T) {
	c := activities.DefaultConfigs()[1]
	found := false
	for i := range c.Lottery.Prizes {
		if c.Lottery.Prizes[i].ID == activities.LuckyStarMoneyDedicatedPrizeID {
			c.Lottery.Prizes[i].Grade = "B"
			found = true
			break
		}
	}
	if !found {
		t.Fatal("missing configured money prize")
	}
	rows := activityStateRows(c, activities.State{}, time.Now())
	for _, row := range rows {
		if strings.HasPrefix(row, "prize\t"+activities.LuckyStarMoneyDedicatedPrizeID+"\t") {
			if !strings.HasSuffix(row, "\tB") {
				t.Fatal(row)
			}
			return
		}
	}
	t.Fatal("missing money prize")
}

func TestLuckyStarEntryUsesServerWindow(t *testing.T) {
	c := activities.DefaultConfigs()[1]
	for _, test := range []struct {
		name string
		at   time.Time
		want string
	}{
		{"before", c.StartsAt.Add(-time.Millisecond), "lottery-entry\t0\t0"},
		{"start", c.StartsAt, "lottery-entry\t1\t30000"},
		{"last-second", c.ClaimEndsAt.Add(-time.Second), "lottery-entry\t1\t1000"},
		{"end", c.ClaimEndsAt, "lottery-entry\t0\t0"},
		{"after", c.ClaimEndsAt.Add(time.Hour), "lottery-entry\t0\t0"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := luckyStarEntryRow([]activities.Config{c}, test.at); got != test.want {
				t.Fatal(got, test.want)
			}
		})
	}
	at := c.StartsAt.Add(time.Hour)
	for _, mutate := range []func(*activities.Config){
		func(c *activities.Config) { c.Status = "draft" },
		func(c *activities.Config) { c.DisplayEnabled = false },
		func(c *activities.Config) { c.Kind = "exchange" },
		func(c *activities.Config) { c.Lottery = nil },
	} {
		copy := c
		mutate(&copy)
		if got := luckyStarEntryRow([]activities.Config{copy}, at); got != "lottery-entry\t0\t0" {
			t.Fatal(got)
		}
	}
	c.ClaimEnabled = false // Visibility and pause-drawing switches remain independent.
	if got := luckyStarEntryRow([]activities.Config{c}, at); got != "lottery-entry\t1\t30000" {
		t.Fatal(got)
	}
	second := c
	second.ClaimEndsAt = c.ClaimEndsAt.Add(time.Hour)
	if got := luckyStarEntryRow([]activities.Config{c, second}, c.ClaimEndsAt); got != "lottery-entry\t1\t30000" {
		t.Fatal(got)
	}
}
