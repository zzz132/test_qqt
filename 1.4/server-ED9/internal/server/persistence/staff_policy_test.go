package persistence

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
)

func staffStore(t *testing.T) (*PlayerStore, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "staff.sqlite")
	store, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	return store, path
}

func staffSeed(t *testing.T, store *PlayerStore, uin uint32, roles game.PlayerIdentity) game.PlayerProfile {
	t.Helper()
	p := game.DefaultPlayerProfile()
	p.Identity = game.IdentityWithStaffPerks(uint32(roles))
	p.GameInfo.Money = 10
	p.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(22, 3)}
	if err := store.Save(t.Context(), uin, p); err != nil {
		t.Fatal(err)
	}
	p, err := store.Load(t.Context(), uin)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestStaffSalaryDailyIdempotenceRestartAndPromotion(t *testing.T) {
	store, path := staffStore(t)
	staffSeed(t, store, 1, game.IdentityPatrol)
	at := time.Now()
	for i := 0; i < 3; i++ {
		if _, err := store.ReconcileStaffPolicyAccount(t.Context(), 1, at); err != nil {
			t.Fatal(err)
		}
	}
	p, _ := store.Load(t.Context(), 1)
	if p.GameInfo.Money != 20010 || p.StaffSalaryTotal != 20000 {
		t.Fatalf("duplicate salary %+v", p.GameInfo)
	}
	if err := store.SetIdentities(t.Context(), IdentityBatch{UINs: []uint32{1}, Identity: game.IdentityWithStaffPerks(uint32(game.IdentityStreamer | game.IdentityPatrol))}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ReconcileStaffPolicyAccount(t.Context(), 1, at); err != nil {
		t.Fatal(err)
	}
	p, _ = store.Load(t.Context(), 1)
	if p.GameInfo.Money != 45010 {
		t.Fatalf("promotion must top up only 25000: %d", p.GameInfo.Money)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if changed, err := reopened.ReconcileStaffPolicyAccount(t.Context(), 1, at); err != nil || changed {
		t.Fatalf("restart paid twice %v %v", changed, err)
	}
	if _, err := reopened.ReconcileStaffPolicyAccount(t.Context(), 1, at.AddDate(0, 0, 1)); err != nil {
		t.Fatal(err)
	}
	p, _ = reopened.Load(t.Context(), 1)
	if p.GameInfo.Money != 90010 {
		t.Fatalf("next day salary %d", p.GameInfo.Money)
	}
}

func TestStaffCaptainTransferSingletonAndStaleProfile(t *testing.T) {
	store, _ := staffStore(t)
	staffSeed(t, store, 1, 0)
	staffSeed(t, store, 2, 0)
	captain := game.IdentityWithStaffPerks(uint32(game.IdentityAntiCheatCaptain))
	grant := func(uin uint32) {
		t.Helper()
		if err := store.SetIdentities(t.Context(), IdentityBatch{UINs: []uint32{uin}, Identity: captain}); err != nil {
			t.Fatal(err)
		}
	}
	grant(1)
	stale, _ := store.Load(t.Context(), 1)
	if authority, err := store.Authority(t.Context(), 1); err != nil || !authority.CanPatrol() {
		t.Fatalf("captain lacks patrol authority %v %v", authority, err)
	}
	if _, err := store.ReconcileStaffPolicyAccount(t.Context(), 1, time.Now()); err != nil {
		t.Fatal(err)
	}
	grant(2)
	stale.GameInfo.Point += 3
	if err := store.Save(t.Context(), 1, stale); err != nil {
		t.Fatal(err)
	}
	old, _ := store.Load(t.Context(), 1)
	current, _ := store.Load(t.Context(), 2)
	if old.Identity != game.IdentityWithStaffPerks(uint32(game.IdentityPatrol)) || current.Identity != captain || old.GameInfo.Money != 50010 {
		t.Fatalf("transfer or stale cache restored: %d %d %d", old.Identity, current.Identity, old.GameInfo.Money)
	}
	if got, err := store.EffectiveIdentity(t.Context(), 1, captain, time.Now()); err != nil || got != old.Identity {
		t.Fatalf("stale effective authority %d %v", got, err)
	}
	if err := store.SetIdentities(t.Context(), IdentityBatch{UINs: []uint32{1, 2}, Identity: captain}); err == nil {
		t.Fatal("multiple captains batch accepted")
	}
	if _, err := store.db.Exec(`UPDATE player_staff_roles SET identity=? WHERE uin=1`, captain); err == nil {
		t.Fatal("database singleton can be bypassed")
	}
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for _, uin := range []uint32{1, 2} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- store.SetIdentities(context.Background(), IdentityBatch{UINs: []uint32{uin}, Identity: captain})
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	var count int
	if err := store.db.QueryRow(`SELECT count(*) FROM player_staff_roles WHERE (identity & ?)<>0`, uint32(game.IdentityAntiCheatCaptain)).Scan(&count); err != nil || count != 1 {
		t.Fatalf("concurrent singleton %d %v", count, err)
	}
}

func TestStaffMonthlyResetBeijingKeepsIndependentPatrol(t *testing.T) {
	store, _ := staffStore(t)
	for uin, role := range map[uint32]game.PlayerIdentity{1: game.IdentityStreamer, 2: game.IdentityStreamer | game.IdentityPatrol, 3: game.IdentityNetAdmin} {
		staffSeed(t, store, uin, role)
	}
	if _, err := store.db.Exec(`UPDATE player_staff_roles SET streamer_month='2026-10' WHERE (identity & ?)<>0`, uint32(game.IdentityStreamer)); err != nil {
		t.Fatal(err)
	}
	before := time.Date(2026, 10, 31, 15, 59, 59, 0, time.UTC)
	after := before.Add(time.Second)
	for _, uin := range []uint32{1, 2, 3} {
		if _, err := store.ReconcileStaffPolicyAccount(t.Context(), uin, before); err != nil {
			t.Fatal(err)
		}
	}
	stale, _ := store.Load(t.Context(), 2)
	for _, uin := range []uint32{1, 2, 3} {
		if _, err := store.ReconcileStaffPolicyAccount(t.Context(), uin, after); err != nil {
			t.Fatal(err)
		}
	}
	one, _ := store.Load(t.Context(), 1)
	two, _ := store.Load(t.Context(), 2)
	admin, _ := store.Load(t.Context(), 3)
	if one.Identity != uint32(game.IdentityPurpleDiamond) || one.GameInfo.Money != 25010 {
		t.Fatalf("streamer reset: %d %d", one.Identity, one.GameInfo.Money)
	}
	if two.Identity != game.IdentityWithStaffPerks(uint32(game.IdentityPatrol)) || two.GameInfo.Money != 65010 {
		t.Fatalf("independent patrol removed or incorrect new-day pay: %d %d", two.Identity, two.GameInfo.Money)
	}
	if admin.Identity != game.IdentityWithStaffPerks(uint32(game.IdentityNetAdmin)) {
		t.Fatal("unrelated role reset")
	}
	if err := store.Save(t.Context(), 2, stale); err != nil {
		t.Fatal(err)
	}
	two, _ = store.Load(t.Context(), 2)
	if two.Identity&uint32(game.IdentityStreamer) != 0 || two.GameInfo.Money != 65010 {
		t.Fatal("old session restored streamer or lost salary")
	}
	// Restart/catch-up later in the month removes only expired terms.
	if _, err := store.db.Exec(`UPDATE player_staff_roles SET identity=?,streamer_month='2026-11' WHERE uin=1`, game.IdentityWithStaffPerks(uint32(game.IdentityStreamer))); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ReconcileStaffPolicyAccount(t.Context(), 1, after.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	one, _ = store.Load(t.Context(), 1)
	if one.Identity&uint32(game.IdentityStreamer) == 0 {
		t.Fatal("fresh month grant expired immediately")
	}
}

func TestStaffSalaryRollbackWalletCeilingAndInventoryPreserved(t *testing.T) {
	store, _ := staffStore(t)
	seed := staffSeed(t, store, 1, game.IdentityStreamer|game.IdentityPatrol)
	at := time.Now()
	if _, err := store.db.Exec(`CREATE TRIGGER reject_staff_write BEFORE UPDATE ON local_players BEGIN SELECT RAISE(ABORT,'injected staff write failure'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ReconcileStaffPolicyAccount(t.Context(), 1, at); err == nil {
		t.Fatal("expected transaction failure")
	}
	var paid int
	if err := store.db.QueryRow(`SELECT count(*) FROM player_staff_salary_days WHERE uin=1`).Scan(&paid); err != nil || paid != 0 {
		t.Fatal("failed payment consumed daily entitlement")
	}
	if _, err := store.db.Exec(`DROP TRIGGER reject_staff_write`); err != nil {
		t.Fatal(err)
	}
	seed.GameInfo.Money = game.MaxGameMoney - 5
	if err := store.Save(t.Context(), 1, seed); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ReconcileStaffPolicyAccount(t.Context(), 1, at); err != nil {
		t.Fatal(err)
	}
	p, _ := store.Load(t.Context(), 1)
	if p.GameInfo.Money != game.MaxGameMoney || p.StaffSalaryTotal != 5 || len(p.Inventory) != 1 || p.Inventory[0].ItemID != 22 {
		t.Fatal("wallet ceiling/inventory corrupted")
	}
	p.GameInfo.Money -= 100
	if err := store.Save(t.Context(), 1, p); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ReconcileStaffPolicyAccount(t.Context(), 1, at); err != nil {
		t.Fatal(err)
	}
	p, _ = store.Load(t.Context(), 1)
	if p.GameInfo.Money != game.MaxGameMoney || p.StaffSalaryTotal != 105 {
		t.Fatal("remaining salary not retried within daily budget")
	}
}

func TestStaffExplicitProfileEditTransfersCaptainAtomically(t *testing.T) {
	store, _ := staffStore(t)
	staffSeed(t, store, 1, game.IdentityAntiCheatCaptain)
	p := staffSeed(t, store, 2, 0)
	p.Identity = uint32(game.IdentityAntiCheatCaptain)
	p.Nickname = "Captain"
	if err := store.SaveWithManagedIdentity(t.Context(), 2, p); err != nil {
		t.Fatal(err)
	}
	one, _ := store.Load(t.Context(), 1)
	two, _ := store.Load(t.Context(), 2)
	if one.Identity&uint32(game.IdentityAntiCheatCaptain) != 0 || two.Identity&uint32(game.IdentityAntiCheatCaptain) == 0 || two.Nickname != "Captain" || len(two.Inventory) != 1 {
		t.Fatal("single-profile editor bypassed transfer or changed inventory")
	}
}

func TestStaffFreshSaveRevokesPermissionButOlderCacheCannotRestore(t *testing.T) {
	store, _ := staffStore(t)
	old := staffSeed(t, store, 1, game.IdentityAntiCheatCaptain)
	current, err := store.Load(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	current.Identity = 0
	if err := store.Save(t.Context(), 1, current); err != nil {
		t.Fatal(err)
	}
	if err := store.Save(t.Context(), 1, old); err != nil {
		t.Fatal(err)
	}
	got, err := store.Load(t.Context(), 1)
	if err != nil || got.Identity != 0 || got.StaffRoleRevision <= old.StaffRoleRevision {
		t.Fatalf("trusted revocation or stale-cache protection failed: %+v %v", got, err)
	}
}
