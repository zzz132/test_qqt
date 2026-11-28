package probe

import (
	"context"
	"fmt"
	"time"

	"qqtang/internal/server/persistence"
)

const (
	// Auxiliary retention is intentionally slow. One bounded batch per table
	// every five minutes drains a large legacy backlog over hours without
	// touching the player store on game ticks or every maintenance tick.
	auxiliaryHistoryMaintenanceInterval = 5 * time.Minute
	// A round has its own deadline so a slow or locked database cannot hold
	// this worker, the single SQLite connection or shutdown indefinitely.
	auxiliaryHistoryMaintenanceBudget = 2 * time.Second
	// Repeated failures are reported at most once per hour; the next round
	// still retries the bounded delete.
	auxiliaryHistoryFailureWarnInterval = time.Hour
)

// runAuxiliaryHistoryMaintenance is the only production caller of the
// auxiliary-history retention. It is started from Server.Start together with
// the other player-store workers and exits on shutdown or context cancellation.
// It holds no session or world lock while SQL runs.
func (server *Server) runAuxiliaryHistoryMaintenance(ctx context.Context) {
	defer server.wg.Done()
	server.maintainAuxiliaryHistory(ctx, time.Now())
	ticker := time.NewTicker(auxiliaryHistoryMaintenanceInterval)
	defer ticker.Stop()
	for {
		select {
		case now := <-ticker.C:
			server.maintainAuxiliaryHistory(ctx, now)
		case <-ctx.Done():
			return
		case <-server.done:
			return
		}
	}
}

// maintainAuxiliaryHistory performs exactly one bounded round. It never clears
// settlement guards, quotas, wallets, inventory or settlement batches; see
// persistence.PruneAuxiliaryHistory. The reentrancy flag makes an overlapping
// direct or future caller a no-op instead of doubling the database work.
func (server *Server) maintainAuxiliaryHistory(ctx context.Context, now time.Time) {
	if server == nil || server.playerStore == nil || ctx == nil || ctx.Err() != nil {
		return
	}
	if !server.auxiliaryHistoryRunning.CompareAndSwap(false, true) {
		return
	}
	defer server.auxiliaryHistoryRunning.Store(false)
	roundCtx, cancel := context.WithTimeout(ctx, auxiliaryHistoryMaintenanceBudget)
	defer cancel()
	result, err := server.playerStore.PruneAuxiliaryHistory(roundCtx, now, persistence.AuxiliaryRetentionBatchLimit)
	if err != nil {
		if ctx.Err() != nil {
			// Shutdown/cancellation is expected and must not look like a
			// retention failure in the operational log.
			return
		}
		server.warnAuxiliaryHistoryFailure(now, err)
		return
	}
	if result.MoneyReceiptsDeleted == 0 && result.RecentBaseChangesDeleted == 0 {
		return
	}
	server.log(logEvent{Level: "info", Event: "auxiliary_history_pruned",
		Result: fmt.Sprintf("money_receipts_%d_recent_base_changes_%d_receipt_cutoff_%s_recent_cutoff_unix_%d",
			result.MoneyReceiptsDeleted, result.RecentBaseChangesDeleted, result.ReceiptCutoffDay, result.RecentCutoffUnix)})
}

func (server *Server) warnAuxiliaryHistoryFailure(now time.Time, err error) {
	at := now.UnixNano()
	if last := server.auxiliaryHistoryWarnedUnix.Load(); last != 0 && time.Duration(at-last) < auxiliaryHistoryFailureWarnInterval {
		return
	}
	server.auxiliaryHistoryWarnedUnix.Store(at)
	server.log(logEvent{Level: "warn", Event: "auxiliary_history_retention_failed", ErrorContext: err.Error()})
}
