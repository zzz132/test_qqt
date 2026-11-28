package persistence

import (
	"context"
	"fmt"
	"qqtang/internal/game/petegg"
	"qqtang/internal/protocol/game"
)

const petEggClaimsSchema = `CREATE TABLE IF NOT EXISTS pet_egg_claims (
	token TEXT PRIMARY KEY, uin INTEGER NOT NULL REFERENCES local_players(uin) ON DELETE CASCADE,
	item_id INTEGER NOT NULL, quantity INTEGER NOT NULL
)`

// ClaimPetEgg commits the immutable shell identity and its reward together,
// including empty eggs. Replays may not change recipient or contents.
func (store *PlayerStore) ClaimPetEgg(ctx context.Context, uin uint32, token string, reward petegg.Reward) error {
	if uin == 0 || len(token) != 64 || !reward.Valid() {
		return fmt.Errorf("invalid pet egg claim")
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `INSERT INTO pet_egg_claims(token,uin,item_id,quantity) VALUES(?,?,?,?) ON CONFLICT(token) DO NOTHING`, token, uin, reward.ItemID, reward.Quantity)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		var owner uint32
		var prior petegg.Reward
		if err = tx.QueryRowContext(ctx, `SELECT uin,item_id,quantity FROM pet_egg_claims WHERE token=?`, token).Scan(&owner, &prior.ItemID, &prior.Quantity); err != nil {
			return err
		}
		if owner != uin || prior != reward {
			return fmt.Errorf("pet egg claim conflict")
		}
	} else if reward.ItemID != 0 {
		if err = validateInventoryKindLimitTx(ctx, tx, uin, []uint16{reward.ItemID}); err != nil {
			return err
		}
		if err = grantWelcomeItemTx(ctx, tx, uin, game.NewPermanentItemInfo(reward.ItemID, reward.Quantity)); err != nil {
			return err
		}
	}
	return tx.Commit()
}
