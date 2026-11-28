package contests

import (
	"fmt"
	"testing"
	"time"
)

func TestReplayRetentionThreeAMBeijingBoundaryAndMissedDayCatchup(t *testing.T) {
	tests := []struct{ now, cutoff, next string }{
		{"2026-10-18T18:59:59Z", "2026-10-17T16:00:00Z", "2026-10-18T19:00:00Z"},
		{"2026-10-18T19:00:00Z", "2026-10-18T16:00:00Z", "2026-10-19T19:00:00Z"},
		{"2026-10-21T04:00:00Z", "2026-10-20T16:00:00Z", "2026-10-21T19:00:00Z"},
	}
	for _, test := range tests {
		now, _ := time.Parse(time.RFC3339, test.now)
		if got := ReplayRetentionCutoff(now).Format(time.RFC3339); got != test.cutoff {
			t.Fatalf("%s cutoff=%s", test.now, got)
		}
		if got := NextReplayCleanup(now).Format(time.RFC3339); got != test.next {
			t.Fatalf("next=%s", got)
		}
		if !ReplayRetentionCutoff(now.In(time.FixedZone("Tokyo", 9*3600))).Equal(ReplayRetentionCutoff(now)) {
			t.Fatal("host timezone affected cleanup")
		}
	}
}
func TestReplayRetentionKeepsExplicitHistoricalPodiumAndCurrentDay(t *testing.T) {
	now := time.Date(2026, 10, 19, 20, 0, 0, 0, time.UTC)
	old := now.AddDate(0, 0, -2)
	makeResult := func(id int, uin uint32, kind Kind, mapID uint32, elapsed uint32) Result {
		return Result{ID: fmt.Sprintf("%032x", id), UIN: uin, Kind: kind, MapID: mapID, StartedAt: old.Add(-time.Minute), FinishedAt: old, Status: "cleared", ElapsedMS: elapsed, InformationComplete: true}
	}
	rows := []Result{makeResult(1, 1, Speedrun, 1800, 10), makeResult(2, 1, Speedrun, 1800, 11), makeResult(3, 2, Speedrun, 1800, 20), makeResult(4, 3, Speedrun, 1800, 30), makeResult(5, 4, Speedrun, 1800, 40), makeResult(6, 4, Speedrun, 1649, 40)}
	damage := makeResult(7, 4, Damage, 1650, 1000)
	damage.Damage = ^uint64(0)
	rows = append(rows, damage)
	today := makeResult(8, 5, Speedrun, 1800, 50)
	today.StartedAt = now.Add(-time.Minute)
	today.FinishedAt = now
	rows = append(rows, today)
	active := makeResult(9, 6, Speedrun, 1800, 1)
	active.Status = "running"
	active.FinishedAt = time.Time{}
	rows = append(rows, active)
	keep := map[string]bool{}
	for _, id := range []int{1, 3, 4, 6, 7} {
		keep[fmt.Sprintf("%032x", id)] = true
	}
	for _, id := range []int{1, 3, 4, 6, 7} {
		if !keep[fmt.Sprintf("%032x", id)] {
			t.Fatalf("protected %d lost", id)
		}
	}
	expired := ExpiredReplayIDs(now, rows, keep)
	if len(expired) != 2 || !expired[fmt.Sprintf("%032x", 2)] || !expired[fmt.Sprintf("%032x", 5)] {
		t.Fatalf("wrong purge %v", expired)
	}
}
