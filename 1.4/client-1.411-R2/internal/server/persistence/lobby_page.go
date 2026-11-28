package persistence

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"qqtang/internal/game/equipment"
	"qqtang/internal/protocol/game"
)

// LobbyPageProfile contains only the selected page's display projection.
// Inventory is omitted for remote players; the caller projects equipment using
// the current live character. The requesting player's session stays authoritative.
type LobbyPageProfile struct {
	Profile   game.PlayerProfile
	Equipment []equipment.Assignment
}

func (store *PlayerStore) LoadLobbyPage(ctx context.Context, uins []uint32, self uint32, own game.PlayerProfile, withEquipment bool, now time.Time) (map[uint32]LobbyPageProfile, error) {
	if store == nil || store.db == nil {
		return nil, fmt.Errorf("lobby page store unavailable")
	}
	return loadLobbyPageFrom(ctx, store.db, uins, self, own, withEquipment, now)
}

func (view *LobbyReadView) LoadLobbyPage(ctx context.Context, uins []uint32, self uint32, own game.PlayerProfile, withEquipment bool, now time.Time) (map[uint32]LobbyPageProfile, error) {
	if view == nil || view.db == nil {
		return nil, fmt.Errorf("lobby page read view unavailable")
	}
	return loadLobbyPageFrom(ctx, view.db, uins, self, own, withEquipment, now)
}

type lobbyPageQueryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

