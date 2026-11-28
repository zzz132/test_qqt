package persistence

import (
	"context"
	"path/filepath"
	"testing"
)

func TestReserveDailyMoneyCapsAndSeparatesDays(t *testing.T) {
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx := context.Background()
	if got, err := store.ReserveDailyMoney(ctx, 1, "2026-09-22", 49_000, 50_000); err != nil || got != 49_000 {
		t.Fatalf("first reservation = %d, %v", got, err)
	}
	if got, err := store.ReserveDailyMoney(ctx, 1, "2026-09-22", 2_000, 50_000); err != nil || got != 1_000 {
		t.Fatalf("capped reservation = %d, %v", got, err)
	}
	if got, err := store.ReserveDailyMoney(ctx, 1, "2026-09-22", 1, 50_000); err != nil || got != 0 {
		t.Fatalf("exhausted reservation = %d, %v", got, err)
	}
	if got, err := store.ReserveDailyMoney(ctx, 1, "2026-09-23", 2_000, 50_000); err != nil || got != 2_000 {
		t.Fatalf("next-day reservation = %d, %v", got, err)
	}
}
