package persistence

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"qqtang/internal/game/petplan"
	"qqtang/internal/protocol/game"
)

var (
	ErrPetCardNotSellable = errors.New("pet card is not sellable")
	ErrPetCardQuote       = errors.New("pet card quote is missing, expired, or does not match")
	ErrPetCardMoneyLimit  = errors.New("pet card sale exceeds balance limit")
	ErrPetCardSaleCount   = errors.New("pet card sale quantity must be between 1 and 99999")
)

const MaxPetCardSaleCount uint32 = 99999

const petCardSalesSchema = `CREATE TABLE IF NOT EXISTS pet_card_sales (
 uin INTEGER NOT NULL REFERENCES local_players(uin) ON DELETE CASCADE,
 token TEXT NOT NULL CHECK(length(token) = 32),
 item_id INTEGER NOT NULL CHECK(item_id > 0 AND item_id <= 65535),
 price INTEGER NOT NULL CHECK(price > 0),
 sale_count INTEGER NOT NULL DEFAULT 1 CHECK(sale_count BETWEEN 1 AND 99999),
 expires_unix INTEGER NOT NULL,
 completed INTEGER NOT NULL DEFAULT 0 CHECK(completed IN (0, 1)),
 remaining INTEGER NOT NULL DEFAULT 0,
 balance INTEGER NOT NULL DEFAULT 0,
 PRIMARY KEY(uin, token)
)`

type PetCardSaleQuote struct {
	ItemID      uint16
	Token       string
	Price       uint32
	Quantity    uint32
	Count       uint32 // Immutable number to sell, distinct from inventory Quantity.
	ExpiresUnix int64
}

type PetCardSaleResult struct {
	ItemID   uint16
	Token    string
	Price    uint32
	Count    uint32
	Item     game.ItemInfo // Current absolute inventory, including on replay.
	Balance  uint32        // Current balance, not the old receipt's balance.
	Replayed bool
}

func normalizePetCardSalesTx(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, `PRAGMA table_info(pet_card_sales)`)
	if err != nil {
		return err
	}
	found := false
	for rows.Next() {
		var cid, notNull, pk int
		var name, kind string
		var defaultValue any
		if err := rows.Scan(&cid, &name, &kind, &notNull, &defaultValue, &pk); err != nil {
			rows.Close()
			return err
		}
		if name == "sale_count" {
			found = true
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	if found {
		return nil
	}
	_, err = tx.ExecContext(ctx, `ALTER TABLE pet_card_sales ADD COLUMN sale_count INTEGER NOT NULL DEFAULT 1 CHECK(sale_count BETWEEN 1 AND 99999)`)
	return err
}

// Explicitly whitelist an ordinary, unequipped, permanent inventory card.
// No binding flag exists in the current schema; nonzero status/role/effect/color is rejected
// rather than assigning new meanings to it. BuyTime is purchase metadata, not
// a restriction when the permanent sentinel is present. player_pets is untouched.
func petCardSaleItemTx(ctx context.Context, tx *sql.Tx, uin uint32, id uint16) (game.ItemInfo, error) {
	item := game.NewPermanentItemInfo(id, 0)
	err := tx.QueryRowContext(ctx, `SELECT quantity, item_status, item_role_id, item_effect, item_color, buy_time, available_period
 FROM player_inventory WHERE uin=? AND item_id=?`, uin, id).Scan(&item.NumOfItem, &item.ItemStatus, &item.ItemRoleID, &item.ItemEffect, &item.ItemColor, &item.BuyTime, &item.AvailPeriod)
	if errors.Is(err, sql.ErrNoRows) {
		return item, nil
	}
	return item, err
}

func (store *PlayerStore) validatePetCardSaleItem(item game.ItemInfo) error {
	if item.NumOfItem == 0 {
		return ErrInventoryItemMissing
	}
	if _, ok := store.petCardPrice(item.ItemID); !ok {
		return ErrPetCardNotSellable
	}
	if item.ItemStatus != game.ItemStatusAvailable || item.ItemRoleID != 0 || item.ItemEffect != 0 || item.ItemColor != 0 || item.AvailPeriod != game.LocalPermanentAvailablePeriod {
		return ErrPetCardNotSellable
	}
	return nil
}

// QuotePetCardSale reserves no inventory. Only one uncommitted quote per account
// survives; completed receipts are retained so reconnect/restart replays are safe.
func (store *PlayerStore) QuotePetCardSale(ctx context.Context, uin uint32, itemID uint16, now time.Time) (PetCardSaleQuote, error) {
	return store.QuotePetCardSaleCount(ctx, uin, itemID, 1, now)
}

func (store *PlayerStore) QuotePetCardSaleCount(ctx context.Context, uin uint32, itemID uint16, count uint32, now time.Time) (PetCardSaleQuote, error) {
	if store == nil || store.db == nil || uin == 0 {
		return PetCardSaleQuote{}, ErrPetCardQuote
	}
	if count == 0 || count > MaxPetCardSaleCount {
		return PetCardSaleQuote{}, ErrPetCardSaleCount
	}
	price, ok := store.petCardPrice(itemID)
	if !ok {
		return PetCardSaleQuote{}, ErrPetCardNotSellable
	}
	var entropy [16]byte
	if _, err := rand.Read(entropy[:]); err != nil {
		return PetCardSaleQuote{}, err
	}
	quote := PetCardSaleQuote{ItemID: itemID, Token: hex.EncodeToString(entropy[:]), Price: price, Count: count, ExpiresUnix: now.Add(2 * time.Minute).Unix()}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return PetCardSaleQuote{}, err
	}
	defer tx.Rollback()
	item, err := petCardSaleItemTx(ctx, tx, uin, itemID)
	if err != nil {
		return PetCardSaleQuote{}, err
	}
	if err := store.validatePetCardSaleItem(item); err != nil {
		return PetCardSaleQuote{}, err
	}
	if item.NumOfItem < count {
		return PetCardSaleQuote{}, ErrInventoryItemMissing
	}
	var loadouts int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM player_loadouts WHERE uin=? AND item_id=?`, uin, itemID).Scan(&loadouts); err != nil {
		return PetCardSaleQuote{}, err
	}
	if loadouts != 0 {
		return PetCardSaleQuote{}, ErrPetCardNotSellable
	}
	quote.Quantity = item.NumOfItem
	if _, err := tx.ExecContext(ctx, `DELETE FROM pet_card_sales WHERE uin=? AND completed=0`, uin); err != nil {
		return PetCardSaleQuote{}, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO pet_card_sales(uin,token,item_id,price,expires_unix,sale_count) VALUES(?,?,?,?,?,?)`, uin, quote.Token, itemID, price, quote.ExpiresUnix, count); err != nil {
		return PetCardSaleQuote{}, err
	}
	if err := tx.Commit(); err != nil {
		return PetCardSaleQuote{}, err
	}
	return quote, nil
}

