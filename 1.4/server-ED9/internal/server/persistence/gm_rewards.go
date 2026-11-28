package persistence

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"time"

	"qqtang/internal/game/functionitem"
	"qqtang/internal/protocol/game"
)

const (
	MaxRewardRecipients          = 100
	MaxRewardItems               = 100
	MaxRewardItemQuantity uint32 = 99_999
)

var (
	ErrInvalidReward      = errors.New("奖励参数无效")
	ErrRewardLimitReached = errors.New("奖励超过账号上限")
)

type RewardItem struct {
	ItemID          uint16 `json:"item_id"`
	Quantity        uint32 `json:"quantity"`
	AvailablePeriod uint32 `json:"available_period,omitempty"`
}

type RewardGrant struct {
	UINs  []uint32       `json:"uins"`
	Money uint32         `json:"money"`
	Items []RewardItem   `json:"items"`
	Audit *GMRewardAudit `json:"-"`
}

func (grant RewardGrant) Validate() error {
	if err := grant.validateRecipients(MaxRewardRecipients); err != nil {
		return err
	}
	return grant.ValidateContents()
}

func (grant RewardGrant) validateRecipients(maximum int) error {
	if len(grant.UINs) < 1 || (maximum > 0 && len(grant.UINs) > maximum) {
		return fmt.Errorf("请选择 1–%d 个用户：%w", MaxRewardRecipients, ErrInvalidReward)
	}
	seenUsers := make(map[uint32]bool, len(grant.UINs))
	for _, uin := range grant.UINs {
		if uin == 0 || seenUsers[uin] {
			return fmt.Errorf("用户账号无效或重复：%w", ErrInvalidReward)
		}
		seenUsers[uin] = true
	}
	return nil
}

// ValidateContents also validates an all-account grant before its recipients
// are resolved by the server, independently of the selected-user batch limit.
func (grant RewardGrant) ValidateContents() error {
	if grant.Money > game.MaxGameMoney || len(grant.Items) > MaxRewardItems || (grant.Money == 0 && len(grant.Items) == 0) {
		return fmt.Errorf("请填写糖币或道具奖励，糖币最多 %d，道具最多 %d 种：%w", game.MaxGameMoney, MaxRewardItems, ErrInvalidReward)
	}
	seenItems := make(map[uint16]bool, len(grant.Items))
	for _, item := range grant.Items {
		if err := ValidateGMItemPeriod(item.AvailablePeriod); err != nil {
			return err
		}
		if err := functionitem.ValidateStockReward(item.ItemID); err != nil {
			return fmt.Errorf("%s: %w", err, ErrInvalidReward)
		}
		if item.ItemID == 0 || item.Quantity == 0 || item.Quantity > MaxRewardItemQuantity || seenItems[item.ItemID] {
			return fmt.Errorf("道具不能重复，每种本次发放 1–%d 个：%w", MaxRewardItemQuantity, ErrInvalidReward)
		}
		seenItems[item.ItemID] = true
	}
	return nil
}

// GrantRewards adds the whole batch in one transaction. Only touched fields
// change; existing equipment and learned-item metadata remain intact.
func (store *PlayerStore) GrantRewards(ctx context.Context, grant RewardGrant) error {
	if err := grant.Validate(); err != nil {
		return err
	}
	return store.grantRewards(ctx, grant)
}

// ListRewardRecipients takes one unfiltered snapshot of existing accounts.
// Search, pagination, online status and ranking position do not narrow it.
func (store *PlayerStore) ListRewardRecipients(ctx context.Context) ([]uint32, error) {
	if store == nil || store.db == nil {
		return nil, fmt.Errorf("player store is unavailable")
	}
	rows, err := store.db.QueryContext(ctx, `SELECT uin FROM local_players ORDER BY uin`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	uins := make([]uint32, 0)
	for rows.Next() {
		var uin uint32
		if err := rows.Scan(&uin); err != nil {
			return nil, err
		}
		uins = append(uins, uin)
	}
	return uins, rows.Err()
}

// GrantRewardsToSnapshot commits the server-resolved recipient snapshot in one
// transaction. The application holds those same player locks; accounts created
// after the snapshot belong to the next grant, not this one.
func (store *PlayerStore) GrantRewardsToSnapshot(ctx context.Context, grant RewardGrant, recipients []uint32) error {
	if len(grant.UINs) != 0 {
		return fmt.Errorf("全员发放不能指定部分用户：%w", ErrInvalidReward)
	}
	grant.UINs = recipients
	if err := grant.validateRecipients(0); err != nil {
		return err
	}
	if err := grant.ValidateContents(); err != nil {
		return err
	}
	return store.grantRewards(ctx, grant)
}

func (store *PlayerStore) grantRewards(ctx context.Context, grant RewardGrant) error {
	if store == nil || store.db == nil {
		return fmt.Errorf("player store is unavailable")
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	itemIDs := make([]uint16, 0, len(grant.Items))
	for _, item := range grant.Items {
		itemIDs = append(itemIDs, item.ItemID)
	}
	now := time.Now()
	for _, uin := range grant.UINs {
		profile, err := readProfileRecordTx(ctx, tx, uin)
		if err != nil {
			return fmt.Errorf("账号 %d 不存在或无法读取：%w", uin, err)
		}
		if profile.GameInfo.Money > game.MaxGameMoney-grant.Money {
			return fmt.Errorf("账号 %d 的糖币余额将超过 %d：%w", uin, game.MaxGameMoney, ErrRewardLimitReached)
		}
		if grant.Money > 0 {
			profile.GameInfo.Money += grant.Money
			if err = writeProfileRecordTx(ctx, tx, uin, profile); err != nil {
				return err
			}
		}
		if err = validateInventoryKindLimitTx(ctx, tx, uin, itemIDs); err != nil {
			return err
		}
		for _, item := range grant.Items {
			var owned game.ItemInfo
			err = tx.QueryRowContext(ctx, `SELECT quantity, buy_time, available_period FROM player_inventory WHERE uin = ? AND item_id = ?`,
				uin, item.ItemID).Scan(&owned.NumOfItem, &owned.BuyTime, &owned.AvailPeriod)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			var existing uint64
			if owned.ActiveAt(now) {
				existing = uint64(owned.NumOfItem)
			}
			quantity := existing + uint64(item.Quantity)
			if quantity > math.MaxUint32 {
				return fmt.Errorf("账号 %d 的道具 %d 数量超过上限：%w", uin, item.ItemID, ErrRewardLimitReached)
			}
			buyTime, period, err := gmRewardTerm(owned, item.AvailablePeriod, now)
			if err != nil {
				return err
			}
			_, err = tx.ExecContext(ctx, `INSERT INTO player_inventory(
				uin, item_id, quantity, item_status, item_role_id, item_effect, item_color, buy_time, available_period
			) VALUES(?, ?, ?, 0, 0, 0, 0, ?, ?)
			ON CONFLICT(uin, item_id) DO UPDATE SET quantity = excluded.quantity,
				buy_time = excluded.buy_time, available_period = excluded.available_period`,
				uin, item.ItemID, quantity, buyTime, period)
			if err != nil {
				return err
			}
		}
	}
	if grant.Audit != nil {
		details := GMHistoryDetails{Scope: grant.Audit.Scope, RecipientCount: len(grant.UINs), Money: grant.Money, Items: grant.Audit.Items}
		if err := insertGMHistoryTx(ctx, tx, "rewards", grant.Audit.Actor, details, grant.UINs); err != nil {
			return err
		}
	}
	return tx.Commit()
}
