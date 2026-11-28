package persistence

import (
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
)

func TestReopenPreservesUnusedCardsAndRestoresPermanentRings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "players.db")
	store, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	const uin uint32 = 1000001
	profile := game.DefaultPlayerProfile()
	ring := game.NewPermanentItemInfo(9026, 1)
	ring.BuyTime, ring.AvailPeriod = uint32(time.Now().Add(-time.Hour).Unix()), 1
	profile.Inventory = []game.ItemInfo{ring, game.NewPermanentItemInfo(4052, 2)}
	if err = store.Save(t.Context(), uin, profile); err != nil {
		t.Fatal(err)
	}
	// Simulate a paid buff from the previous purchase-activation version.
	expiry := time.Now().Add(2 * time.Hour).Unix()
	if _, err = store.db.Exec(`INSERT INTO player_timed_effects VALUES(?, 'chat_tome_4055', 4055, ?)`, uin, expiry); err != nil {
		t.Fatal(err)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if item, found, err := store.InventoryItem(t.Context(), uin, 9026); err != nil || !found || item.AvailPeriod != game.LocalPermanentAvailablePeriod || item.BuyTime != 0 {
		t.Fatalf("ring: %+v %t %v", item, found, err)
	}
	if item, found, err := store.InventoryItem(t.Context(), uin, 4052); err != nil || !found || item.NumOfItem != 2 {
		t.Fatalf("stock: %+v %t %v", item, found, err)
	}
	if id, end, active, err := store.ActiveTimedEffect(t.Context(), uin, TimedEffectChatTome, time.Now()); err != nil || !active || id != 4055 || end.Unix() != expiry {
		t.Fatalf("paid effect changed: %d %v %t %v", id, end, active, err)
	}
	_, newExpiry, err := store.ActivateTimedEffect(t.Context(), uin, TimedEffectChatTome, 4052, time.Now(), 24*time.Hour)
	if err != nil {
		t.Fatalf("another tome tier could not coexist with legacy paid effect: %v", err)
	}
	legacyExpiry := ChatTomeDayStart(time.Unix(expiry, 0))
	if legacyExpiry.Unix() < expiry {
		legacyExpiry = legacyExpiry.Add(24 * time.Hour)
	}
	if effects, err := store.ActiveChatTomes(t.Context(), uin, newExpiry.Add(-time.Second)); err != nil || len(effects) != 2 {
		t.Fatalf("calendar expiry lost a paid or newly activated tome: %+v %v", effects, err)
	}
	wantRemaining := 0
	if legacyExpiry.After(newExpiry) {
		wantRemaining = 1
	}
	if effects, err := store.ActiveChatTomes(t.Context(), uin, newExpiry); err != nil || len(effects) != wantRemaining || (wantRemaining == 1 && effects[0].ItemID != 4055) {
		t.Fatalf("new tome did not expire independently at midnight: %+v %v", effects, err)
	}
	if effects, err := store.ActiveChatTomes(t.Context(), uin, legacyExpiry); err != nil || len(effects) != 0 {
		t.Fatalf("aligned legacy expiry remained active: %+v %v", effects, err)
	}
}
