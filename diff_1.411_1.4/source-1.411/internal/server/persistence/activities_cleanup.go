package persistence

import (
	"context"
	"database/sql"
	"encoding/json"
	"sort"
	"time"

	"qqtang/internal/game/activities"
)

type activityExpiry struct {
	activityID string
	itemID     uint16
}

// All cleanup schedules ever published survive later drafts and revisions.
// An item currently used by a different, unfinished published activity is
// protected: a shared inventory stack cannot distinguish its originating event.
func activityExpiriesTx(ctx context.Context, tx *sql.Tx, at time.Time) ([]activityExpiry, error) {
	rows, err := tx.QueryContext(ctx, `SELECT activity_id,item_id FROM activity_cleanup_schedule WHERE cleanup_unix<=? ORDER BY activity_id,item_id`, at.Unix())
	if err != nil {
		return nil, err
	}
	candidates := []activityExpiry{}
	for rows.Next() {
		var e activityExpiry
		if err = rows.Scan(&e.activityID, &e.itemID); err != nil {
			rows.Close()
			return nil, err
		}
		if activityAllowedInThisRelease(e.activityID) {
			candidates = append(candidates, e)
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	if len(candidates) == 0 {
		return candidates, nil
	}
	rows, err = tx.QueryContext(ctx, `SELECT id,config_json FROM activity_configs`)
	if err != nil {
		return nil, err
	}
	configs := []activities.Config{}
	for rows.Next() {
		var id, encoded string
		var c activities.Config
		if err = rows.Scan(&id, &encoded); err != nil {
			rows.Close()
			return nil, err
		}
		if !activityAllowedInThisRelease(id) {
			continue
		}
		if err = json.Unmarshal([]byte(encoded), &c); err != nil {
			rows.Close()
			return nil, err
		}
		if activityAllowedInThisRelease(c.ID) {
			configs = append(configs, c)
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	out := []activityExpiry{}
	seen := map[uint16]bool{}
	for _, e := range candidates {
		protected := false
		for _, c := range configs {
			if c.ID == e.activityID || c.Status != "published" || !c.ClaimEndsAt.After(at) {
				continue
			}
			if activityUsesItem(c, e.itemID) {
				protected = true
				break
			}
		}
		if !protected && !seen[e.itemID] {
			out = append(out, e)
			seen[e.itemID] = true
		}
	}
	return out, nil
}
func activityUsesItem(c activities.Config, id uint16) bool {
	if c.Login != nil && c.Login.ItemID == id {
		return true
	}
	if c.Buy != nil && c.Buy.ItemID == id {
		return true
	}
	if c.Convert != nil && c.Convert.ItemID == id {
		return true
	}
	for _, n := range c.CleanupItemIDs {
		if n == id {
			return true
		}
	}
	for _, d := range c.DropSources {
		if d.ItemID == id {
			return true
		}
	}
	if c.BossDrops != nil {
		for _, b := range c.BossDrops.Bosses {
			for _, e := range b.Drops {
				if e.ItemID == id {
					return true
				}
			}
		}
	}
	for _, o := range c.Offers {
		for _, i := range o.Costs {
			if i.ItemID == id {
				return true
			}
		}
		for _, i := range o.Reward.Items {
			if i.ItemID == id {
				return true
			}
		}
	}
	if c.Lottery != nil {
		for _, p := range c.Lottery.Prizes {
			for _, i := range p.Reward.Items {
				if i.ItemID == id {
					return true
				}
			}
		}
	}
	return false
}
func (store *PlayerStore) CleanupExpiredActivities(ctx context.Context, at time.Time) (activities.CleanupResult, error) {
	uins, err := store.ActivityCleanupAccounts(ctx, at)
	if err != nil {
		return activities.CleanupResult{}, err
	}
	return store.CleanupExpiredActivitiesForAccounts(ctx, at, uins)
}

// The application layer locks this explicit snapshot before invoking cleanup.
func (store *PlayerStore) CleanupExpiredActivitiesForAccounts(ctx context.Context, at time.Time, uins []uint32) (activities.CleanupResult, error) {
	out := activities.CleanupResult{Accounts: []uint32{}}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	expiries, err := activityExpiriesTx(ctx, tx, at)
	if err != nil {
		return out, err
	}
	seen := map[uint32]bool{}
	removedIDs := map[uint16]bool{}
	for _, uin := range uins {
		if uin == 0 || seen[uin] {
			continue
		}
		seen[uin] = true
		changed := false
		for _, e := range expiries {
			var qty uint64
			err = tx.QueryRowContext(ctx, `SELECT quantity FROM player_inventory WHERE uin=? AND item_id=?`, uin, e.itemID).Scan(&qty)
			if err == sql.ErrNoRows {
				continue
			}
			if err != nil {
				return out, err
			}
			if _, err = tx.ExecContext(ctx, `DELETE FROM player_loadouts WHERE uin=? AND item_id=?`, uin, e.itemID); err != nil {
				return out, err
			}
			if _, err = tx.ExecContext(ctx, `DELETE FROM player_inventory WHERE uin=? AND item_id=?`, uin, e.itemID); err != nil {
				return out, err
			}
			if _, err = tx.ExecContext(ctx, `INSERT INTO activity_cleanup_history(activity_id,uin,item_id,quantity,cleaned_at) VALUES(?,?,?,?,?)`, e.activityID, uin, e.itemID, qty, at.Format(time.RFC3339Nano)); err != nil {
				return out, err
			}
			out.ItemsRemoved += qty
			removedIDs[e.itemID] = true
			changed = true
		}
		if changed {
			out.Accounts = append(out.Accounts, uin)
		}
	}
	for id := range removedIDs {
		out.ItemIDs = append(out.ItemIDs, id)
	}
	sort.Slice(out.ItemIDs, func(i, j int) bool { return out.ItemIDs[i] < out.ItemIDs[j] })
	sort.Slice(out.Accounts, func(i, j int) bool { return out.Accounts[i] < out.Accounts[j] })
	if err = tx.Commit(); err != nil {
		return activities.CleanupResult{}, err
	}
	return out, nil
}

// ActivityCleanupAccounts is a read-only affected-account snapshot. Before
// the first published expiry it does not enumerate or lock any player.
func (store *PlayerStore) ActivityCleanupAccounts(ctx context.Context, at time.Time) ([]uint32, error) {
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	expiries, err := activityExpiriesTx(ctx, tx, at)
	if err != nil {
		return nil, err
	}
	seen := map[uint32]bool{}
	for _, e := range expiries {
		rows, err := tx.QueryContext(ctx, `SELECT uin FROM player_inventory WHERE item_id=? AND quantity>0`, e.itemID)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var uin uint32
			if err = rows.Scan(&uin); err != nil {
				rows.Close()
				return nil, err
			}
			seen[uin] = true
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	out := make([]uint32, 0, len(seen))
	for uin := range seen {
		out = append(out, uin)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return out, nil
}
