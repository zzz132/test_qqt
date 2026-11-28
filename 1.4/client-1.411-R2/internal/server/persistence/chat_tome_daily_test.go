package persistence

import (
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
)

func TestDailyChatTomesMidnightOfflineRestartAndUnusedInventory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "players.sqlite")
	store, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	profile := game.DefaultPlayerProfile()
	profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(4052, 2), game.NewPermanentItemInfo(4055, 2),
		game.NewPermanentItemInfo(4058, 2), game.NewPermanentItemInfo(4062, 2)}
	if err := store.Save(t.Context(), 1, profile); err != nil {
		t.Fatal(err)
	}
	if err := store.Save(t.Context(), 2, profile); err != nil {
		t.Fatal(err)
	}
	before := time.Date(2026, 10, 5, 23, 59, 59, 0, chatTomeBeijing)
	for id, days := range map[uint16]int{4052: 2, 4055: 3, 4058: 1} {
		remaining, expiry, err := store.ActivateTimedEffect(t.Context(), 1, TimedEffectChatTome, id, before, time.Duration(days)*24*time.Hour)
		if err != nil || remaining != 1 || !expiry.Equal(ChatTomeDayStart(before).AddDate(0, 0, days)) {
			t.Fatalf("activate %d: remaining=%d expiry=%v err=%v", id, remaining, expiry, err)
		}
	}
	_, loveExpiry, err := store.ActivateTimedEffect(t.Context(), 1, TimedEffectLoveCard, 4062, before, 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	check := func(at time.Time, want uint32) {
		t.Helper()
		got, err := store.DailyChatTomeMultiplier(t.Context(), 1, at.In(time.FixedZone("Tokyo", 9*60*60)))
		if err != nil || got != want {
			t.Fatalf("multiplier at %v = %d, %v, want %d", at, got, err, want)
		}
	}
	check(before, 8)
	after := before.Add(time.Second)
	var group sync.WaitGroup
	for range 16 {
		group.Go(func() {
			if err := store.RefreshDailyChatTomes(t.Context(), after); err != nil {
				t.Error(err)
			}
		})
	}
	group.Wait()
	check(after, 4)
	effects, err := store.ActiveChatTomes(t.Context(), 1, after)
	if err != nil || len(effects) != 2 {
		t.Fatalf("remaining effects = %+v, %v", effects, err)
	}
	for _, effect := range effects {
		wantDays := int64(1)
		if effect.ItemID == 4055 {
			wantDays = 2
		}
		if days := int64(effect.ExpiresAt.Sub(ChatTomeDayStart(after)) / (24 * time.Hour)); days != wantDays {
			t.Fatalf("remaining days for %d = %d, want %d", effect.ItemID, days, wantDays)
		}
	}
	// A restart must reuse the committed daily snapshot even when all writes to
	// these tables are forbidden. Repeated reads must never decrement twice.
	var triggers []string
	for _, table := range []string{"player_timed_effects", "player_chat_tome_daily_bonus", "chat_tome_daily_state"} {
		for _, operation := range []string{"INSERT", "UPDATE", "DELETE"} {
			name := fmt.Sprintf("forbid_daily_%s_%s", table, operation)
			if _, err := store.db.Exec(`CREATE TRIGGER ` + name + ` BEFORE ` + operation + ` ON ` + table + ` BEGIN SELECT RAISE(ABORT,'daily recomputation'); END`); err != nil {
				t.Fatal(err)
			}
			triggers = append(triggers, name)
		}
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	for range 100 {
		check(after.Add(12*time.Hour), 4)
	}
	for _, name := range triggers {
		if _, err := store.db.Exec(`DROP TRIGGER ` + name); err != nil {
			t.Fatal(err)
		}
	}
	check(after.AddDate(0, 0, 2), 1) // Both remaining cards expire while offline.
	var rows int
	if err := store.db.QueryRow(`SELECT COUNT(*) FROM player_chat_tome_daily_bonus`).Scan(&rows); err != nil || rows != 0 {
		t.Fatalf("expired account/day snapshots retained: %d, %v", rows, err)
	}
	for _, uin := range []uint32{1, 2} {
		for _, id := range []uint16{4052, 4055, 4058, 4062} {
			item, found, err := store.InventoryItem(t.Context(), uin, id)
			want := uint32(1)
			if uin == 2 {
				want = 2
			}
			if err != nil || !found || item.NumOfItem != want {
				t.Fatalf("midnight consumed unused stock for %d/%d: %+v, %v", uin, id, item, err)
			}
		}
	}
	if _, expiry, active, err := store.ActiveTimedEffect(t.Context(), 1, TimedEffectLoveCard, after.AddDate(0, 0, 2)); err != nil || !active || !expiry.Equal(loveExpiry) {
		t.Fatalf("chat day settlement changed love card: %v/%t, %v", expiry, active, err)
	}
}

func TestDailyChatTomesMigrationPreservesPaidExpiryAndDeduplicatesTiers(t *testing.T) {
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.Save(t.Context(), 1, game.DefaultPlayerProfile()); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 10, 5, 12, 0, 0, 0, chatTomeBeijing)
	for _, row := range []struct {
		kind   string
		item   uint16
		expiry time.Time
	}{{"chat_tome", 4052, now.Add(time.Hour)}, {"chat_tome_4052", 4052, now.Add(25 * time.Hour)},
		{"chat_tome_4055", 4055, now.Add(-time.Second)}, {"love_card", 4062, now.Add(7 * time.Hour)}} {
		if _, err := store.db.Exec(`INSERT INTO player_timed_effects VALUES(?,?,?,?)`, 1, row.kind, row.item, row.expiry.Unix()); err != nil {
			t.Fatal(err)
		}
	}
	if multiplier, err := store.DailyChatTomeMultiplier(t.Context(), 1, now); err != nil || multiplier != 2 {
		t.Fatalf("legacy tiers counted twice or resurrected: %d, %v", multiplier, err)
	}
	effects, err := store.ActiveChatTomes(t.Context(), 1, now)
	wantExpiry := ChatTomeDayStart(now).Add(48 * time.Hour)
	if err != nil || len(effects) != 1 || !effects[0].ExpiresAt.Equal(wantExpiry) || effects[0].ExpiresAt.Before(now.Add(25*time.Hour)) {
		t.Fatalf("paid expiry shortened: %+v, %v", effects, err)
	}
	if _, expiry, _, err := store.ActiveTimedEffect(t.Context(), 1, TimedEffectLoveCard, now); err != nil || !expiry.Equal(now.Add(7*time.Hour)) {
		t.Fatalf("migration modified elapsed love-card duration: %v, %v", expiry, err)
	}
}

