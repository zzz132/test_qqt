package persistence

import (
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
)

func TestQQT1AdventureGuardAtomicBanStaleSaveAndGMUnban(t *testing.T) {
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "synthetic.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	for _, uin := range []uint32{1, 2} {
		if err = store.Save(t.Context(), uin, game.DefaultPlayerProfile()); err != nil {
			t.Fatal(err)
		}
	}
	stale, err := store.Load(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	applied, err := store.ApplyAdventureGuardBan(t.Context(), "synthetic-stage-action-0001", 7, []uint32{1, 2}, "合成关卡规则")
	if err != nil || !applied {
		t.Fatal(applied, err)
	}
	stale.GameInfo.Money = 1234
	if err = store.Save(t.Context(), 1, stale); err != nil {
		t.Fatal(err)
	}
	banned, err := store.Load(t.Context(), 1)
	if err != nil || !banned.BanPermanent() || banned.GameInfo.Money != 1234 {
		t.Fatal(banned, err)
	}
	if err = store.OverrideAdventureGuardBan(t.Context(), 1, 0, ""); err != nil {
		t.Fatal(err)
	}
	if err = store.Save(t.Context(), 1, banned); err != nil {
		t.Fatal(err)
	}
	cleared, err := store.Load(t.Context(), 1)
	if err != nil || cleared.BanActive(time.Now()) {
		t.Fatal("late banned snapshot revived ban", err)
	}
	applied, err = store.ApplyAdventureGuardBan(t.Context(), "synthetic-stage-action-0001", 7, []uint32{1, 2}, "重复事件")
	if err != nil || applied {
		t.Fatal("old action reapplied", applied, err)
	}
	cleared, _ = store.Load(t.Context(), 1)
	if cleared.BanActive(time.Now()) {
		t.Fatal("duplicate overrode GM")
	}
	other, _ := store.Load(t.Context(), 2)
	if !other.BanPermanent() {
		t.Fatal("other target incorrectly cleared")
	}
}

func TestQQT1AdventureGuardMissingTargetRollsBack(t *testing.T) {
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "synthetic.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err = store.Save(t.Context(), 1, game.DefaultPlayerProfile()); err != nil {
		t.Fatal(err)
	}
	if _, err = store.ApplyAdventureGuardBan(t.Context(), "synthetic-missing-target", 7, []uint32{1, 999}, "合成规则"); err == nil {
		t.Fatal("missing target accepted")
	}
	profile, err := store.Load(t.Context(), 1)
	if err != nil || profile.BanActive(time.Now()) {
		t.Fatal("partial ban escaped rollback", err)
	}
	var count int
	if err = store.db.QueryRow(`SELECT count(*) FROM adventure_guard_actions`).Scan(&count); err != nil || count != 0 {
		t.Fatal(count, err)
	}
}
