package persistence

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"qqtang/internal/game/functionitem"
	"qqtang/internal/protocol/game"
)

// WelcomeGiftCampaign is awarded once per account and campaign on the first
// authenticated game login after the campaign is enabled. Inventory, pet,
// timed identity and the claim marker commit in one transaction.
type WelcomeGiftCampaign struct {
	ID                    string
	Items                 []game.ItemInfo
	TimedItems            []WelcomeTimedItem
	Money                 uint32
	PetTypeID             uint32
	PetName               string
	PurpleDiamondDuration time.Duration
}

// WelcomeTimedItem starts its clock at the successful first-login grant.
// Calendar years are used for long-lived appearance rewards (for example,
// ten years) so leap days do not silently shorten the promised term.
type WelcomeTimedItem struct {
	ItemID        uint16
	DurationDays  uint16
	DurationYears uint8
}

func (item WelcomeTimedItem) periodAt(now time.Time) (uint32, error) {
	if item.ItemID == 0 || (item.DurationDays == 0) == (item.DurationYears == 0) {
		return 0, fmt.Errorf("timed welcome item requires an ID and exactly one duration")
	}
	var expires time.Time
	if item.DurationYears != 0 {
		expires = now.UTC().AddDate(int(item.DurationYears), 0, 0)
	} else {
		expires = now.UTC().Add(time.Duration(item.DurationDays) * 24 * time.Hour)
	}
	seconds := expires.Unix() - now.Unix()
	if seconds <= 0 || seconds >= int64(game.LocalPermanentAvailablePeriod) {
		return 0, fmt.Errorf("timed welcome item %d duration is outside client bounds", item.ItemID)
	}
	return uint32(seconds), nil
}

type WelcomeGiftResult struct {
	Claimed    bool
	PetPending bool
}

func (gift WelcomeGiftCampaign) validate() error {
	if gift.ID == "" || strings.TrimSpace(gift.ID) != gift.ID || len(gift.ID) > 64 {
		return fmt.Errorf("welcome gift campaign ID must be 1..64 non-space bytes")
	}
	if gift.PetTypeID == 0 && len(gift.Items) == 0 && len(gift.TimedItems) == 0 && gift.PurpleDiamondDuration == 0 && gift.Money == 0 {
		return fmt.Errorf("welcome gift campaign has no rewards")
	}
	if gift.PurpleDiamondDuration < 0 {
		return fmt.Errorf("welcome gift purple diamond duration is negative")
	}
	if gift.Money > game.MaxGameMoney {
		return fmt.Errorf("welcome gift money exceeds the client maximum")
	}
	seen := make(map[uint16]struct{}, len(gift.Items))
	for _, item := range gift.Items {
		if err := functionitem.ValidateStockReward(item.ItemID); err != nil {
			return err
		}
		if item.ItemID == 0 || item.NumOfItem == 0 {
			return fmt.Errorf("welcome gift item ID and quantity must be nonzero")
		}
		if _, duplicate := seen[item.ItemID]; duplicate {
			return fmt.Errorf("welcome gift item %d repeats", item.ItemID)
		}
		seen[item.ItemID] = struct{}{}
	}
	for _, item := range gift.TimedItems {
		if _, err := item.periodAt(time.Now()); err != nil {
			return err
		}
		if _, duplicate := seen[item.ItemID]; duplicate {
			return fmt.Errorf("welcome gift item %d repeats", item.ItemID)
		}
		seen[item.ItemID] = struct{}{}
	}
	return nil
}

