package persistence

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"qqtang/internal/protocol/game"
)

// Marriage level rewards from the official QQ堂 rules. Every level pays out to
// both spouses: the ring is bought once, and the couple opens the levels
// together through shared competitive intimacy.
const (
	MarriageSmallHornItemID uint16 = 294 // 小喇叭

	MarriageHeartFireworkItemID uint16 = 20063 // 心型结婚礼花

	MarriageMemorialFrameItemID uint16 = 1982 // 情比金坚情侣边框：原表“结婚纪念边框”

	MarriageMemorialNamecardMaleItemID   uint16 = 12006 // 情人爱心名片-男
	MarriageMemorialNamecardFemaleItemID uint16 = 12007 // 情人爱心名片-女

	MarriagePriestFaceItemID uint16 = 4045 // 神父面部
	MarriagePriestBackItemID uint16 = 4046 // 神父衣服：原表“神父背部”
	MarriagePriestBodyItemID uint16 = 4044 // 神父圣经：原表“神父身体”
	MarriagePriestHeadItemID uint16 = 4047 // 神父帽子：原表“神父头部”

	MarriageLoveBabyItemID      uint16 = 28028 // 爱心宝宝（阿宝）
	MarriageLoveFootprintItemID uint16 = 4234  // 爱情足迹：脚印
	MarriageLovePhantomItemID   uint16 = 1051  // 爱心幻影：原表“爱情记忆（幻影）”
	MarriageLoveBombItemID      uint16 = 4236  // 浓浓爱恋：糖泡
)

// MarriageLevelGrant is one item paid out when a marriage opens a level.
// RentalDays is the rental length in days; zero grants the item permanently.
type MarriageLevelGrant struct {
	ItemID     uint16
	Quantity   uint32
	RentalDays uint32
}

// marriageLevelGrants lists the official payout per marriage level. Level 1 is
// 结婚大礼包, paid out when the marriage is created.
//
// Two rewards are still unresolved and therefore omitted instead of faked:
// level 4 结婚纪念背景 (no such item in the recovered catalog) and level 14
// 婚龄玩偶/家具 (the source text could not be read back).
var marriageLevelGrants = map[uint16][]MarriageLevelGrant{
	1:  {{ItemID: MarriageSmallHornItemID, Quantity: 5}},
	2:  {{ItemID: MarriageSmallHornItemID, Quantity: 5}, {ItemID: MarriageHeartFireworkItemID, Quantity: 5}},
	3:  {{ItemID: MarriageSmallHornItemID, Quantity: 10}, {ItemID: MarriageMemorialFrameItemID, Quantity: 1, RentalDays: 180}},
	4:  {{ItemID: MarriageSmallHornItemID, Quantity: 10}},
	5:  {{ItemID: MarriageSmallHornItemID, Quantity: 20}},
	6:  {{ItemID: MarriageSmallHornItemID, Quantity: 20}, {ItemID: MarriagePriestFaceItemID, Quantity: 1, RentalDays: 365}},
	7:  {{ItemID: MarriageSmallHornItemID, Quantity: 40}, {ItemID: MarriagePriestBackItemID, Quantity: 1, RentalDays: 365}},
	8:  {{ItemID: MarriageSmallHornItemID, Quantity: 40}, {ItemID: MarriagePriestBodyItemID, Quantity: 1, RentalDays: 365}},
	9:  {{ItemID: MarriageSmallHornItemID, Quantity: 80}, {ItemID: MarriagePriestHeadItemID, Quantity: 1, RentalDays: 365}},
	10: {{ItemID: MarriageSmallHornItemID, Quantity: 80}, {ItemID: MarriageLoveBabyItemID, Quantity: 1}},
	11: {{ItemID: MarriageSmallHornItemID, Quantity: 160}, {ItemID: MarriageLoveFootprintItemID, Quantity: 1, RentalDays: 3650}},
	12: {{ItemID: MarriageSmallHornItemID, Quantity: 160}, {ItemID: MarriageLovePhantomItemID, Quantity: 1, RentalDays: 3650}},
	13: {{ItemID: MarriageSmallHornItemID, Quantity: 320}, {ItemID: MarriageLoveBombItemID, Quantity: 1, RentalDays: 3650}},
	14: {{ItemID: MarriageSmallHornItemID, Quantity: 320}},
}

// marriageLevelNamecardGrant resolves the gendered 结婚纪念名片 of level 5.
// Gender 1 is treated as male, matching the registration protocol's payload.
func marriageLevelNamecardGrant(gender byte) MarriageLevelGrant {
	if gender == 1 {
		return MarriageLevelGrant{ItemID: MarriageMemorialNamecardMaleItemID, Quantity: 1, RentalDays: 180}
	}
	return MarriageLevelGrant{ItemID: MarriageMemorialNamecardFemaleItemID, Quantity: 1, RentalDays: 180}
}