func TestDailyChatTomesRefreshAndActivationFailuresRollback(t *testing.T) {
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	profile := game.DefaultPlayerProfile()
	profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(4052, 2), game.NewPermanentItemInfo(4055, 2)}
	if err := store.Save(t.Context(), 1, profile); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 10, 5, 12, 0, 0, 0, chatTomeBeijing)
	if _, _, err := store.ActivateTimedEffect(t.Context(), 1, TimedEffectChatTome, 4052, now, 24*time.Hour); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.Exec(`CREATE TRIGGER reject_daily_marker BEFORE UPDATE ON chat_tome_daily_state
		BEGIN SELECT RAISE(ABORT,'injected daily commit failure'); END`); err != nil {
		t.Fatal(err)
	}
	after := ChatTomeDayStart(now).Add(24 * time.Hour)
	if err := store.RefreshDailyChatTomes(t.Context(), after); err == nil {
		t.Fatal("failed midnight settlement reported success")
	}
	if got, err := store.DailyChatTomeMultiplier(t.Context(), 1, now); err != nil || got != 2 {
		t.Fatalf("failed midnight erased the committed bonus: %d, %v", got, err)
	}
	var effects int
	if err := store.db.QueryRow(`SELECT COUNT(*) FROM player_timed_effects WHERE uin=1`).Scan(&effects); err != nil || effects != 1 {
		t.Fatalf("failed midnight removed the paid card: %d, %v", effects, err)
	}
	if _, err := store.db.Exec(`DROP TRIGGER reject_daily_marker`); err != nil {
		t.Fatal(err)
	}
	if err := store.RefreshDailyChatTomes(t.Context(), after); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.Exec(`CREATE TRIGGER reject_activated_bonus BEFORE INSERT ON player_chat_tome_daily_bonus
		BEGIN SELECT RAISE(ABORT,'injected activation failure'); END`); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.ActivateTimedEffect(t.Context(), 1, TimedEffectChatTome, 4055, after, 24*time.Hour); err == nil {
		t.Fatal("failed bonus activation reported success")
	}
	item, _, err := store.InventoryItem(t.Context(), 1, 4055)
	if err != nil || item.NumOfItem != 2 {
		t.Fatalf("failed activation consumed stock: %+v, %v", item, err)
	}
	if got, err := store.DailyChatTomeMultiplier(t.Context(), 1, after); err != nil || got != 1 {
		t.Fatalf("failed activation changed the daily bonus: %d, %v", got, err)
	}
}
