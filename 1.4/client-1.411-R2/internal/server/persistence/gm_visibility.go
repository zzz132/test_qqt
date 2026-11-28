package persistence

import (
	"context"
	"fmt"

	"qqtang/internal/protocol/game"
)

// PermanentBannedUINs projects visibility for GM rosters only. It neither
// deletes profiles nor changes login enforcement or the explicit unban API.
func (store *PlayerStore) PermanentBannedUINs(ctx context.Context) (map[uint32]struct{}, error) {
	if store == nil || store.db == nil {
		return nil, fmt.Errorf("player store is nil")
	}
	rows, err := store.db.QueryContext(ctx, `SELECT uin FROM local_players
		WHERE CASE WHEN json_valid(profile_json)
			THEN COALESCE(CAST(json_extract(profile_json, '$.banned_until') AS INTEGER), 0)
			ELSE 0 END >= ?`, game.BannedUntilForever)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	hidden := make(map[uint32]struct{})
	for rows.Next() {
		var uin uint32
		if err := rows.Scan(&uin); err != nil {
			return nil, err
		}
		hidden[uin] = struct{}{}
	}
	return hidden, rows.Err()
}
