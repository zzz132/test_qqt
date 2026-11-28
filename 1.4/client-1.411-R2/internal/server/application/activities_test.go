package application

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/game/activities"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

type activityLockRepository struct {
	*persistence.PlayerStore
	entered        chan struct{}
	cleanupEntered chan struct{}
}

func (r *activityLockRepository) ApplyActivityAction(ctx context.Context, uin uint32, req activities.Request, at time.Time) (activities.Result, error) {
	r.entered <- struct{}{}
	return r.PlayerStore.ApplyActivityAction(ctx, uin, req, at)
}
func (r *activityLockRepository) CleanupExpiredActivitiesForAccounts(ctx context.Context, at time.Time, uins []uint32) (activities.CleanupResult, error) {
	r.cleanupEntered <- struct{}{}
	return r.PlayerStore.CleanupExpiredActivitiesForAccounts(ctx, at, uins)
}
func TestActivityServiceSharesExistingPlayerLockAndProjection(t *testing.T) {
	ctx := context.Background()
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	seed := game.DefaultPlayerProfile()
	seed.Inventory = nil
	seed.GameInfo.Money = 10000
	if _, err = store.LoadOrCreate(ctx, 101, seed); err != nil {
		t.Fatal(err)
	}
	repo := &activityLockRepository{PlayerStore: store, entered: make(chan struct{}, 1), cleanupEntered: make(chan struct{}, 1)}
	service, err := NewPlayerService(repo, nil)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := store.GetActivityConfig(ctx, activities.HalloweenID)
	if err != nil {
		t.Fatal(err)
	}
	at := cfg.StartsAt.Add(12 * time.Hour)
	entered := make(chan struct{})
	release := make(chan struct{})
	projectionDone := make(chan error, 1)
	go func() {
		projectionDone <- service.WithActivityProjection(ctx, 101, func(profile game.PlayerProfile) { close(entered); <-release })
	}()
	<-entered
	actionDone := make(chan error, 1)
	go func() {
		_, _, err := service.ApplyActivityAction(ctx, 101, activities.Request{ActivityID: activities.HalloweenID, RequestID: "buy", Action: "buy", Quantity: 1}, at)
		actionDone <- err
	}()
	select {
	case <-repo.entered:
		t.Fatal("action bypassed account projection lock")
	case <-time.After(30 * time.Millisecond):
	}
	close(release)
	if err = <-projectionDone; err != nil {
		t.Fatal(err)
	}
	if err = <-actionDone; err != nil {
		t.Fatal(err)
	}
	<-repo.entered
	if err = service.WithActivityProjection(ctx, 101, func(profile game.PlayerProfile) {
		if profile.GameInfo.Money != 5000 {
			t.Errorf("stale balance %d", profile.GameInfo.Money)
		}
		found := false
		for _, i := range profile.Inventory {
			if i.ItemID == activities.CandyID && i.NumOfItem == 1 {
				found = true
			}
		}
		if !found {
			t.Error("stale inventory")
		}
	}); err != nil {
		t.Fatal(err)
	}
	// Cleanup uses exactly the same account lock as regular use cases.
	unlock := service.lockPlayer(101)
	cleanupDone := make(chan error, 1)
	go func() {
		_, err := service.CleanupExpiredActivities(ctx, cfg.CleanupAt)
		cleanupDone <- err
	}()
	select {
	case <-repo.cleanupEntered:
		t.Fatal("cleanup bypassed account lock")
	case <-time.After(30 * time.Millisecond):
	}
	unlock()
	if err = <-cleanupDone; err != nil {
		t.Fatal(err)
	}
}