// Seven bounded SELECTs at most, independent of page population: profile,
// family, spouse, equipment, staff, weekly colour and timed entitlement.
// Separate one-to-many reads avoid multiplying family/equipment rows in a JOIN.
// There is no cross-request cache, mutation, transaction or all-table snapshot.
func loadLobbyPageFrom(ctx context.Context, db lobbyPageQueryer, uins []uint32, self uint32, own game.PlayerProfile, withEquipment bool, now time.Time) (map[uint32]LobbyPageProfile, error) {
	if now.IsZero() || len(uins) > game.PlayerListMaximumCount {
		return nil, fmt.Errorf("invalid lobby page size or time")
	}
	page := make(map[uint32]LobbyPageProfile, len(uins))
	all, remote := make([]any, 0, len(uins)), make([]any, 0, len(uins))
	for _, uin := range uins {
		if uin == 0 {
			return nil, fmt.Errorf("lobby page UIN must be non-zero")
		}
		if _, exists := page[uin]; exists {
			continue
		}
		page[uin] = LobbyPageProfile{}
		all = append(all, uin)
		if uin == self {
			page[uin] = LobbyPageProfile{Profile: own}
		} else {
			remote = append(remote, uin)
		}
	}
	if len(all) == 0 {
		return page, nil
	}
	in := func(args []any) string { return "(" + strings.TrimSuffix(strings.Repeat("?,", len(args)), ",") + ")" }
	read := func(query string, args []any, scan func(*sql.Rows) error) error {
		rows, err := db.QueryContext(ctx, query, args...)
		if err != nil {
			return err
		}
		for rows.Next() {
			if err = scan(rows); err != nil {
				rows.Close()
				return err
			}
		}
		err = rows.Err()
		closeErr := rows.Close()
		if err != nil {
			return err
		}
		return closeErr
	}
	if len(remote) != 0 {
		found := make(map[uint32]bool, len(remote))
		if err := read(`SELECT uin,profile_json FROM local_players WHERE uin IN `+in(remote), remote, func(rows *sql.Rows) error {
			var uin uint32
			var encoded string
			if err := rows.Scan(&uin, &encoded); err != nil {
				return err
			}
			var p game.PlayerProfile
			if err := json.Unmarshal([]byte(encoded), &p); err != nil {
				return fmt.Errorf("decode lobby profile %d: %w", uin, err)
			}
			p.MigrateLegacyPatternModes()
			p.EnsurePatternModeRecords()
			p.GameInfo.RoleID = 0
			p.Inventory = nil
			p.KinIndex, p.KinName, p.KinFlagID, p.SpouseUIN = 0, "", game.KinFlagID{}, 0
			page[uin] = LobbyPageProfile{Profile: p}
			found[uin] = true
			return nil
		}); err != nil {
			return nil, fmt.Errorf("load lobby page profiles: %w", err)
		}
		for _, raw := range remote {
			if !found[raw.(uint32)] {
				return nil, fmt.Errorf("lobby page profile %d: %w", raw, sql.ErrNoRows)
			}
		}
		if err := read(`SELECT m.uin,f.kin_index,f.name,f.flag_id FROM kin_members m JOIN kin_families f ON f.kin_index=m.kin_index WHERE m.uin IN `+in(remote), remote, func(rows *sql.Rows) error {
			var uin, index uint32
			var name string
			var flag []byte
			if err := rows.Scan(&uin, &index, &name, &flag); err != nil {
				return err
			}
			p := page[uin]
			if len(flag) != len(p.Profile.KinFlagID) {
				return fmt.Errorf("kin %d flag length %d, want %d", index, len(flag), len(p.Profile.KinFlagID))
			}
			p.Profile.KinIndex, p.Profile.KinName = index, name
			copy(p.Profile.KinFlagID[:], flag)
			page[uin] = p
			return nil
		}); err != nil {
			return nil, fmt.Errorf("load lobby page families: %w", err)
		}
		if err := read(`SELECT self.uin,other.uin FROM marriage_members self JOIN marriage_members other ON other.marriage_id=self.marriage_id AND other.uin<>self.uin WHERE self.uin IN `+in(remote), remote, func(rows *sql.Rows) error {
			var uin, spouse uint32
			if err := rows.Scan(&uin, &spouse); err != nil {
				return err
			}
			p := page[uin]
			p.Profile.SpouseUIN = spouse
			page[uin] = p
			return nil
		}); err != nil {
			return nil, fmt.Errorf("load lobby page spouses: %w", err)
		}
		for _, raw := range remote {
			p := page[raw.(uint32)].Profile
			if err := p.Validate(); err != nil {
				return nil, fmt.Errorf("validate lobby page profile %d: %w", raw, err)
			}
		}
	}
	if withEquipment {
		args := append(append([]any(nil), all...), game.LocalPermanentAvailablePeriod, now.Unix())
		if err := read(`SELECT loadout.uin,loadout.role_id,loadout.slot,loadout.item_id FROM player_loadouts loadout JOIN player_inventory inventory ON inventory.uin=loadout.uin AND inventory.item_id=loadout.item_id WHERE loadout.uin IN `+in(all)+` AND inventory.quantity>0 AND inventory.available_period>0 AND (inventory.buy_time=0 OR inventory.available_period=? OR inventory.buy_time+inventory.available_period>?)`, args, func(rows *sql.Rows) error {
			var uin uint32
			var roleID, itemID int64
			var slot string
			if err := rows.Scan(&uin, &roleID, &slot, &itemID); err != nil {
				return err
			}
			p := page[uin]
			p.Equipment = append(p.Equipment, equipment.Assignment{RoleID: byte(roleID), Slot: equipment.Slot(slot), ItemID: uint16(itemID)})
			page[uin] = p
			return nil
		}); err != nil {
			return nil, fmt.Errorf("load lobby page equipment: %w", err)
		}
		for uin, p := range page {
			equipment.SortAssignments(p.Equipment)
			page[uin] = p
		}
	}
	managed, newbie, purple := map[uint32]uint32{}, map[uint32]uint8{}, map[uint32]bool{}
	if err := read(`SELECT uin,identity FROM player_staff_roles WHERE uin IN `+in(all), all, func(rows *sql.Rows) error {
		var uin, v uint32
		if err := rows.Scan(&uin, &v); err != nil {
			return err
		}
		managed[uin] = v
		return nil
	}); err != nil {
		return nil, fmt.Errorf("load lobby page staff: %w", err)
	}
	if err := read(`SELECT uin,role FROM player_newbie_roles WHERE uin IN `+in(all), all, func(rows *sql.Rows) error {
		var uin uint32
		var v uint8
		if err := rows.Scan(&uin, &v); err != nil {
			return err
		}
		newbie[uin] = v
		return nil
	}); err != nil {
		return nil, fmt.Errorf("load lobby page colours: %w", err)
	}
	args := append(append([]any(nil), all...), now.Unix())
	if err := read(`SELECT uin FROM player_timed_purple_diamond WHERE uin IN `+in(all)+` AND expires_unix>?`, args, func(rows *sql.Rows) error {
		var uin uint32
		if err := rows.Scan(&uin); err != nil {
			return err
		}
		purple[uin] = true
		return nil
	}); err != nil {
		return nil, fmt.Errorf("load lobby page timed identities: %w", err)
	}
	for uin, p := range page {
		v, ok := managed[uin]
		p.Profile.Identity = projectEffectiveIdentity(p.Profile.Identity, v, ok, newbie[uin], purple[uin])
		page[uin] = p
	}
	return page, nil
}
