package persistence

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
)

func TestTimedEffectConsumesOnceRejectsStackingAndExpires(t *testing.T) {
	ctx := context.Background()
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	const (
		uin    uint32 = 1_000_001
		itemID uint16 = 4052
	)
	profile := game.DefaultPlayerProfile()
	profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(itemID, 2)}
	if err = store.Save(ctx, uin, profile); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 9, 22, 12, 0, 0, 0, time.Local)
	remaining, expires, err := store.ActivateTimedEffect(ctx, uin, TimedEffectChatTome, itemID, now, 24*time.Hour)
	if err != nil || remaining != 1 || !expires.Equal(ChatTomeDayStart(now).Add(24*time.Hour)) {
		t.Fatalf("first activation = remaining %d expires %v err %v", remaining, expires, err)
	}
	if _, _, err = store.ActivateTimedEffect(ctx, uin, TimedEffectChatTome, itemID, now.Add(time.Hour), 24*time.Hour); err == nil {
		t.Fatal("stacking an active timed effect succeeded")
	}
	item, found, err := store.InventoryItem(ctx, uin, itemID)
	if err != nil || !found || item.NumOfItem != 1 {
		t.Fatalf("rejected stacking consumed an item: item=%+v found=%t err=%v", item, found, err)
	}
	activeItem, activeExpiry, active, err := store.ActiveTimedEffect(ctx, uin, TimedEffectChatTome, expires.Add(-time.Second))
	if err != nil || !active || activeItem != itemID || !activeExpiry.Equal(expires) {
		t.Fatalf("active effect = item %d expiry %v active %t err %v", activeItem, activeExpiry, active, err)
	}
	if _, _, active, err = store.ActiveTimedEffect(ctx, uin, TimedEffectChatTome, expires); err != nil || active {
		t.Fatalf("effect at expiry active=%t err=%v", active, err)
	}
	remaining, _, err = store.ActivateTimedEffect(ctx, uin, TimedEffectChatTome, itemID, expires, 24*time.Hour)
	if err != nil || remaining != 0 {
		t.Fatalf("activation after expiry = remaining %d err %v", remaining, err)
	}
}

func TestSevenDayLoveCardKeepsPurchasedDurationAndRejectsOverlap(t *testing.T) {
	ctx := context.Background()
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	const uin uint32 = 1_000_001
	profile := game.DefaultPlayerProfile()
	profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(4061, 1), game.NewPermanentItemInfo(4062, 2)}
	if err = store.Save(ctx, uin, profile); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 9, 23, 10, 0, 0, 0, time.Local)
	remaining, expires, err := store.ActivateTimedEffect(ctx, uin, TimedEffectLoveCard, 4062, now, 7*24*time.Hour)
	if err != nil || remaining != 1 || !expires.Equal(now.Add(7*24*time.Hour)) {
		t.Fatalf("seven-day activation = remaining %d expiry %s err %v", remaining, expires, err)
	}
	if _, _, err = store.ActivateTimedEffect(ctx, uin, TimedEffectLoveCard, 4061, now.Add(time.Hour), 24*time.Hour); err == nil {
		t.Fatal("one-day card overlapped an active seven-day card")
	}
	if _, _, active, err := store.ActiveTimedEffect(ctx, uin, TimedEffectLoveCard, now.Add(6*24*time.Hour)); err != nil || !active {
		t.Fatalf("love card before expiry active=%t err=%v", active, err)
	}
	if _, _, active, err := store.ActiveTimedEffect(ctx, uin, TimedEffectLoveCard, expires); err != nil || active {
		t.Fatalf("love card at expiry active=%t err=%v", active, err)
	}
	if item, found, err := store.InventoryItem(ctx, uin, 4061); err != nil || !found || item.NumOfItem != 1 {
		t.Fatalf("rejected one-day activation consumed inventory: %+v found=%t err=%v", item, found, err)
	}
}

func TestReserveDailyChatIdleSecondsCapsAndSeparatesDays(t *testing.T) {
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx := context.Background()
	if got, err := store.ReserveDailyChatIdleSeconds(ctx, 1, "2026-09-22", 17_990, 18_000); err != nil || got != 17_990 {
		t.Fatalf("first reservation = %d, %v", got, err)
	}
	if got, err := store.ReserveDailyChatIdleSeconds(ctx, 1, "2026-09-22", 20, 18_000); err != nil || got != 10 {
		t.Fatalf("capped reservation = %d, %v", got, err)
	}
	if got, err := store.ReserveDailyChatIdleSeconds(ctx, 1, "2026-09-22", 10, 18_000); err != nil || got != 0 {
		t.Fatalf("exhausted reservation = %d, %v", got, err)
	}
	if got, err := store.ReserveDailyChatIdleSeconds(ctx, 1, "2026-09-23", 10, 18_000); err != nil || got != 10 {
		t.Fatalf("next-day reservation = %d, %v", got, err)
	}
}
