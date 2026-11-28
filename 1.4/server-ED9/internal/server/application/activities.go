package application

import (
	"context"
	"fmt"
	"sort"
	"time"

	"qqtang/internal/game/activities"
	"qqtang/internal/protocol/game"
)

type activityRepository interface {
	ListActivityConfigs(context.Context) ([]activities.Config, error)
	GetActivityConfig(context.Context, string) (activities.Config, error)
	SaveActivityConfig(context.Context, activities.Config, string) (activities.Config, error)
	ListActivityConfigHistory(context.Context, string) ([]activities.ConfigHistory, error)
	ListActivityTransactions(context.Context, uint32, string, int) ([]activities.Transaction, error)
	ActivityState(context.Context, uint32, string, time.Time) (activities.State, error)
	ApplyActivityAction(context.Context, uint32, activities.Request, time.Time) (activities.Result, error)
	PickupActivityItem(context.Context, uint32, activities.Request, time.Time) (activities.Result, error)
	CleanupExpiredActivitiesForAccounts(context.Context, time.Time, []uint32) (activities.CleanupResult, error)
	ActivityCleanupAccounts(context.Context, time.Time) ([]uint32, error)
}

func (service *PlayerService) activityRepository() (activityRepository, error) {
	if service == nil || service.repository == nil {
		return nil, fmt.Errorf("活动服务不可用")
	}
	repo, ok := service.repository.(activityRepository)
	if !ok {
		return nil, fmt.Errorf("活动存储不可用")
	}
	return repo, nil
}
func (service *PlayerService) ListActivityConfigs(ctx context.Context) ([]activities.Config, error) {
	repo, err := service.activityRepository()
	if err != nil {
		return nil, err
	}
	return repo.ListActivityConfigs(ctx)
}
func (service *PlayerService) GetActivityConfig(ctx context.Context, id string) (activities.Config, error) {
	repo, err := service.activityRepository()
	if err != nil {
		return activities.Config{}, err
	}
	return repo.GetActivityConfig(ctx, id)
}
func (service *PlayerService) SaveActivityConfig(ctx context.Context, cfg activities.Config, actor string) (activities.Config, error) {
	repo, err := service.activityRepository()
	if err != nil {
		return activities.Config{}, err
	}
	return repo.SaveActivityConfig(ctx, cfg, actor)
}
func (service *PlayerService) ListActivityConfigHistory(ctx context.Context, id string) ([]activities.ConfigHistory, error) {
	repo, err := service.activityRepository()
	if err != nil {
		return nil, err
	}
	return repo.ListActivityConfigHistory(ctx, id)
}
func (service *PlayerService) ListActivityTransactions(ctx context.Context, uin uint32, id string, limit int) ([]activities.Transaction, error) {
	repo, err := service.activityRepository()
	if err != nil {
		return nil, err
	}
	return repo.ListActivityTransactions(ctx, uin, id, limit)
}
func (service *PlayerService) ActivityState(ctx context.Context, uin uint32, id string, at time.Time) (activities.State, error) {
	repo, err := service.activityRepository()
	if err != nil {
		return activities.State{}, err
	}
	unlock := service.lockPlayer(uin)
	defer unlock()
	return repo.ActivityState(ctx, uin, id, at)
}
func (service *PlayerService) ApplyActivityAction(ctx context.Context, uin uint32, req activities.Request, at time.Time) (activities.Result, game.PlayerProfile, error) {
	return service.applyActivityAction(ctx, uin, req, at, false)
}
func (service *PlayerService) PickupActivityItem(ctx context.Context, uin uint32, req activities.Request, at time.Time) (activities.Result, game.PlayerProfile, error) {
	return service.applyActivityAction(ctx, uin, req, at, true)
}
func (service *PlayerService) applyActivityAction(ctx context.Context, uin uint32, req activities.Request, at time.Time, pickup bool) (activities.Result, game.PlayerProfile, error) {
	repo, err := service.activityRepository()
	if err != nil {
		return activities.Result{}, game.PlayerProfile{}, err
	}
	unlock := service.lockPlayer(uin)
	defer unlock()
	var result activities.Result
	if pickup {
		result, err = repo.PickupActivityItem(ctx, uin, req, at)
	} else {
		result, err = repo.ApplyActivityAction(ctx, uin, req, at)
	}
	if err != nil {
		return result, game.PlayerProfile{}, err
	}
	profile, err := service.loadLocked(ctx, uin)
	return result, profile, err
}

// WithActivityProjection keeps the current durable inventory/money snapshot and
// the enqueue of its notification inside the ordinary account mutation lock.
// The callback must only enqueue; it must not wait or call PlayerService again.
func (service *PlayerService) WithActivityProjection(ctx context.Context, uin uint32, enqueue func(game.PlayerProfile)) error {
	if enqueue == nil || uin == 0 {
		return activities.ErrInvalid
	}
	if _, err := service.activityRepository(); err != nil {
		return err
	}
	unlock := service.lockPlayer(uin)
	defer unlock()
	profile, err := service.loadLocked(ctx, uin)
	if err != nil {
		return err
	}
	enqueue(profile)
	return nil
}
func (service *PlayerService) CleanupExpiredActivities(ctx context.Context, at time.Time) (activities.CleanupResult, error) {
	repo, err := service.activityRepository()
	if err != nil {
		return activities.CleanupResult{}, err
	}
	uins, err := repo.ActivityCleanupAccounts(ctx, at)
	if err != nil {
		return activities.CleanupResult{}, err
	}
	if len(uins) == 0 {
		return activities.CleanupResult{Accounts: []uint32{}, ItemIDs: []uint16{}}, nil
	}
	sort.Slice(uins, func(i, j int) bool { return uins[i] < uins[j] })
	// Use the same sorted lock order as all-account GM grants and settlement.
	for _, uin := range uins {
		unlock := service.lockPlayer(uin)
		defer unlock()
	}
	return repo.CleanupExpiredActivitiesForAccounts(ctx, at, uins)
}
