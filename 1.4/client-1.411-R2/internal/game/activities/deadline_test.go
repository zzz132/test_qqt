package activities

import (
	"testing"
	"time"
)

func TestActivityLinkedDeadlineBeijingCalendar(t *testing.T) {
	for _, tc := range []struct{ end, start string }{
		{"2026-11-25T00:00:00+08:00", "2026-11-24T00:00:00+08:00"},
		{"2027-01-01T00:00:00+08:00", "2026-12-31T00:00:00+08:00"},
		{"2028-03-01T00:00:00+08:00", "2028-02-29T00:00:00+08:00"},
		{"2026-11-24T16:00:00Z", "2026-11-24T00:00:00+08:00"},
		{"2026-11-25T12:30:00+08:00", "2026-11-25T00:00:00+08:00"},
	} {
		t.Run(tc.end, func(t *testing.T) {
			c := DefaultConfigs()[0]
			old := *c.Convert
			c.ClaimEndsAt, _ = time.Parse(time.RFC3339, tc.end)
			start, _ := time.Parse(time.RFC3339, tc.start)
			n := c.WithLinkedDeadline()
			if !n.CleanupAt.Equal(c.ClaimEndsAt) || !n.Convert.EndsAt.Equal(c.ClaimEndsAt) || !n.Convert.StartsAt.Equal(start) {
				t.Fatal(n)
			}
			if *c.Convert != old {
				t.Fatal("changed original snapshot")
			}
			if !n.EarnEndsAt.Equal(c.EarnEndsAt) || n.Convert.UnitMoney != 2000 {
				t.Fatal("unrelated rule changed")
			}
		})
	}
	c := DefaultConfigs()[0]
	c.StartsAt = c.ClaimEndsAt.Add(-2 * time.Hour)
	if !c.WithLinkedDeadline().Convert.StartsAt.Equal(c.StartsAt) {
		t.Fatal("short event conversion starts before event")
	}
	c = DefaultConfigs()[0]
	c.Convert = nil
	c.CleanupAt = time.Time{}
	c.CleanupItemIDs = nil
	n := c.WithLinkedDeadline()
	if n.Convert != nil || !n.CleanupAt.IsZero() {
		t.Fatal("created missing feature")
	}
	c = DefaultConfigs()[0]
	c.Kind = "lottery"
	c.ClaimEndsAt = c.ClaimEndsAt.AddDate(0, 0, 2)
	if !c.WithLinkedDeadline().CleanupAt.Equal(c.CleanupAt) {
		t.Fatal("lottery changed")
	}
}
