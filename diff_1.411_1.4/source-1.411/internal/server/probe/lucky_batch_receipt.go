package probe

import (
	"fmt"

	"qqtang/internal/game/activities"
)

// Extra rows are emitted only for ten-draw requests; old single-draw clients
// keep their existing strict QQTACT1 schema.
func activityDrawReceiptRows(award activities.Result) []string {
	rows := []string{activityRow("draw-result", award.PrizeID, flag(award.Guaranteed))}
	if len(award.Draws) == 10 {
		rows = append(rows, activityRow("draw-batch", 10, award.MoneyCost))
		for i, d := range award.Draws {
			item, quantity := activityRewardFirst(d.Reward)
			title := d.Title
			if d.DurationDays != 0 {
				title += fmt.Sprintf("（%d天）", d.DurationDays)
			}
			rows = append(rows, activityRow("draw-item", i, d.PrizeID, title, item, quantity, flag(d.Guaranteed)))
		}
	}
	return rows
}
