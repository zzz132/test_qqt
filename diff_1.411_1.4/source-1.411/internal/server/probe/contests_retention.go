package probe

import (
	"context"
	"fmt"
	"time"

	"qqtang/internal/game/contests"
)

func (server *Server) startContestReplayRetention(ctx context.Context) {
	if server.playerStore == nil {
		return
	}
	server.runBackground(func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-server.done:
				return
			default:
			}
			cleanupContext, cancel := context.WithTimeout(ctx, 30*time.Second)
			report, err := server.playerStore.PruneContestReplays(cleanupContext, time.Now())
			cancel()
			delay := time.Until(contests.NextReplayCleanup(time.Now()))
			event := logEvent{Level: "info", Event: "contest_replay_cleanup", Result: fmt.Sprintf("cutoff_%s_protected_%d_deleted_%d_bytes_%d_skipped_%d", report.Cutoff.Format(time.RFC3339), report.Protected, report.Deleted, report.DeletedBytes, report.Skipped)}
			if err != nil {
				event.Level = "warn"
				event.ErrorContext = err.Error()
				delay = time.Minute
			}
			server.log(event)
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-server.done:
				timer.Stop()
				return
			case <-timer.C:
			}
		}
	})
}
