package application

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestCollectionResetSerializesWithLastProfileWrite(t *testing.T) {
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	profile := game.DefaultPlayerProfile()
	profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(22, 1)}
	if err = store.Save(t.Context(), 1, profile); err != nil {
		t.Fatal(err)
	}
	service, err := NewPlayerService(store, nil)
	if err != nil {
		t.Fatal(err)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	writeDone := make(chan error, 1)
	go func() {
		writeDone <- service.UpdateStoredProfile(t.Context(), 1, func(profile *game.PlayerProfile) error {
			close(entered)
			<-release
			profile.GameInfo.Money = 777
			return nil
		})
	}()
	<-entered
	checked := make(chan struct{}, 1)
	resetDone := make(chan error, 1)
	go func() {
		resetDone <- service.ResetPlayerCollections(t.Context(), 1, persistence.CollectionResetAudit{Actor: "test", CodexScope: "all"}, func(uint32) bool { checked <- struct{}{}; return false })
	}()
	select {
	case <-checked:
		close(release)
		t.Fatal("presence checked before the last writer completed")
	case <-time.After(30 * time.Millisecond):
	}
	close(release)
	if err = <-writeDone; err != nil {
		t.Fatal(err)
	}
	if err = <-resetDone; err != nil {
		t.Fatal(err)
	}
	profile, err = store.Load(t.Context(), 1)
	if err != nil || profile.GameInfo.Money != 777 || len(profile.Inventory) != 0 {
		t.Fatalf("stale save overwrote clear: %+v %v", profile, err)
	}
}

type failingCollectionResetRepository struct{ *persistence.PlayerStore }

func (repository failingCollectionResetRepository) ResetPlayerCollections(context.Context, uint32, persistence.CollectionResetAudit) error {
	return errors.New("injected reset failure")
}

func TestCollectionResetOnlyDiscardsPetClocksOnCommit(t *testing.T) {
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err = store.Save(t.Context(), 1, game.DefaultPlayerProfile()); err != nil {
		t.Fatal(err)
	}
	service, err := NewPlayerService(failingCollectionResetRepository{store}, nil)
	if err != nil {
		t.Fatal(err)
	}
	service.petRounds.Store(uint32(1), petRound{petID: 123})
	service.petCare.Store(uint32(1), petCareClock{token: "old"})
	audit := persistence.CollectionResetAudit{Actor: "test", CodexScope: "all"}
	if err = service.ResetPlayerCollections(t.Context(), 1, audit, func(uint32) bool { return true }); !errors.Is(err, ErrCollectionResetOnline) {
		t.Fatalf("online guard: %v", err)
	}
	if err = service.ResetPlayerCollections(t.Context(), 1, audit, func(uint32) bool { return false }); err == nil {
		t.Fatal("failure ignored")
	}
	if _, ok := service.petRounds.Load(uint32(1)); !ok {
		t.Fatal("failed reset discarded pet round")
	}
	if _, ok := service.petCare.Load(uint32(1)); !ok {
		t.Fatal("failed reset discarded care clock")
	}
	service.repository = store
	if err = service.ResetPlayerCollections(t.Context(), 1, audit, func(uint32) bool { return false }); err != nil {
		t.Fatal(err)
	}
	if _, ok := service.petRounds.Load(uint32(1)); ok {
		t.Fatal("committed reset retained pet round")
	}
	if _, ok := service.petCare.Load(uint32(1)); ok {
		t.Fatal("committed reset retained care clock")
	}
}
