package persistence

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"qqtang/internal/game/functionitem"
	"qqtang/internal/protocol/game"
)

const (
	VIPActiveItemID    = functionitem.VIPActiveItemID
	VIPOneDayStockID   = functionitem.VIPOneDayStockID
	VIPSevenDayStockID = functionitem.VIPSevenDayStockID
	VIPThreeDayStockID = functionitem.VIPThreeDayStockID
)

var (
	ErrVIPAlreadyActive = errors.New("VIP card is already active")
	ErrInvalidVIPCard   = errors.New("invalid VIP stock card")
)

func VIPStockDuration(stockID uint16) (time.Duration, bool) {
	switch stockID {
	case VIPOneDayStockID:
		return 24 * time.Hour, true
	case VIPSevenDayStockID:
		return 7 * 24 * time.Hour, true
	case VIPThreeDayStockID:
		return 3 * 24 * time.Hour, true
	default:
		return 0, false
	}
}

// ActivateVIPCard is the only transition from unstarted stock to a live VIP
// entitlement. A rejected activation never consumes the purchased card.
func (store *PlayerStore) ActivateVIPCard(ctx context.Context, uin uint32, stockID uint16, now time.Time) ([]game.ItemInfo, time.Time, error) {
	duration, valid := VIPStockDuration(stockID)
	if !valid {
		return nil, time.Time{}, ErrInvalidVIPCard
	}
	if store == nil || store.db == nil || uin == 0 || now.Unix() <= 0 || now.Unix() > int64(^uint32(0)) {
		return nil, time.Time{}, fmt.Errorf("invalid VIP card activation")
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, time.Time{}, fmt.Errorf("begin VIP card activation: %w", err)
	}
	defer tx.Rollback()
	var quantity, buyTime, period uint32
	err = tx.QueryRowContext(ctx, `SELECT quantity, buy_time, available_period FROM player_inventory WHERE uin = ? AND item_id = ?`, uin, VIPActiveItemID).Scan(&quantity, &buyTime, &period)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, time.Time{}, fmt.Errorf("read active VIP card: %w", err)
	}
	if err == nil && (game.ItemInfo{ItemID: VIPActiveItemID, NumOfItem: quantity, BuyTime: buyTime, AvailPeriod: period}).ActiveAt(now) {
		return nil, time.Time{}, ErrVIPAlreadyActive
	}
	remaining, err := consumeInventoryItemTx(ctx, tx, uin, stockID)
	if err != nil {
		return nil, time.Time{}, fmt.Errorf("consume VIP stock card %d: %w", stockID, err)
	}
	if err := validateInventoryKindLimitTx(ctx, tx, uin, []uint16{VIPActiveItemID}); err != nil {
		return nil, time.Time{}, err
	}
	active := game.ItemInfo{ItemID: VIPActiveItemID, NumOfItem: 1, BuyTime: uint32(now.Unix()), AvailPeriod: uint32(duration / time.Second)}
	if _, err := tx.ExecContext(ctx, `INSERT INTO player_inventory(uin, item_id, quantity, item_status, item_role_id, item_effect, item_color, buy_time, available_period)
		VALUES(?, ?, 1, 0, 0, 0, 0, ?, ?)
		ON CONFLICT(uin, item_id) DO UPDATE SET quantity = 1, item_status = 0, item_role_id = 0,
			item_effect = 0, item_color = 0, buy_time = excluded.buy_time, available_period = excluded.available_period`,
		uin, VIPActiveItemID, active.BuyTime, active.AvailPeriod); err != nil {
		return nil, time.Time{}, fmt.Errorf("activate VIP entitlement: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, time.Time{}, fmt.Errorf("commit VIP card activation: %w", err)
	}
	return []game.ItemInfo{game.NewPermanentItemInfo(stockID, remaining), active}, now.Add(duration), nil
}
