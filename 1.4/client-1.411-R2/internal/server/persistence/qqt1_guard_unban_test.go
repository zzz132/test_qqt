package persistence

import (
	"path/filepath"
	"qqtang/internal/protocol/game"
	"testing"
	"time"
)

func TestQQT1AdventureGuardLateBannedSnapshotCannotUndoGMUnban(t *testing.T) {
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "synthetic.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err = store.Save(t.Context(), 1, game.DefaultPlayerProfile()); err != nil {
		t.Fatal(err)
	}
	if _, err = store.ApplyAdventureGuardBan(t.Context(), "late-snapshot-unban-test", 7, []uint32{1}, "合成规则"); err != nil {
		t.Fatal(err)
	}
	old, err := store.Load(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if err = store.OverrideAdventureGuardBan(t.Context(), 1, 0, ""); err != nil {
		t.Fatal(err)
	}
	if err = store.Save(t.Context(), 1, old); err != nil {
		t.Fatal(err)
	}
	current, err := store.Load(t.Context(), 1)
	if err != nil || current.BanActive(time.Now()) {
		t.Fatal("late snapshot revived permanent guard ban", err)
	}
}
