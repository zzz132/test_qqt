package persistence

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestPetCodexReadSnapshotPreservesDailyBonusesAndBeijingRollover(t *testing.T) {
	store, _ := codexTestStore(t)
	const uin uint32 = 1000991
	codexDailySeed(t, store, uin)
	codexDailyTrackWrites(t, store)
	before := time.Date(2026, 10, 28, 23, 59, 59, 0, petCodexBeijing)
	codexDailyReleaseAt(t, store, uin, 25909, before)
	entries, daily, err := store.ReadPetCodexSnapshot(t.Context(), uin, before)
	if err != nil || len(entries) != 65 || !entries[0].Pending || entries[0].Activated || daily.ActivatedCount != 0 {
		t.Fatalf("pending snapshot: %+v %+v %v", entries, daily, err)
	}
	for i := 0; i < 6; i++ {
		_, again, err := store.ReadPetCodexSnapshot(t.Context(), uin, before)
		if err != nil || again != daily {
			t.Fatalf("daily aggregate changed: %+v %v", again, err)
		}
	}
	if count := codexDailyWrites(t, store); count != 1 {
		t.Fatalf("same-day reads took writer path: %d", count)
	}
	entries, after, err := store.ReadPetCodexSnapshot(t.Context(), uin, before.Add(time.Second))
	if err != nil || !entries[0].Activated || entries[0].Pending || after.ActivatedCount != 1 || after.PointBPS != 500 || after.MoneyBPS != 500 || after.DayKey != "2026-10-29" {
		t.Fatalf("rollover: %+v %+v %v", entries[0], after, err)
	}
}

func TestPetCodexReadSnapshotDatabaseWaitHonorsContext(t *testing.T) {
	store, _ := codexTestStore(t)
	const uin uint32 = 1000992
	codexDailySeed(t, store, uin)
	if _, _, err := store.ReadPetCodexSnapshot(t.Context(), uin, time.Now()); err != nil {
		t.Fatal(err)
	}
	// Occupy the production single connection, as another long transaction can.
	conn, err := store.db.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	entries, _, err := store.ReadPetCodexSnapshot(ctx, uin, time.Now())
	if !errors.Is(err, context.DeadlineExceeded) || entries != nil || time.Since(start) > time.Second {
		t.Fatalf("wait unbounded or partial data: %v %v", entries, err)
	}
}
