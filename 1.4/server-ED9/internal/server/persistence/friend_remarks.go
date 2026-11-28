package persistence

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"unicode"

	"golang.org/x/text/encoding/simplifiedchinese"
)

// SetFriendRemark stores a private label on an existing directed friendship.
// The native friend list has a 20-byte GBK display slot, including its NUL.
func (store *PlayerStore) SetFriendRemark(ctx context.Context, owner, friend uint32, remark string) error {
	if store == nil || store.db == nil || owner == 0 || friend == 0 {
		return fmt.Errorf("invalid friend remark owner or target")
	}
	remark = strings.TrimSpace(remark)
	encoded, err := simplifiedchinese.GBK.NewEncoder().String(remark)
	if err != nil || len(encoded) > 19 || strings.IndexFunc(remark, unicode.IsControl) >= 0 {
		return fmt.Errorf("friend remark must fit 19 GBK bytes and contain no control characters")
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var exists int
	if err = tx.QueryRowContext(ctx, `SELECT 1 FROM friendships WHERE owner_uin=? AND friend_uin=?`, owner, friend).Scan(&exists); err != nil {
		return fmt.Errorf("friend remark requires an existing friendship: %w", err)
	}
	if remark == "" {
		_, err = tx.ExecContext(ctx, `DELETE FROM friend_remarks WHERE owner_uin=? AND friend_uin=?`, owner, friend)
	} else {
		_, err = tx.ExecContext(ctx, `INSERT INTO friend_remarks(owner_uin,friend_uin,remark) VALUES(?,?,?) ON CONFLICT(owner_uin,friend_uin) DO UPDATE SET remark=excluded.remark`, owner, friend, remark)
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (store *PlayerStore) FriendRemark(ctx context.Context, owner, friend uint32) (string, error) {
	if store == nil || store.db == nil {
		return "", fmt.Errorf("player store is unavailable")
	}
	var remark string
	err := store.db.QueryRowContext(ctx, `SELECT remark FROM friend_remarks WHERE owner_uin=? AND friend_uin=?`, owner, friend).Scan(&remark)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return remark, err
}
