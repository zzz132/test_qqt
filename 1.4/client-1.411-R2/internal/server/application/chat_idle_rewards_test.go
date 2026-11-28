package application

import (
	"context"
	"fmt"
	"testing"

	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

type chatBalanceOnlyRepository struct {
	*persistence.PlayerStore
	awards int
	loads  int
	fail   bool
}

func (repository *chatBalanceOnlyRepository) Load(ctx context.Context, uin uint32) (game.PlayerProfile, error) {
	repository.loads++
	return repository.PlayerStore.Load(ctx, uin)
}

func (repository *chatBalanceOnlyRepository) Save(context.Context, uint32, game.PlayerProfile) error {
	return fmt.Errorf("full profile save is forbidden for this reward")
}

func (repository *chatBalanceOnlyRepository) SaveProfilesWithPetGrowth(context.Context, map[uint32]game.PlayerProfile, map[uint32]persistence.PetGrowth, ...map[uint32]persistence.BaseRankingChange) error {
	return fmt.Errorf("full inventory save is forbidden for this reward")
}

func (repository *chatBalanceOnlyRepository) ApplyChatIdleReward(ctx context.Context, uin, points, courage uint32, base ...persistence.BaseRankingChange) error {
	repository.awards++
	if repository.fail {
		return fmt.Errorf("injected chat reward failure")
	}
	return repository.PlayerStore.ApplyChatIdleReward(ctx, uin, points, courage, base...)
}

func TestChatIdleRewardServiceUsesNarrowStoreAndReturnsCommittedProfile(t *testing.T) {
	service, store, _ := adventureRewardFixture(t, 1)
	repository := &chatBalanceOnlyRepository{PlayerStore: store}
	service.repository = repository
	for _, ranked := range []bool{false, true} {
		var base []persistence.BaseRankingChange
		if ranked {
			base = []persistence.BaseRankingChange{{Points: 3, Courage: 3}}
		}
		profile, err := service.GrantChatIdleReward(t.Context(), 1, 30, 60, base...)
		if err != nil {
			t.Fatal(err)
		}
		persisted, err := store.Load(t.Context(), 1)
		if err != nil || profile.GameInfo != persisted.GameInfo {
			t.Fatalf("session received uncommitted reward: %+v %+v %v", profile.GameInfo, persisted.GameInfo, err)
		}
	}
	if repository.awards != 2 {
		t.Fatalf("narrow reward method called %d times", repository.awards)
	}
	if repository.loads != 2 {
		t.Fatalf("chat rewards loaded the full profile %d times, want one committed reload per award", repository.loads)
	}
	before, err := store.Load(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	repository.fail = true
	profile, err := service.GrantChatIdleReward(t.Context(), 1, 30, 60)
	if err == nil || profile.GameInfo.Point != 0 {
		t.Fatalf("failed reward returned a usable session profile: %+v %v", profile.GameInfo, err)
	}
	if repository.loads != 2 {
		t.Fatal("failed narrow reward unnecessarily read the full inventory")
	}
	after, err := store.Load(t.Context(), 1)
	if err != nil || after.GameInfo != before.GameInfo {
		t.Fatalf("failed service reward changed persisted balance: %+v %v", after.GameInfo, err)
	}
}
