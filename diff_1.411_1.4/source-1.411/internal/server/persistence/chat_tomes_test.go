package persistence

import (
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
)

func TestChatTomesIndependentActivationExpiryAndReload(t *testing.T) {
	for name, order := range map[string][]uint16{
		"low_to_high": {4052, 4055, 4058},
		"high_to_low": {4058, 4055, 4052},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "players.sqlite")
			store, err := OpenPlayerStore(path)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { store.Close() })
			const uin uint32 = 1000001
			profile := game.DefaultPlayerProfile()
			profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(4052, 2), game.NewPermanentItemInfo(4055, 2), game.NewPermanentItemInfo(4058, 2)}
			if err := store.Save(t.Context(), uin, profile); err != nil {
				t.Fatal(err)
			}
			now := time.Date(2026, 10, 1, 12, 0, 0, 0, time.Local)
			expiries := make(map[uint16]time.Time)
			for index, id := range order {
				started := now.Add(time.Duration(index) * time.Hour)
				duration := time.Duration(index+1) * 24 * time.Hour
				remaining, expires, err := store.ActivateTimedEffect(t.Context(), uin, TimedEffectChatTome, id, started, duration)
				if err != nil || remaining != 1 || !expires.Equal(ChatTomeDayStart(started).Add(duration)) {
					t.Fatalf("activate item %d = remaining %d expiry %v, %v", id, remaining, expires, err)
				}
				expiries[id] = expires
			}
			for _, id := range order {
				if _, _, err := store.ActivateTimedEffect(t.Context(), uin, TimedEffectChatTome, id, now.Add(3*time.Hour), 24*time.Hour); err == nil {
					t.Fatalf("a second copy of active tome %d was accepted", id)
				}
				item, found, err := store.InventoryItem(t.Context(), uin, id)
				if err != nil || !found || item.NumOfItem != 1 {
					t.Fatalf("rejected duplicate consumed item %d: %+v, %t, %v", id, item, found, err)
				}
			}
			if err := store.Close(); err != nil {
				t.Fatal(err)
			}
			store, err = OpenPlayerStore(path)
			if err != nil {
				t.Fatal(err)
			}
			effects, err := store.ActiveChatTomes(t.Context(), uin, now.Add(3*time.Hour))
			if err != nil || len(effects) != 3 {
				t.Fatalf("reloaded effects = %+v, %v", effects, err)
			}
			for _, effect := range effects {
				if !effect.ExpiresAt.Equal(expiries[effect.ItemID]) {
					t.Fatalf("item %d expiry changed to %v from %v", effect.ItemID, effect.ExpiresAt, expiries[effect.ItemID])
				}
			}
			for index, id := range order {
				effects, err := store.ActiveChatTomes(t.Context(), uin, expiries[id])
				if err != nil || len(effects) != len(order)-index-1 {
					t.Fatalf("effects at item %d expiry = %+v, %v", id, effects, err)
				}
				for _, effect := range effects {
					if effect.ItemID == id {
						t.Fatalf("expired tome %d remained active", id)
					}
				}
			}
			if remaining, _, err := store.ActivateTimedEffect(t.Context(), uin, TimedEffectChatTome, order[0], now.Add(26*time.Hour), 24*time.Hour); err != nil || remaining != 0 {
				t.Fatalf("reactivate after independent expiry = %d, %v", remaining, err)
			}
		})
	}
}

func TestChatTomesDeduplicateLegacyRowsWithoutLosingPaidExpiry(t *testing.T) {
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	const uin uint32 = 1000001
	profile := game.DefaultPlayerProfile()
	profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(4052, 1), game.NewPermanentItemInfo(4058, 1)}
	if err := store.Save(t.Context(), uin, profile); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 10, 1, 12, 0, 0, 0, time.Local)
	for _, row := range []struct {
		kind  string
		item  uint16
		hours time.Duration
	}{{"chat_tome", 4052, 24}, {"chat_tome_4052", 4052, 48}, {"chat_tome_4055", 4055, 36}} {
		if _, err := store.db.Exec(`INSERT INTO player_timed_effects(uin, effect_kind, item_id, expires_unix) VALUES(?, ?, ?, ?)`,
			uin, row.kind, row.item, now.Add(row.hours*time.Hour).Unix()); err != nil {
			t.Fatal(err)
		}
	}
	want := []ChatTomeEffect{{ItemID: 4052, ExpiresAt: now.Add(48 * time.Hour)}, {ItemID: 4055, ExpiresAt: now.Add(36 * time.Hour)}}
	if effects, err := store.ActiveChatTomes(t.Context(), uin, now); err != nil || !reflect.DeepEqual(effects, want) {
		t.Fatalf("deduplicated effects = %+v, want %+v, %v", effects, want, err)
	}
	if _, _, err := store.ActivateTimedEffect(t.Context(), uin, TimedEffectChatTome, 4058, now, 24*time.Hour); err != nil {
		t.Fatalf("third tier could not coexist with legacy tiers: %v", err)
	}
	if _, _, err := store.ActivateTimedEffect(t.Context(), uin, TimedEffectChatTome, 4052, now.Add(25*time.Hour), 24*time.Hour); err == nil {
		t.Fatal("expired common row hid an active per-card copy")
	}
}