// SellPetCard retains the one-card contract for old clients.
// and records the receipt in one SQLite transaction. No automatic conversion.
func (store *PlayerStore) SellPetCard(ctx context.Context, uin uint32, itemID uint16, token string, now time.Time) (PetCardSaleResult, error) {
	return store.sellPetCard(ctx, uin, itemID, token, now, nil)
}

func (store *PlayerStore) SellPetCardCount(ctx context.Context, uin uint32, itemID uint16, count uint32, token string, now time.Time) (PetCardSaleResult, error) {
	return store.sellPetCardCount(ctx, uin, itemID, count, token, now, nil)
}

// checkpoint is a test-only fault seam; the production entry always passes nil.
func (store *PlayerStore) sellPetCard(ctx context.Context, uin uint32, itemID uint16, token string, now time.Time, checkpoint func(string) error) (PetCardSaleResult, error) {
	return store.sellPetCardCount(ctx, uin, itemID, 1, token, now, checkpoint)
}

// A quote binds account, item, count and unit price. Debit, credit and durable
// receipt commit together; replay cannot change the quoted count.
func (store *PlayerStore) sellPetCardCount(ctx context.Context, uin uint32, itemID uint16, count uint32, token string, now time.Time, checkpoint func(string) error) (PetCardSaleResult, error) {
	if store == nil || store.db == nil || uin == 0 || len(token) != 32 {
		return PetCardSaleResult{}, ErrPetCardQuote
	}
	if count == 0 || count > MaxPetCardSaleCount {
		return PetCardSaleResult{}, ErrPetCardSaleCount
	}
	if _, err := hex.DecodeString(token); err != nil {
		return PetCardSaleResult{}, ErrPetCardQuote
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return PetCardSaleResult{}, err
	}
	defer tx.Rollback()
	var storedID uint16
	var price uint32
	var expires int64
	var completed bool
	var storedCount uint32
	if err := tx.QueryRowContext(ctx, `SELECT item_id,price,expires_unix,completed,sale_count FROM pet_card_sales WHERE uin=? AND token=?`, uin, token).Scan(&storedID, &price, &expires, &completed, &storedCount); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return PetCardSaleResult{}, ErrPetCardQuote
		}
		return PetCardSaleResult{}, err
	}
	if storedID != itemID || storedCount != count {
		return PetCardSaleResult{}, ErrPetCardQuote
	}
	var encoded string
	if err := tx.QueryRowContext(ctx, `SELECT profile_json FROM local_players WHERE uin=?`, uin).Scan(&encoded); err != nil {
		return PetCardSaleResult{}, err
	}
	var profile game.PlayerProfile
	if err := json.Unmarshal([]byte(encoded), &profile); err != nil {
		return PetCardSaleResult{}, err
	}
	item, err := petCardSaleItemTx(ctx, tx, uin, itemID)
	if err != nil {
		return PetCardSaleResult{}, err
	}
	result := PetCardSaleResult{ItemID: itemID, Token: token, Price: price, Count: count, Item: item, Balance: profile.GameInfo.Money, Replayed: completed}
	if completed {
		return result, nil
	} // Read-only replay; rollback releases tx.
	canonical, ok := store.petCardPrice(itemID)
	if !ok || price != canonical || now.Unix() >= expires {
		return PetCardSaleResult{}, ErrPetCardQuote
	}
	if err := store.validatePetCardSaleItem(item); err != nil {
		return PetCardSaleResult{}, err
	}
	if item.NumOfItem < count {
		return PetCardSaleResult{}, ErrInventoryItemMissing
	}
	var loadouts int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM player_loadouts WHERE uin=? AND item_id=?`, uin, itemID).Scan(&loadouts); err != nil {
		return PetCardSaleResult{}, err
	}
	if loadouts != 0 {
		return PetCardSaleResult{}, ErrPetCardNotSellable
	}
	total := uint64(price) * uint64(count)
	if profile.GameInfo.Money > game.MaxGameMoney || total > uint64(game.MaxGameMoney-profile.GameInfo.Money) {
		return PetCardSaleResult{}, ErrPetCardMoneyLimit
	}
	updated, err := tx.ExecContext(ctx, `UPDATE player_inventory SET quantity=quantity-? WHERE uin=? AND item_id=? AND quantity=? AND quantity>=?`, count, uin, itemID, item.NumOfItem, count)
	if err != nil {
		return PetCardSaleResult{}, err
	}
	if n, err := updated.RowsAffected(); err != nil || n != 1 {
		return PetCardSaleResult{}, fmt.Errorf("pet card changed before debit: %w", ErrInventoryItemMissing)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM player_inventory WHERE uin=? AND item_id=? AND quantity=0`, uin, itemID); err != nil {
		return PetCardSaleResult{}, err
	}
	if checkpoint != nil {
		if err := checkpoint("inventory"); err != nil {
			return PetCardSaleResult{}, err
		}
	}
	profile.GameInfo.Money += uint32(total)
	profile.Inventory = nil
	encodedBytes, err := json.Marshal(profile)
	if err != nil {
		return PetCardSaleResult{}, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE local_players SET profile_json=?,updated_utc=? WHERE uin=?`, string(encodedBytes), now.UTC().Format(time.RFC3339Nano), uin); err != nil {
		return PetCardSaleResult{}, err
	}
	if checkpoint != nil {
		if err := checkpoint("balance"); err != nil {
			return PetCardSaleResult{}, err
		}
	}
	result.Item.NumOfItem -= count
	result.Balance = profile.GameInfo.Money
	if _, err := tx.ExecContext(ctx, `UPDATE pet_card_sales SET completed=1,remaining=?,balance=? WHERE uin=? AND token=? AND completed=0`, result.Item.NumOfItem, result.Balance, uin, token); err != nil {
		return PetCardSaleResult{}, err
	}
	if checkpoint != nil {
		if err := checkpoint("receipt"); err != nil {
			return PetCardSaleResult{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return PetCardSaleResult{}, err
	}
	if checkpoint != nil {
		if err := checkpoint("committed"); err != nil {
			return PetCardSaleResult{}, err
		}
	}
	return result, nil
}

func (store *PlayerStore) SetContentPetPrice(f func(uint16) (uint32, bool)) {
	store.contentPetPrice = f
}
func (store *PlayerStore) petCardPrice(id uint16) (uint32, bool) {
	if p, ok := petplan.CardSalePrice(id); ok {
		return p, true
	}
	if store.contentPetPrice != nil {
		return store.contentPetPrice(id)
	}
	return 0, false
}

// Retain the original validation helper for callers without an extension.
func validatePetCardSaleItem(item game.ItemInfo) error {
	return (&PlayerStore{}).validatePetCardSaleItem(item)
}
