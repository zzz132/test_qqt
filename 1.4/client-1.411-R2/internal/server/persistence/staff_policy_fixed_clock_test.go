package persistence

import (
	"testing"
	"time"

	"qqtang/internal/protocol/game"
)

// These tests isolate the existing month-boundary rule from the wall clock.
// The legacy TestStaffSalaryDailyIdempotenceRestartAndPromotion uses
// time.Now().AddDate(0,0,1) and is date-sensitive when run on the last day of
// a month; this file documents the same product behavior with fixed dates.
func staffFixedClock(t *testing.T) time.Time {
	t.Helper()
	return time.Date(2026, 3, 15, 12, 0, 0, 0, time.FixedZone("Asia/Shanghai", 8*3600))
}

func TestStaffSalaryFixedClockSameMonthNextDay(t *testing.T) {
	store, _ := staffStore(t)
	staffSeed(t, store, 1, game.IdentityPatrol)
	at := staffFixedClock(t)
	if _, err := store.ReconcileStaffPolicyAccount(t.Context(), 1, at); err != nil {
		t.Fatal(err)
	}
	if err := store.SetIdentities(t.Context(), IdentityBatch{UINs: []uint32{1}, Identity: game.IdentityWithStaffPerks(uint32(game.IdentityStreamer | game.IdentityPatrol))}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ReconcileStaffPolicyAccount(t.Context(), 1, at); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ReconcileStaffPolicyAccount(t.Context(), 1, at.AddDate(0, 0, 1)); err != nil {
		t.Fatal(err)
	}
	profile, _ := store.Load(t.Context(), 1)
	if profile.GameInfo.Money != 90010 {
		t.Fatalf("same-month next day salary = %d, want 90010", profile.GameInfo.Money)
	}
}

func TestStaffStreamerExpiresAtFixedBeijingMonthBoundary(t *testing.T) {
	store, _ := staffStore(t)
	staffSeed(t, store, 1, game.IdentityStreamer|game.IdentityPatrol)
	if _, err := store.db.ExecContext(t.Context(), `UPDATE player_staff_roles SET streamer_month='2026-03' WHERE uin=1`); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 3, 31, 12, 0, 0, 0, time.FixedZone("Asia/Shanghai", 8*3600))
	if _, err := store.ReconcileStaffPolicyAccount(t.Context(), 1, at); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ReconcileStaffPolicyAccount(t.Context(), 1, at.AddDate(0, 0, 1)); err != nil {
		t.Fatal(err)
	}
	profile, _ := store.Load(t.Context(), 1)
	if profile.GameInfo.Money != 65010 {
		t.Fatalf("month-boundary salary = %d, want 65010", profile.GameInfo.Money)
	}
	if profile.Identity&uint32(game.IdentityStreamer) != 0 || profile.Identity&uint32(game.IdentityPurpleDiamond) == 0 {
		t.Fatalf("streamer did not expire to diamond: %#x", profile.Identity)
	}
}
