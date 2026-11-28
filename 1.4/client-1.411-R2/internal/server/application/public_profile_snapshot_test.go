package application

import (
	"context"
	"errors"
	"qqtang/internal/protocol/game"
	"sync"
	"testing"
)

type publicSnapshotRepository struct {
	PlayerRepository
	reads int
	err   error
}

func (r *publicSnapshotRepository) Load(context.Context, uint32) (game.PlayerProfile, error) {
	panic("full inventory load")
}
func (r *publicSnapshotRepository) LoadPublicProfile(context.Context, uint32) (game.PlayerProfile, error) {
	r.reads++
	return game.PlayerProfile{}, r.err
}
func TestPublicProfileSnapshotUsesNarrowReadAndPublishesUnderLock(t *testing.T) {
	service, _, _ := adventureRewardFixture(t, 1)
	repository := &publicSnapshotRepository{PlayerRepository: service.repository}
	service.repository = repository
	rejected := errors.New("rejected")
	err := service.ReadPublicProfileSnapshot(context.Background(), 1, func(game.PlayerProfile) error {
		value, _ := service.playerMu.Load(uint32(1))
		mutex := value.(*sync.Mutex)
		if mutex.TryLock() {
			mutex.Unlock()
			t.Fatal("publication outside lock")
		}
		return rejected
	})
	if !errors.Is(err, rejected) || repository.reads != 1 {
		t.Fatalf("reads=%d err=%v", repository.reads, err)
	}
	repository.err = errors.New("read failure")
	err = service.ReadPublicProfileSnapshot(context.Background(), 1, func(game.PlayerProfile) error { t.Fatal("published failed read"); return nil })
	if !errors.Is(err, repository.err) {
		t.Fatal(err)
	}
}
