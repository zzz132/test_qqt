package probe

import (
	"strings"
	"testing"

	"qqtang/internal/game/activities"
)

func TestLuckyTenReceiptKeepsOrderedSnapshotAndLegacySingle(t *testing.T) {
	award := activities.Result{PrizeID: "last", MoneyCost: 50000}
	if rows := activityDrawReceiptRows(award); len(rows) != 1 || rows[0] != "draw-result\tlast\t0" {
		t.Fatal(rows)
	}
	for i := 0; i < 10; i++ {
		award.Draws = append(award.Draws, activities.DrawAward{PrizeID: "last", Title: "GM奖励", Reward: activities.Reward{Items: []activities.ItemAmount{{ItemID: 28083, Quantity: 1}}}, Guaranteed: i == 3})
	}
	rows := activityDrawReceiptRows(award)
	if len(rows) != 12 || rows[1] != "draw-batch\t10\t50000" || rows[5] != "draw-item\t3\tlast\tGM奖励\t28083\t1\t1" {
		t.Fatal(rows)
	}
	c := activities.DefaultConfigs()[1]
	rows = append(rows, activityStateRows(c, activities.State{}, c.StartsAt)...)
	if _, err := activityPackets(101, "batch", strings.Join(rows, "\n")); err != nil {
		t.Fatal(err)
	}
}

func TestLuckyTenReceiptUsesStoredTermAndDeclaresCurrentRule(t *testing.T) {
	for _, days := range []uint32{30, 180} {
		award := activities.Result{PrizeID: "timed", MoneyCost: 50000}
		for i := 0; i < 10; i++ {
			award.Draws = append(award.Draws, activities.DrawAward{PrizeID: "timed", Title: "外观", DurationDays: days,
				Reward: activities.Reward{Items: []activities.ItemAmount{{ItemID: 32014, Quantity: 1}}}})
		}
		rows := activityDrawReceiptRows(award)
		term := "（30天）"
		if days == 180 {
			term = "（180天）"
		}
		if len(rows) != 12 || !strings.Contains(rows[2], "\t外观"+term+"\t32014\t1\t0") {
			t.Fatalf("stored %d-day receipt: %v", days, rows)
		}
	}
	cfg := activities.DefaultConfigs()[1]
	if cfg.ID != activities.LuckyStarID {
		t.Fatal(cfg.ID)
	}
	rows := activityStateRows(cfg, activities.State{}, cfg.StartsAt)
	if !strings.Contains(strings.Join(rows, "\n"), "30天外观十连为180天") {
		t.Fatal("missing old-schema-compatible term note")
	}
}
