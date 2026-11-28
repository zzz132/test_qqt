package persistence

import (
	"context"
	"fmt"
	"time"

	"qqtang/internal/protocol/game"
)

// InventoryKindCount uses the same ownership/expiry predicate as the durable
// capacity check. Expired rentals remain in storage but consume no usable slot.
func (store *PlayerStore) InventoryKindCount(ctx context.Context, uin uint32, at time.Time) (int, error) {
	var count int
	err := store.db.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM player_inventory
		WHERE uin=p.uin AND quantity>0 AND (buy_time=0 OR available_period=? OR buy_time+available_period>?))
		FROM local_players p WHERE p.uin=?`, game.LocalPermanentAvailablePeriod, at.Unix(), uin).Scan(&count)
	if err == nil && count > game.MaxInventoryKindCount {
		return 0, fmt.Errorf("inventory kind count %d exceeds %d", count, game.MaxInventoryKindCount)
	}
	return count, err
}