func marriageLevelGrantsFor(level uint16, gender byte) []MarriageLevelGrant {
	grants := append([]MarriageLevelGrant(nil), marriageLevelGrants[level]...)
	if level == 5 {
		grants = append(grants, marriageLevelNamecardGrant(gender))
	}
	return grants
}

// GrantMarriageLevelRewards pays out one marriage level to one spouse. It is
// idempotent: replaying a level never duplicates the items, and a player
// without a marriage simply receives nothing.
func (store *PlayerStore) GrantMarriageLevelRewards(ctx context.Context, uin uint32, level uint16) ([]game.ItemInfo, error) {
	if store == nil || store.db == nil || uin == 0 || level == 0 {
		return nil, fmt.Errorf("marriage level reward requires a player store, UIN, and level")
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin marriage level reward for UIN %d: %w", uin, err)
	}
	defer tx.Rollback()
	granted, err := grantMarriageLevelTx(ctx, tx, uin, level, time.Now())
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit marriage level reward for UIN %d: %w", uin, err)
	}
	return granted, nil
}

// grantMarriageLevelToSpousesTx pays every level from fromLevel to toLevel to
// both spouses and returns what each of them received, keyed by UIN.
func grantMarriageLevelToSpousesTx(ctx context.Context, tx *sql.Tx, uin, spouseUIN uint32, fromLevel, toLevel uint16, now time.Time) (map[uint32][]game.ItemInfo, error) {
	result := make(map[uint32][]game.ItemInfo)
	if toLevel < fromLevel {
		return result, nil
	}
	for level := fromLevel; level <= toLevel; level++ {
		for _, member := range []uint32{uin, spouseUIN} {
			granted, err := grantMarriageLevelTx(ctx, tx, member, level, now)
			if err != nil {
				return nil, err
			}
			if len(granted) == 0 {
				continue
			}
			result[member] = append(result[member], granted...)
		}
	}
	return result, nil
}

// grantMarriageLevelTx returns nil when the level was already paid out or the
// player has no marriage, so callers can skip notifications for idle replays.
func grantMarriageLevelTx(ctx context.Context, tx *sql.Tx, uin uint32, level uint16, now time.Time) ([]game.ItemInfo, error) {
	var marriageID uint32
	if err := tx.QueryRowContext(ctx, `SELECT marriage_id FROM marriage_members WHERE uin = ?`, uin).Scan(&marriageID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("resolve marriage for UIN %d: %w", uin, err)
	}
	var claimed int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM marriage_level_rewards
		WHERE marriage_id = ? AND uin = ? AND level = ?`, marriageID, uin, level).Scan(&claimed); err != nil {
		return nil, fmt.Errorf("check marriage level %d reward for UIN %d: %w", level, uin, err)
	}
	if claimed != 0 {
		return nil, nil
	}
	gender, err := playerGenderTx(ctx, tx, uin)
	if err != nil {
		return nil, err
	}
	grants := marriageLevelGrantsFor(level, gender)
	itemIDs := make([]uint16, 0, len(grants))
	for _, grant := range grants {
		itemIDs = append(itemIDs, grant.ItemID)
	}
	// This helper also runs inside the shared-intimacy transaction. Check the
	// entire level before writing any item or receipt, so a full backpack can
	// be retried without leaving either spouse with an unloadable profile.
	if err := validateInventoryKindLimitAtTx(ctx, tx, uin, itemIDs, now); err != nil {
		return nil, fmt.Errorf("marriage level %d reward for UIN %d: %w", level, uin, err)
	}
	items := make([]game.ItemInfo, 0, 2)
	for _, grant := range grants {
		item := game.NewPermanentItemInfo(grant.ItemID, grant.Quantity)
		if grant.RentalDays > 0 {
			item.AvailPeriod = grant.RentalDays * 24 * 60 * 60
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO player_inventory(
			uin, item_id, quantity, item_status, item_role_id, item_effect, item_color, buy_time, available_period
		) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(uin, item_id) DO UPDATE SET
			quantity = player_inventory.quantity + excluded.quantity,
			available_period = max(player_inventory.available_period, excluded.available_period)`,
			uin, item.ItemID, item.NumOfItem, item.ItemStatus, item.ItemRoleID,
			item.ItemEffect, item.ItemColor, item.BuyTime, item.AvailPeriod); err != nil {
			return nil, fmt.Errorf("grant marriage level %d item %d to UIN %d: %w", level, grant.ItemID, uin, err)
		}
		items = append(items, item)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO marriage_level_rewards(marriage_id, uin, level, granted_unix)
		VALUES(?, ?, ?, ?)`, marriageID, uin, level, uint32(now.Unix())); err != nil {
		return nil, fmt.Errorf("record marriage level %d reward for UIN %d: %w", level, uin, err)
	}
	return items, nil
}
