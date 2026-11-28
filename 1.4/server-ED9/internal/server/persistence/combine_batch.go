package persistence

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"

	"qqtang/internal/game/craftcatalog"
	"qqtang/internal/protocol/game"
)

const CombineBatchMaximum uint32 = 1000

var ErrCombineBatchInvalid = errors.New("invalid combine batch")
var ErrCombineProductFull = errors.New("combine product quantity is full")

const combineBatchSchema = `CREATE TABLE IF NOT EXISTS combine_batch_receipts (
	uin INTEGER NOT NULL REFERENCES local_players(uin) ON DELETE CASCADE,
	request_id TEXT NOT NULL CHECK(length(request_id) = 32),
	product_id INTEGER NOT NULL, quantity INTEGER NOT NULL CHECK(quantity BETWEEN 1 AND 1000),
	created_unix INTEGER NOT NULL, PRIMARY KEY(uin, request_id))`

// Receipts are committed with the inventory transaction. A lost reply, a
// reconnect, or a server restart cannot debit the same operation twice.
func (store *PlayerStore) ApplyCombineBatch(ctx context.Context, uin uint32, recipe craftcatalog.CombineRecipe, count uint32, requestID string) ([]game.ItemInfo, error) {
	if count == 0 || count > CombineBatchMaximum || len(requestID) != 32 {
		return nil, ErrCombineBatchInvalid
	}
	if _, err := hex.DecodeString(requestID); err != nil {
		return nil, ErrCombineBatchInvalid
	}
	return store.applyCombine(ctx, uin, recipe, count, requestID)
}

func combineCurrentItemsTx(ctx context.Context, tx *sql.Tx, uin uint32, recipe craftcatalog.CombineRecipe) ([]game.ItemInfo, error) {
	ids := []uint16{recipe.ProductItemID}
	for _, material := range recipe.Materials {
		ids = append(ids, material.ItemID)
	}
	items := make([]game.ItemInfo, 0, len(ids))
	for _, id := range ids {
		item := game.NewPermanentItemInfo(id, 0)
		err := tx.QueryRowContext(ctx, `SELECT quantity, item_status, item_role_id, item_effect, item_color, buy_time, available_period
			FROM player_inventory WHERE uin = ? AND item_id = ?`, uin, id).Scan(&item.NumOfItem, &item.ItemStatus,
			&item.ItemRoleID, &item.ItemEffect, &item.ItemColor, &item.BuyTime, &item.AvailPeriod)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		items = append(items, item)
	}
	return items, nil
}
