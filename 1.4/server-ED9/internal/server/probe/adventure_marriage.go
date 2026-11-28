package probe

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// One bounded worker serves every room. Delivery never runs on a room actor.
// The server owns it and keeps logging/persistence alive until it has stopped.
func (server *Server) runAdventureMarriageRewards(ctx context.Context) {
	defer server.wg.Done()
	recovered := false
	infrastructureFailures := 0
	for {
		passCtx, cancel := context.WithTimeout(ctx, time.Second)
		var err error
		processed := 0
		if !recovered {
			err = server.playerStore.RecoverAdventureMarriageRewards(passCtx)
			recovered = err == nil
		}
		if err == nil {
			processed, err = server.playerService.ProcessAdventureMarriageRewards(passCtx, time.Now(), 32)
		}
		cancel()
		delay := time.Second
		if err != nil {
			server.log(logEvent{Level: "warn", Event: "adventure_marriage_delivery_failed", ErrorContext: err.Error()})
		}
		// Row failures already have a durable, finite retry budget. Repository
		// failures get a capped polling interval rather than killing the worker:
		// later recovery must not require a server restart or strand new rooms.
		if err != nil && processed == 0 {
			infrastructureFailures = min(infrastructureFailures+1, 6)
			delay = time.Second << infrastructureFailures
		} else {
			infrastructureFailures = 0
		}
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
}

// Called only after all producers and the delivery worker have stopped. Try
// every remaining pending job (including backoff rows), within one deadline.
// Failed/exhausted rows are retained for startup recovery, never discarded.
func (server *Server) drainAdventureMarriageRewards(ctx context.Context) error {
	if server.playerStore == nil || server.playerService == nil {
		return nil
	}
	var failures error
	for {
		if err := ctx.Err(); err != nil {
			return errors.Join(failures, err)
		}
		n, err := server.playerService.DrainAdventureMarriageRewards(ctx, 32)
		if err != nil {
			failures = errors.Join(failures, fmt.Errorf("drain adventure marriage rewards (durable rows retained): %w", err))
		}
		// Zero means either no eligible jobs or a repository/bookkeeping failure.
		// Do not spin when no progress can be persisted. Otherwise process the
		// remaining batch, until each job succeeds or exhausts its retry budget.
		if n == 0 {
			return failures
		}
	}
}
