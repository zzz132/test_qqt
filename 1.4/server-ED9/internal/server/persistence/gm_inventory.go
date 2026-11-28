package persistence

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"time"

	"qqtang/internal/protocol/game"
)

const GMThirtyDayPeriod uint32 = 30 * game.ItemPeriodSecondsPerDay

// Zero keeps the pre-existing permanent-grant API default.
func ValidateGMItemPeriod(period uint32) error {
	if period != 0 && period != GMThirtyDayPeriod && period != game.LocalPermanentAvailablePeriod {
		return fmt.Errorf("GM 道具期限仅支持 30 天或永久：%w", ErrInvalidReward)
	}
	return nil
}

// Repeated timed grants extend an active rental once per grant, not per copy.
// Permanent ownership wins, so a timed reward cannot shorten an entitlement.
func gmRewardTerm(owned game.ItemInfo, requested uint32, now time.Time) (uint32, uint32, error) {
	if requested == 0 || requested == game.LocalPermanentAvailablePeriod ||
		(owned.ActiveAt(now) && (owned.BuyTime == 0 || owned.AvailPeriod == game.LocalPermanentAvailablePeriod)) {
		return 0, game.LocalPermanentAvailablePeriod, nil
	}
	remaining := int64(0)
	if owned.ActiveAt(now) {
		remaining = int64(owned.BuyTime) + int64(owned.AvailPeriod) - now.Unix()
	}
	period := uint64(remaining) + uint64(requested)
	if now.Unix() <= 0 || now.Unix() > math.MaxUint32 || period >= math.MaxUint32 {
		return 0, 0, fmt.Errorf("道具有效期超出范围：%w", ErrRewardLimitReached)
	}
	return uint32(now.Unix()), uint32(period), nil
}

// Inventory edits set an absolute quantity. Omitted fields retain existing
// metadata, including forge effect/color and the original expiration.
type GMInventoryUpdate struct {
	ItemID          uint16  `json:"-"`
	Quantity        uint32  `json:"quantity"`
	Status          *byte   `json:"status,omitempty"`
	RoleID          *byte   `json:"role_id,omitempty"`
	Effect          *byte   `json:"effect,omitempty"`
	Color           *byte   `json:"color,omitempty"`
	AvailablePeriod *uint32 `json:"available_period,omitempty"`
}

func (store *PlayerStore) UpdateGMInventoryItem(ctx context.Context, uin uint32, update GMInventoryUpdate) error {
	if store == nil || store.db == nil {
		return fmt.Errorf("player store is unavailable")
	}
	if uin == 0 || update.ItemID == 0 || update.Quantity == 0 || update.Quantity > MaxRewardItemQuantity {
		return fmt.Errorf("GM 库存参数无效：%w", ErrInvalidReward)
	}
	if update.AvailablePeriod != nil {
		if err := ValidateGMItemPeriod(*update.AvailablePeriod); err != nil {
			return err
		}
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var exists int
	if err = tx.QueryRowContext(ctx, `SELECT 1 FROM local_players WHERE uin = ?`, uin).Scan(&exists); err != nil {
		return err
	}
	item := game.NewPermanentItemInfo(update.ItemID, update.Quantity)
	err = tx.QueryRowContext(ctx, `SELECT item_status, item_role_id, item_effect, item_color, buy_time, available_period
 FROM player_inventory WHERE uin = ? AND item_id = ?`, uin, update.ItemID).Scan(
		&item.ItemStatus, &item.ItemRoleID, &item.ItemEffect, &item.ItemColor, &item.BuyTime, &item.AvailPeriod)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	// A distribution/edit must not silently replace an owned forge result,
	// even when an older caller explicitly serializes zero-valued fields.
	if err == nil && ((update.Effect != nil && *update.Effect != item.ItemEffect) ||
		(update.Color != nil && *update.Color != item.ItemColor)) {
		return fmt.Errorf("GM 分发不能覆盖已有锻造效果或颜色：%w", ErrInvalidReward)
	}
	if update.Status != nil {
		item.ItemStatus = *update.Status
	}
	if update.RoleID != nil {
		item.ItemRoleID = *update.RoleID
	}
	if update.Effect != nil {
		item.ItemEffect = *update.Effect
	}
	if update.Color != nil {
		item.ItemColor = *update.Color
	}
	if update.AvailablePeriod != nil {
		item.BuyTime, item.AvailPeriod = 0, game.LocalPermanentAvailablePeriod
		if *update.AvailablePeriod == GMThirtyDayPeriod {
			item.BuyTime, item.AvailPeriod = uint32(time.Now().Unix()), GMThirtyDayPeriod
		}
	}
	if err = validateInventoryKindLimitTx(ctx, tx, uin, []uint16{update.ItemID}); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO player_inventory(
 uin, item_id, quantity, item_status, item_role_id, item_effect, item_color, buy_time, available_period)
 VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)
 ON CONFLICT(uin, item_id) DO UPDATE SET quantity=excluded.quantity, item_status=excluded.item_status,
 item_role_id=excluded.item_role_id, item_effect=excluded.item_effect, item_color=excluded.item_color,
 buy_time=excluded.buy_time, available_period=excluded.available_period`,
		uin, item.ItemID, item.NumOfItem, item.ItemStatus, item.ItemRoleID, item.ItemEffect, item.ItemColor, item.BuyTime, item.AvailPeriod)
	if err != nil {
		return err
	}
	return tx.Commit()
}
