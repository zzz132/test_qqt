package persistence

import (
	"context"
	"database/sql"
	"errors"

	"qqtang/internal/game/petcatalog"
	"qqtang/internal/protocol/game"
)

const PetFeedBatchMaximum uint32 = 1000

const petFeedBatchSchema = `CREATE TABLE IF NOT EXISTS pet_feed_batch_receipts (
	uin INTEGER NOT NULL REFERENCES local_players(uin) ON DELETE CASCADE,
	token TEXT NOT NULL,
	room_id INTEGER NOT NULL,
	pet_id INTEGER NOT NULL,
	item_id INTEGER NOT NULL,
	quantity INTEGER NOT NULL,
	status TEXT NOT NULL,
	maximum INTEGER NOT NULL,
	PRIMARY KEY(uin,token))`

var ErrPetFeedBatchConflict = errors.New("pet feed batch token already binds different arguments")

type PetFeedBatchRequest struct {
	UIN      uint32
	Token    string
	RoomID   uint16
	PetID    uint32
	ItemID   uint16
	Quantity uint32
}

type PetFeedBatchReceipt struct {
	PetFeedBatchRequest
	Status  string
	Maximum uint32
}

type PetFeedQuote struct {
	Pet     game.PetInfo
	Stock   uint32
	Maximum uint32
}

// The effective count includes the last partially useful unit on each axis.
func petFeedQuoteTx(ctx context.Context, tx *sql.Tx, req PetFeedBatchRequest, effect petcatalog.FoodEffect, maxExperience uint32) (PetFeedQuote, error) {
	pet, err := readPetTx(ctx, tx, req.UIN, req.PetID)
	if err != nil {
		return PetFeedQuote{}, err
	}
	quote := PetFeedQuote{Pet: pet}
	err = tx.QueryRowContext(ctx, `SELECT quantity FROM player_inventory WHERE uin=? AND item_id=?`, req.UIN, req.ItemID).Scan(&quote.Stock)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return PetFeedQuote{}, err
	}
	axes := [][3]uint32{
		{pet.PetExperience, maxExperience, effect.Experience},
		{pet.PetLoyalty, game.PetMaxLoyalty, effect.Loyalty},
		{uint32(pet.PetMood), uint32(game.PetMaxMood), uint32(effect.Mood)},
	}
	for _, axis := range axes {
		current, limit, increment := axis[0], axis[1], axis[2]
		if increment != 0 && current < limit {
			quote.Maximum = max(quote.Maximum, (limit-current-1)/increment+1)
		}
	}
	quote.Maximum = min(quote.Stock, PetFeedBatchMaximum, quote.Maximum)
	return quote, nil
}

func (store *PlayerStore) QuotePetFeedBatch(ctx context.Context, req PetFeedBatchRequest, effect petcatalog.FoodEffect, maxExperience uint32) (PetFeedQuote, error) {
	tx, err := store.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return PetFeedQuote{}, err
	}
	defer tx.Rollback()
	return petFeedQuoteTx(ctx, tx, req, effect, maxExperience)
}

func (store *PlayerStore) PetFeedBatchReceipt(ctx context.Context, uin uint32, token string) (PetFeedBatchReceipt, error) {
	receipt := PetFeedBatchReceipt{PetFeedBatchRequest: PetFeedBatchRequest{UIN: uin, Token: token}}
	err := store.db.QueryRowContext(ctx, `SELECT room_id,pet_id,item_id,quantity,status,maximum
		FROM pet_feed_batch_receipts WHERE uin=? AND token=?`, uin, token).
		Scan(&receipt.RoomID, &receipt.PetID, &receipt.ItemID, &receipt.Quantity, &receipt.Status, &receipt.Maximum)
	return receipt, err
}

// The application owns the account lock and resolves an existing receipt before
// invoking this method. The primary key also rolls back a duplicate insert.
func (store *PlayerStore) ApplyPetFeedBatch(ctx context.Context, req PetFeedBatchRequest, effect petcatalog.FoodEffect, thresholds []uint32, refusal string) (PetFeedBatchReceipt, error) {
	receipt := PetFeedBatchReceipt{PetFeedBatchRequest: req, Status: refusal}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return receipt, err
	}
	defer tx.Rollback()
	if refusal == "" {
		maxExperience := thresholds[len(thresholds)-1]
		quote, err := petFeedQuoteTx(ctx, tx, req, effect, maxExperience)
		switch {
		case errors.Is(err, ErrPetNotFound):
			receipt.Status = "pet"
		case err != nil:
			return receipt, err
		case req.Quantity > quote.Maximum:
			receipt.Status, receipt.Maximum = "limit", quote.Maximum
		default:
			pet := quote.Pet
			applyPetFood(&pet, effect, thresholds, req.Quantity)
			if err := writeConsumedInventoryQuantityTx(ctx, tx, req.UIN, req.ItemID, quote.Stock-req.Quantity); err != nil {
				return receipt, err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE player_pets SET experience=?, loyalty=?, level=?, mood=? WHERE uin=? AND pet_id=?`,
				pet.PetExperience, pet.PetLoyalty, pet.PetLevel, pet.PetMood, req.UIN, req.PetID); err != nil {
				return receipt, err
			}
			receipt.Status = "ok"
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO pet_feed_batch_receipts(uin,token,room_id,pet_id,item_id,quantity,status,maximum) VALUES(?,?,?,?,?,?,?,?)`,
		req.UIN, req.Token, req.RoomID, req.PetID, req.ItemID, req.Quantity, receipt.Status, receipt.Maximum); err != nil {
		return receipt, err
	}
	return receipt, tx.Commit()
}
