package persistence

import (
	"context"
	"database/sql"
	"fmt"

	"qqtang/internal/protocol/game"
)

// Runs inside the existing revision-checked reward transaction. Unchanged
// rows retain their identity and do not fire inventory revision triggers.
func saveSettlementInventoryTx(ctx context.Context, tx *sql.Tx, uin uint32, items []game.ItemInfo) error {
	rows, err := tx.QueryContext(ctx, `SELECT item_id,quantity,item_status,item_role_id,item_effect,item_color,buy_time,available_period FROM player_inventory WHERE uin=?`, uin)
	if err != nil {
		return err
	}
	stored := make(map[uint16]game.ItemInfo)
	for rows.Next() {
		var item game.ItemInfo
		if err = rows.Scan(&item.ItemID, &item.NumOfItem, &item.ItemStatus, &item.ItemRoleID, &item.ItemEffect, &item.ItemColor, &item.BuyTime, &item.AvailPeriod); err != nil {
			rows.Close()
			return err
		}
		stored[item.ItemID] = item
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	seen := make(map[uint16]bool, len(items))
	for _, item := range items {
		if seen[item.ItemID] {
			return fmt.Errorf("duplicate settlement inventory item %d", item.ItemID)
		}
		seen[item.ItemID] = true
		if old, ok := stored[item.ItemID]; ok && old == item {
			continue
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO player_inventory(uin,item_id,quantity,item_status,item_role_id,item_effect,item_color,buy_time,available_period) VALUES(?,?,?,?,?,?,?,?,?)
		 ON CONFLICT(uin,item_id) DO UPDATE SET quantity=excluded.quantity,item_status=excluded.item_status,item_role_id=excluded.item_role_id,item_effect=excluded.item_effect,item_color=excluded.item_color,buy_time=excluded.buy_time,available_period=excluded.available_period`,
			uin, item.ItemID, item.NumOfItem, item.ItemStatus, item.ItemRoleID, item.ItemEffect, item.ItemColor, item.BuyTime, item.AvailPeriod); err != nil {
			return err
		}
	}
	for id := range stored {
		if !seen[id] {
			if _, err = tx.ExecContext(ctx, `DELETE FROM player_inventory WHERE uin=? AND item_id=?`, uin, id); err != nil {
				return err
			}
		}
	}
	return nil
}
