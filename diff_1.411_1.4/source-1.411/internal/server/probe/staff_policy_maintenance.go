package probe

import (
	"context"
	"fmt"
	"time"
)

// reconcileStaffPolicies is the single minute-tick maintenance entry. It also
// drives the Beijing-Monday newbie appointment and the 00:01 point clear, so a
// restart replays missed weeks once and never depends on a player being online.
func (server *Server) reconcileStaffPolicies(now time.Time) {
	if server.playerStore == nil || server.playerService == nil {
		return
	}
	result, err := server.playerService.ReconcileNewbieWeeks(context.Background(), now)
	// Previously committed accounts still need projection if a later one fails.
	for _, uin := range result.ChangedUINs {
		server.gmProfileEditedReload(uin)
	}
	if err != nil {
		server.log(logEvent{Level: "error", Event: "staff_policy_reconcile_failed", ErrorContext: err.Error()})
		return
	}
	if len(result.ChangedUINs) != 0 {
		server.log(logEvent{Level: "info", Event: "staff_policy_reconciled", Result: fmt.Sprintf("accounts_%d", len(result.ChangedUINs))})
	}
	if len(result.EvaluatedWeeks) != 0 {
		server.log(logEvent{Level: "info", Event: "newbie_weekly_evaluated",
			Result: fmt.Sprintf("weeks_%v_guardian_%d_points_%d_tie_%s", result.EvaluatedWeeks, result.GuardianUIN, result.GuardianPoints, result.TieBreak)})
	}
	if len(result.ClearedWeeks) != 0 {
		server.log(logEvent{Level: "info", Event: "newbie_weekly_cleared", Result: fmt.Sprintf("weeks_%v", result.ClearedWeeks)})
	}
}
