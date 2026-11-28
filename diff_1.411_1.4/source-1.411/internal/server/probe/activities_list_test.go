package probe

import (
	"fmt"
	"qqtang/internal/game/activities"
	"strings"
	"testing"
	"time"
)

func TestActivityListPaginatesWithoutLongDescriptionsBlockingAllEvents(t *testing.T) {
	at := activities.DefaultConfigs()[0].StartsAt.Add(time.Hour)
	configs := make([]activities.Config, 35)
	for i := range configs {
		c := activities.DefaultConfigs()[0]
		c.ID = fmt.Sprintf("event-%03d", i)
		c.Description = strings.Repeat("活动完整介绍", 1000)
		configs[i] = c
	}
	total := 0
	for _, offset := range []int{0, 16, 32} {
		rows := activityListRows(configs, at, offset)
		if _, err := activityPackets(123, strings.Repeat("a", 32), strings.Join(rows, "\n")); err != nil {
			t.Fatal(err)
		}
		for _, row := range rows {
			if strings.HasPrefix(row, "activity\t") {
				total++
			}
		}
		if offset < 32 && rows[len(rows)-1] != fmt.Sprintf("more\t%d", offset+16) {
			t.Fatalf("missing cursor: %v", rows)
		}
	}
	if total != 35 {
		t.Fatalf("lost event: %d", total)
	}
}
