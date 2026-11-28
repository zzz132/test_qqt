package persistence

import (
	"testing"
	"time"

	"qqtang/internal/protocol/game"
)

// A captain granted on a Beijing Monday keeps that whole week and is demoted to
// patrol only at the following Monday 00:00. The same reconciliation then pays
// the surviving titles' daily salary, and an older cached profile cannot
// restore the ended appointment.
func TestCaptainWeeklyTermEndsOnBeijingMondayWithPatrolPay(t *testing.T) {
	store, _ := staffStore(t)
	staffSeed(t, store, 1, game.IdentityAntiCheatCaptain|game.IdentityStreamer)
	monday := time.Date(2026, 11, 16, 0, 0, 0, 0, staffCalendar)
	if _, err := store.db.Exec(`UPDATE player_staff_roles SET streamer_month='2026-11',captain_week=? WHERE uin=1`, staffWeekKey(monday)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ReconcileStaffPolicyAccount(t.Context(), 1, monday.Add(30*time.Second)); err != nil {
		t.Fatal(err)
	}
	kept, _ := store.Load(t.Context(), 1)
	if kept.Identity&uint32(game.IdentityAntiCheatCaptain) == 0 || kept.GameInfo.Money != 50010 {
		t.Fatalf("captain lost before Monday or salary wrong: %d %d", kept.Identity, kept.GameInfo.Money)
	}
	stale := kept
	if _, err := store.ReconcileStaffPolicyAccount(t.Context(), 1, monday.AddDate(0, 0, 7)); err != nil {
		t.Fatal(err)
	}
	expired, _ := store.Load(t.Context(), 1)
	want := game.IdentityWithStaffPerks(uint32(game.IdentityPatrol | game.IdentityStreamer))
	if expired.Identity != want || expired.GameInfo.Money != 95010 {
		t.Fatalf("expiry = %d money %d, want patrol+streamer %d and 45000 patrol+streamer pay", expired.Identity, expired.GameInfo.Money, want)
	}
	if err := store.Save(t.Context(), 1, stale); err != nil {
		t.Fatal(err)
	}
	restored, _ := store.Load(t.Context(), 1)
	if restored.Identity&uint32(game.IdentityAntiCheatCaptain) != 0 || restored.GameInfo.Money != 95010 {
		t.Fatalf("stale session restored the ended term: %d %d", restored.Identity, restored.GameInfo.Money)
	}
}

// Re-appointing on the expiry Monday starts a new full week instead of being
// swept by the previous week's marker. Restarting and replaying the same
// reconciliation changes neither the term nor the salary.
func TestCaptainMondayRegrantAndRestartAreIdempotent(t *testing.T) {
	store, path := staffStore(t)
	staffSeed(t, store, 1, game.IdentityPatrol)
	monday := time.Date(2026, 11, 23, 0, 0, 0, 0, staffCalendar)
	if err := store.SetIdentities(t.Context(), IdentityBatch{UINs: []uint32{1}, Identity: game.IdentityWithStaffPerks(uint32(game.IdentityAntiCheatCaptain))}); err != nil {
		t.Fatal(err)
	}
	var week string
	if err := store.db.QueryRow(`SELECT captain_week FROM player_staff_roles WHERE uin=1`).Scan(&week); err != nil || week != staffWeekKey(time.Now()) {
		t.Fatalf("grant week %q err %v", week, err)
	}
	if _, err := store.db.Exec(`UPDATE player_staff_roles SET captain_week=? WHERE uin=1`, staffWeekKey(monday)); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if _, err := store.ReconcileStaffPolicyAccount(t.Context(), 1, monday.Add(time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	granted, _ := store.Load(t.Context(), 1)
	if granted.Identity&uint32(game.IdentityAntiCheatCaptain) == 0 || granted.GameInfo.Money != 50010 {
		t.Fatalf("Monday grant expired immediately or paid twice: %d %d", granted.Identity, granted.GameInfo.Money)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if changed, err := reopened.ReconcileStaffPolicyAccount(t.Context(), 1, monday.Add(2*time.Minute)); err != nil || changed {
		t.Fatalf("restart replayed the term: %v %v", changed, err)
	}
	if _, err := reopened.ReconcileStaffPolicyAccount(t.Context(), 1, monday.AddDate(0, 0, 7)); err != nil {
		t.Fatal(err)
	}
	ended, _ := reopened.Load(t.Context(), 1)
	if ended.Identity != game.IdentityWithStaffPerks(uint32(game.IdentityPatrol)) || ended.GameInfo.Money != 70010 {
		t.Fatalf("next Monday = %d money %d, want patrol and 20000 pay", ended.Identity, ended.GameInfo.Money)
	}
}

// Rows created before this column existed start a term in the deployment week
// on the next open, so an upgrade does not demote the current captain at once.
func TestCaptainLegacyRowMigratesToDeploymentWeek(t *testing.T) {
	store, path := staffStore(t)
	staffSeed(t, store, 1, game.IdentityAntiCheatCaptain)
	if _, err := store.db.Exec(`UPDATE player_staff_roles SET captain_week='' WHERE uin=1`); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	var week string
	if err := reopened.db.QueryRow(`SELECT captain_week FROM player_staff_roles WHERE uin=1`).Scan(&week); err != nil || week == "" {
		t.Fatalf("legacy captain not stamped: %q %v", week, err)
	}
	start, err := time.ParseInLocation("2006-01-02", week, staffCalendar)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reopened.ReconcileStaffPolicyAccount(t.Context(), 1, start.Add(6*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	mid, _ := reopened.Load(t.Context(), 1)
	if mid.Identity&uint32(game.IdentityAntiCheatCaptain) == 0 {
		t.Fatal("migrated term ended before the following Monday")
	}
	if _, err := reopened.ReconcileStaffPolicyAccount(t.Context(), 1, start.AddDate(0, 0, 7)); err != nil {
		t.Fatal(err)
	}
	ended, _ := reopened.Load(t.Context(), 1)
	if ended.Identity&uint32(game.IdentityAntiCheatCaptain) != 0 || ended.Identity&uint32(game.IdentityPatrol) == 0 || ended.GameInfo.Money != 70010 {
		t.Fatalf("migrated captain not demoted with patrol pay: %d %d", ended.Identity, ended.GameInfo.Money)
	}
}
