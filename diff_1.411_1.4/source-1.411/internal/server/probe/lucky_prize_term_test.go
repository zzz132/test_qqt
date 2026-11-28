package probe

import (
	"strings"
	"testing"
	"time"

	"qqtang/internal/game/activities"
	"qqtang/internal/game/petplan"
)

func TestLuckyPrizeRowsExposeActualTerms(t *testing.T) {
	cfg := activities.DefaultConfigs()[1]
	rows := activityStateRows(cfg, activities.State{}, time.Now())
	seen := map[string]string{}
	for _, row := range rows {
		parts := strings.Split(row, "\t")
		if len(parts) >= 3 && parts[0] == "prize" {
			seen[parts[1]] = parts[2]
		}
	}
	if len(seen) != 29 {
		t.Fatalf("prizes=%d", len(seen))
	}
	var timed, permanentPets int
	for _, prize := range cfg.Lottery.Prizes {
		title := seen[prize.ID]
		if prize.DurationDays != 0 {
			timed++
			if !strings.Contains(title, "（30天）") {
				t.Fatalf("term missing for %s: %q", prize.ID, title)
			}
			continue
		}
		for _, item := range prize.Reward.Items {
			if _, pet := petplan.ByCardItem(item.ItemID); pet {
				permanentPets++
				if !strings.Contains(title, "（永久）") {
					t.Fatalf("permanent pet missing: %q", title)
				}
			}
		}
	}
	if timed != 18 || permanentPets != 2 {
		t.Fatalf("unexpected term categories %d/%d", timed, permanentPets)
	}
}

func TestLuckyMixedRewardTermDoesNotLabelCurrencyAsExpiring(t *testing.T) {
	cfg := activities.DefaultConfigs()[1]
	cfg.Lottery.Prizes = []activities.Prize{{ID: "mixed", Title: "GM old label", Weight: 1,
		DurationDays: 30, Reward: activities.Reward{Money: 50, Items: []activities.ItemAmount{{ItemID: 32014, Quantity: 2}}}}}
	for _, row := range activityStateRows(cfg, activities.State{}, time.Now()) {
		if strings.HasPrefix(row, "prize\tmixed\t") {
			parts := strings.Split(row, "\t")
			if !strings.Contains(parts[2], "×2（30天）") || !strings.Contains(parts[2], "糖币×50") || strings.Contains(parts[2], "糖币×50（30天）") || strings.Contains(parts[2], "GM old label") {
				t.Fatalf("inaccurate real reward label: %q", parts[2])
			}
			return
		}
	}
	t.Fatal("mixed prize row absent")
}
