package persistence

import (
	"context"
	"errors"
	"fmt"
	"time"

	"qqtang/internal/protocol/game"
)

const MaxIdentityBatchAccounts = 100

var ErrInvalidIdentityBatch = errors.New("批量身份调整参数无效")

type IdentityBatch struct {
	UINs     []uint32 `json:"uins"`
	Identity uint32   `json:"identity"`
}

func (batch IdentityBatch) Validate() error {
	if !game.ValidManagedIdentity(batch.Identity) {
		return fmt.Errorf("请选择有效的目标身份：%w", ErrInvalidIdentityBatch)
	}
	if len(batch.UINs) < 1 || len(batch.UINs) > MaxIdentityBatchAccounts {
		return fmt.Errorf("请选择 1–%d 个账号：%w", MaxIdentityBatchAccounts, ErrInvalidIdentityBatch)
	}
	seen := make(map[uint32]bool, len(batch.UINs))
	if batch.Identity&uint32(game.IdentityAntiCheatCaptain) != 0 && len(batch.UINs) != 1 {
		return fmt.Errorf("防挂大队长只能授予一个账号：%w", ErrInvalidIdentityBatch)
	}
	for _, uin := range batch.UINs {
		if uin == 0 || seen[uin] {
			return fmt.Errorf("账号 UIN 无效或重复：%w", ErrInvalidIdentityBatch)
		}
		seen[uin] = true
	}
	return nil
}

// SetIdentities replaces the selected accounts' identities atomically. Remove
// old timed grants so the explicit target also governs subsequent logins.
func (store *PlayerStore) SetIdentities(ctx context.Context, batch IdentityBatch) error {
	if store == nil || store.db == nil {
		return fmt.Errorf("player store is unavailable")
	}
	if err := batch.Validate(); err != nil {
		return err
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, uin := range batch.UINs {
		profile, err := readProfileRecordTx(ctx, tx, uin)
		if err != nil {
			return fmt.Errorf("读取账号 %d：%w", uin, err)
		}
		profile.Identity = batch.Identity
		if err := assignStaffIdentityTx(ctx, tx, uin, batch.Identity, time.Now()); err != nil {
			return err
		}
		if err := writeProfileRecordTx(ctx, tx, uin, profile); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM player_timed_purple_diamond WHERE uin = ?`, uin); err != nil {
			return fmt.Errorf("清除账号 %d 的限时紫钻：%w", uin, err)
		}
	}
	return tx.Commit()
}
