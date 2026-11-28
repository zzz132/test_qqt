package contests

import (
	"time"
)

var replayLocation = time.FixedZone("Asia/Shanghai", 8*60*60)

// ReplayRetentionCutoff catches up after downtime without running a daily
// purge early: at 02:59 yesterday remains, at 03:00 all earlier days expire.
// Match history/score rows are independent from the replay file lifetime.
func ReplayRetentionCutoff(now time.Time) time.Time {
	local := now.In(replayLocation)
	cutoff := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, replayLocation)
	if local.Hour() < 3 {
		cutoff = cutoff.AddDate(0, 0, -1)
	}
	return cutoff.UTC()
}

func NextReplayCleanup(now time.Time) time.Time {
	local := now.In(replayLocation)
	next := time.Date(local.Year(), local.Month(), local.Day(), 3, 0, 0, 0, replayLocation)
	if !next.After(local) {
		next = next.AddDate(0, 0, 1)
	}
	return next.UTC()
}

func ExpiredReplayIDs(now time.Time, results []Result, keep map[string]bool) map[string]bool {
	cutoff := ReplayRetentionCutoff(now)
	expired := map[string]bool{}
	for _, r := range results {
		if r.Finished() && r.FinishedAt.Before(cutoff) && !keep[r.ID] && ValidID(r.ID) {
			expired[r.ID] = true
		}
	}
	return expired
}
