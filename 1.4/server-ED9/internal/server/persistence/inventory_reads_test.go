package persistence

import (
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
)

func TestInventoryKindCountExpiryAndEmptyAccount(t *testing.T) {
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "players.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	const uin = 1000001
	now := time.Now().Truncate(time.Second)
	profile := game.DefaultPlayerProfile()
	profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(1000, 10)}
	for id, age := range map[uint16]uint32{1001: 30, 1002: 60, 1003: 90} {
		item := game.NewPermanentItemInfo(id, 1)
		item.BuyTime, item.AvailPeriod = uint32(now.Unix())-age, 60
		profile.Inventory = append(profile.Inventory, item)
	}
	profile.MutedUntil = game.MutedUntilForever
	if err := store.Save(t.Context(), uin, profile); err != nil {
		t.Fatal(err)
	}
	count, err := store.InventoryKindCount(t.Context(), uin, now)
	if err != nil || count != 2 {
		t.Fatalf("usable kinds: %d, %v", count, err)
	}
	until, err := store.LoadMuteUntil(t.Context(), uin)
	if err != nil || until != profile.MutedUntil {
		t.Fatalf("mute: %d, %v", until, err)
	}
	profile.Inventory = nil
	if err := store.Save(t.Context(), uin, profile); err != nil {
		t.Fatal(err)
	}
	if count, err := store.InventoryKindCount(t.Context(), uin, now); err != nil || count != 0 {
		t.Fatalf("empty inventory: %d, %v", count, err)
	}
	if _, err := store.InventoryKindCount(t.Context(), uin+1, now); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("missing account must not look like an empty bag: %v", err)
	}
}

func TestItemStatusWritesOnlyRequestedRowsAndRollsBack(t *testing.T) {
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "players.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	const uin = 1000001
	profile := game.DefaultPlayerProfile()
	for id := uint16(1000); id < 2000; id++ {
		profile.Inventory = append(profile.Inventory, game.NewPermanentItemInfo(id, 1))
	}
	if err := store.Save(t.Context(), uin, profile); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.ExecContext(t.Context(), `
		UPDATE local_players SET profile_json=json_set(profile_json,'$.unknown_test_field','keep') WHERE uin=1000001;
		CREATE TRIGGER status_no_insert BEFORE INSERT ON player_inventory BEGIN SELECT RAISE(ABORT,'unexpected full inventory insert'); END;
		CREATE TRIGGER status_no_delete BEFORE DELETE ON player_inventory BEGIN SELECT RAISE(ABORT,'unexpected inventory delete'); END;
		CREATE TRIGGER status_no_unrelated_update BEFORE UPDATE ON player_inventory WHEN OLD.item_id!=1000 BEGIN SELECT RAISE(ABORT,'unrelated item changed'); END;
	`); err != nil {
		t.Fatal(err)
	}
	item := profile.Inventory[0]
	item.ItemStatus = game.ItemStatusCollected
	if err := store.SaveItemStatusChanges(t.Context(), uin, []game.ItemInfo{item}, nil); err != nil {
		t.Fatal(err)
	}
	loaded, err := store.Load(t.Context(), uin)
	if err != nil || len(loaded.Inventory) != 1000 || loaded.Inventory[0].ItemStatus != game.ItemStatusCollected {
		t.Fatalf("targeted status save: kinds=%d, %v", len(loaded.Inventory), err)
	}
	var unknown string
	if err := store.db.QueryRowContext(t.Context(), `SELECT json_extract(profile_json,'$.unknown_test_field') FROM local_players WHERE uin=?`, uin).Scan(&unknown); err != nil || unknown != "keep" {
		t.Fatalf("profile was overwritten: %q, %v", unknown, err)
	}
	item.ItemStatus = game.ItemStatusAvailable
	missing := game.NewPermanentItemInfo(60000, 1)
	if err := store.SaveItemStatusChanges(t.Context(), uin, []game.ItemInfo{item, missing}, nil); !errors.Is(err, ErrInventoryItemMissing) {
		t.Fatalf("missing item: %v", err)
	}
	loaded, err = store.Load(t.Context(), uin)
	if err != nil || loaded.Inventory[0].ItemStatus != game.ItemStatusCollected {
		t.Fatal("partial item-status transaction committed", err)
	}
}

func BenchmarkInventoryCountStorage(b *testing.B) {
	store, err := OpenPlayerStore(filepath.Join(b.TempDir(), "players.db"))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = store.Close() })
	profile := game.DefaultPlayerProfile()
	for id := uint16(1000); id < 2000; id++ {
		profile.Inventory = append(profile.Inventory, game.NewPermanentItemInfo(id, 1))
	}
	if err := store.Save(b.Context(), 1000001, profile); err != nil {
		b.Fatal(err)
	}
	b.Run("full_profile", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if _, err := store.Load(b.Context(), 1000001); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("count_only", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if _, err := store.InventoryKindCount(b.Context(), 1000001, time.Now()); err != nil {
				b.Fatal(err)
			}
		}
	})
}