// ClaimWelcomeGift is safe to retry: a second login returns claimed=false.
// Failed grants roll back the marker and every reward, so no partial package
// can be silently marked delivered.
func (store *PlayerStore) ClaimWelcomeGift(ctx context.Context, uin uint32, gift WelcomeGiftCampaign, now time.Time) (WelcomeGiftResult, error) {
	if store == nil || store.db == nil || uin == 0 || now.IsZero() || now.Unix() <= 0 || now.Unix() > math.MaxUint32 {
		return WelcomeGiftResult{}, fmt.Errorf("welcome gift requires a player store and UIN")
	}
	if err := gift.validate(); err != nil {
		return WelcomeGiftResult{}, err
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return WelcomeGiftResult{}, fmt.Errorf("begin welcome gift: %w", err)
	}
	defer tx.Rollback()
	var account int
	if err := tx.QueryRowContext(ctx, `SELECT 1 FROM local_players WHERE uin = ?`, uin).Scan(&account); err != nil {
		return WelcomeGiftResult{}, fmt.Errorf("welcome gift account UIN %d is unavailable: %w", uin, err)
	}
	result, err := tx.ExecContext(ctx, `INSERT INTO player_welcome_claims(uin, campaign_id, claimed_unix)
		VALUES(?, ?, ?) ON CONFLICT(uin, campaign_id) DO NOTHING`, uin, gift.ID, now.Unix())
	if err != nil {
		return WelcomeGiftResult{}, fmt.Errorf("claim welcome gift for UIN %d: %w", uin, err)
	}
	inserted, err := result.RowsAffected()
	if err != nil {
		return WelcomeGiftResult{}, err
	}
	if inserted == 0 {
		var pending bool
		if err := tx.QueryRowContext(ctx, `SELECT pet_pending FROM player_welcome_claims WHERE uin = ? AND campaign_id = ?`, uin, gift.ID).Scan(&pending); err != nil {
			return WelcomeGiftResult{}, err
		}
		if pending && gift.PetTypeID != 0 {
			pending, err = grantWelcomePetTx(ctx, tx, uin, gift.PetTypeID, gift.PetName)
			if err != nil {
				return WelcomeGiftResult{}, err
			}
			if !pending {
				if _, err := tx.ExecContext(ctx, `UPDATE player_welcome_claims SET pet_pending = 0 WHERE uin = ? AND campaign_id = ?`, uin, gift.ID); err != nil {
					return WelcomeGiftResult{}, err
				}
			}
		}
		if err := tx.Commit(); err != nil {
			return WelcomeGiftResult{}, err
		}
		return WelcomeGiftResult{PetPending: pending}, nil
	}
	itemIDs := make([]uint16, 0, len(gift.Items)+len(gift.TimedItems))
	for _, item := range gift.Items {
		itemIDs = append(itemIDs, item.ItemID)
	}
	for _, item := range gift.TimedItems {
		itemIDs = append(itemIDs, item.ItemID)
	}
	if err := validateInventoryKindLimitTx(ctx, tx, uin, itemIDs); err != nil {
		return WelcomeGiftResult{}, err
	}
	for _, item := range gift.Items {
		if err := grantWelcomeItemTx(ctx, tx, uin, item); err != nil {
			return WelcomeGiftResult{}, err
		}
	}
	for _, item := range gift.TimedItems {
		if err := grantWelcomeTimedItemTx(ctx, tx, uin, item, now); err != nil {
			return WelcomeGiftResult{}, err
		}
	}
	if gift.Money != 0 {
		profile, err := readProfileRecordTx(ctx, tx, uin)
		if err != nil {
			return WelcomeGiftResult{}, err
		}
		if profile.GameInfo.Money > game.MaxGameMoney-gift.Money {
			return WelcomeGiftResult{}, fmt.Errorf("welcome gift money would exceed the client maximum for UIN %d", uin)
		}
		profile.GameInfo.Money += gift.Money
		if err := writeProfileRecordTx(ctx, tx, uin, profile); err != nil {
			return WelcomeGiftResult{}, err
		}
	}
	petPending := false
	if gift.PetTypeID != 0 {
		petPending, err = grantWelcomePetTx(ctx, tx, uin, gift.PetTypeID, gift.PetName)
		if err != nil {
			return WelcomeGiftResult{}, err
		}
		if petPending {
			if _, err := tx.ExecContext(ctx, `UPDATE player_welcome_claims SET pet_pending = 1 WHERE uin = ? AND campaign_id = ?`, uin, gift.ID); err != nil {
				return WelcomeGiftResult{}, err
			}
		}
	}
	if gift.PurpleDiamondDuration != 0 {
		if err := grantTimedPurpleDiamondTx(ctx, tx, uin, now, gift.PurpleDiamondDuration); err != nil {
			return WelcomeGiftResult{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return WelcomeGiftResult{}, fmt.Errorf("commit welcome gift for UIN %d: %w", uin, err)
	}
	return WelcomeGiftResult{Claimed: true, PetPending: petPending}, nil
}

func grantWelcomeItemTx(ctx context.Context, tx *sql.Tx, uin uint32, item game.ItemInfo) error {
	if err := functionitem.ValidateStockReward(item.ItemID); err != nil {
		return err
	}
	var existing uint64
	err := tx.QueryRowContext(ctx, `SELECT quantity FROM player_inventory WHERE uin = ? AND item_id = ?`, uin, item.ItemID).Scan(&existing)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("read welcome item %d for UIN %d: %w", item.ItemID, uin, err)
	}
	quantity := existing + uint64(item.NumOfItem)
	if quantity > math.MaxUint32 {
		return fmt.Errorf("welcome item %d quantity overflows uint32", item.ItemID)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO player_inventory(
		uin, item_id, quantity, item_status, item_role_id, item_effect, item_color, buy_time, available_period
	) VALUES(?, ?, ?, 0, 0, 0, 0, 0, ?)
	ON CONFLICT(uin, item_id) DO UPDATE SET
		quantity = excluded.quantity,
		available_period = max(player_inventory.available_period, excluded.available_period)`,
		uin, item.ItemID, quantity, game.LocalPermanentAvailablePeriod); err != nil {
		return fmt.Errorf("grant welcome item %d to UIN %d: %w", item.ItemID, uin, err)
	}
	return nil
}

func grantWelcomeTimedItemTx(ctx context.Context, tx *sql.Tx, uin uint32, item WelcomeTimedItem, now time.Time) error {
	period, err := item.periodAt(now)
	if err != nil {
		return err
	}
	var quantity, buyTime, availablePeriod uint64
	err = tx.QueryRowContext(ctx, `SELECT quantity, buy_time, available_period FROM player_inventory WHERE uin = ? AND item_id = ?`, uin, item.ItemID).Scan(&quantity, &buyTime, &availablePeriod)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("read timed welcome item %d for UIN %d: %w", item.ItemID, uin, err)
	}
	if quantity > 0 && (buyTime == 0 || availablePeriod == uint64(game.LocalPermanentAvailablePeriod)) {
		// An older permanent entitlement is stronger than the timed gift.
		return nil
	}
	nowUnix := now.Unix()
	newPeriod := uint64(period)
	if quantity > 0 && int64(buyTime)+int64(availablePeriod) > nowUnix {
		newPeriod += uint64(int64(buyTime) + int64(availablePeriod) - nowUnix)
	}
	if newPeriod >= uint64(game.LocalPermanentAvailablePeriod) {
		return fmt.Errorf("timed welcome item %d term exceeds client bounds", item.ItemID)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO player_inventory(
		uin, item_id, quantity, item_status, item_role_id, item_effect, item_color, buy_time, available_period
	) VALUES(?, ?, 1, 0, 0, 0, 0, ?, ?)
	ON CONFLICT(uin, item_id) DO UPDATE SET
		quantity = max(player_inventory.quantity, 1),
		buy_time = excluded.buy_time,
		available_period = excluded.available_period`,
		uin, item.ItemID, nowUnix, newPeriod); err != nil {
		return fmt.Errorf("grant timed welcome item %d to UIN %d: %w", item.ItemID, uin, err)
	}
	return nil
}

func grantWelcomePetTx(ctx context.Context, tx *sql.Tx, uin, petTypeID uint32, name string) (bool, error) {
	name = game.DefaultPetName(name)
	seed := game.PetInfo{PetID: 1, PetTypeID: petTypeID, PetLevel: 1, PetLoyalty: 1000,
		PetMood: 100, PetState: game.PetStateInactive, PetName: name}
	if err := seed.Validate(); err != nil {
		return false, err
	}
	var alreadyOwned int
	err := tx.QueryRowContext(ctx, `SELECT 1 FROM player_pets WHERE uin = ? AND pet_type_id = ?`, uin, petTypeID).Scan(&alreadyOwned)
	if err == nil {
		return false, nil // Pets are unique per type, like GrantPet.
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return false, fmt.Errorf("check welcome pet %d for UIN %d: %w", petTypeID, uin, err)
	}
	capacity, err := playerPetCapacityTx(ctx, tx, uin)
	if err != nil {
		return false, err
	}
	var count int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM player_pets WHERE uin = ?`, uin).Scan(&count); err != nil {
		return false, err
	}
	if count >= capacity {
		return true, nil
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO player_pets(
		uin, pet_type_id, experience, loyalty, level, mood, state, name, skills
	) VALUES(?, ?, 0, 1000, 1, 100, ?, ?, x'')`,
		uin, petTypeID, game.PetStateInactive, name); err != nil {
		return false, fmt.Errorf("grant welcome pet %d to UIN %d: %w", petTypeID, uin, err)
	}
	return false, nil
}
