package application

import (
	"context"
	"fmt"
	"sort"

	"qqtang/internal/server/persistence"
)

type rewardRepository interface {
	GrantRewards(context.Context, persistence.RewardGrant) error
}

type allRewardRepository interface {
	ListRewardRecipients(context.Context) ([]uint32, error)
}

type rewardSnapshotRepository interface {
	GrantRewardsToSnapshot(context.Context, persistence.RewardGrant, []uint32) error
}

// GrantRewardsToAll includes offline accounts and returns only the snapshot
// actually committed, so profile reloads and the reported count stay exact.
func (service *PlayerService) GrantRewardsToAll(ctx context.Context, grant persistence.RewardGrant) ([]uint32, error) {
	if service == nil || service.repository == nil {
		return nil, fmt.Errorf("player service is unavailable")
	}
	if len(grant.UINs) != 0 {
		return nil, fmt.Errorf("全员发放不能指定部分用户：%w", persistence.ErrInvalidReward)
	}
	if err := grant.ValidateContents(); err != nil {
		return nil, err
	}
	repository, ok := service.repository.(allRewardRepository)
	if !ok {
		return nil, fmt.Errorf("all-account reward repository is unavailable")
	}
	uins, err := repository.ListRewardRecipients(ctx)
	if err != nil {
		return nil, err
	}
	if len(uins) == 0 {
		return nil, fmt.Errorf("没有可赠送的已注册账号：%w", persistence.ErrInvalidReward)
	}
	return service.GrantRewardsToSnapshot(ctx, grant, uins)
}

// GrantRewardsToSnapshot shares player locks and one transaction for the whole
// server-resolved batch, without the manual selection limit.
func (service *PlayerService) GrantRewardsToSnapshot(ctx context.Context, grant persistence.RewardGrant, recipients []uint32) ([]uint32, error) {
	if service == nil || service.repository == nil {
		return nil, fmt.Errorf("player service is unavailable")
	}
	if len(grant.UINs) != 0 {
		return nil, fmt.Errorf("全员发放不能指定部分用户：%w", persistence.ErrInvalidReward)
	}
	if err := grant.ValidateContents(); err != nil {
		return nil, err
	}
	repository, ok := service.repository.(rewardSnapshotRepository)
	if !ok {
		return nil, fmt.Errorf("reward snapshot repository is unavailable")
	}
	if len(recipients) == 0 {
		return nil, fmt.Errorf("没有可赠送的用户：%w", persistence.ErrInvalidReward)
	}
	uins := append([]uint32(nil), recipients...)
	sort.Slice(uins, func(i, j int) bool { return uins[i] < uins[j] })
	for index, uin := range uins {
		if uin == 0 || (index > 0 && uin == uins[index-1]) {
			return nil, fmt.Errorf("用户账号无效或重复：%w", persistence.ErrInvalidReward)
		}
	}
	for _, uin := range uins {
		unlock := service.lockPlayer(uin)
		defer unlock()
	}
	if err := repository.GrantRewardsToSnapshot(ctx, grant, uins); err != nil {
		return nil, err
	}
	return uins, nil
}

func (service *PlayerService) GrantRewards(ctx context.Context, grant persistence.RewardGrant) error {
	if service == nil || service.repository == nil {
		return fmt.Errorf("player service is unavailable")
	}
	if err := grant.Validate(); err != nil {
		return err
	}
	repository, ok := service.repository.(rewardRepository)
	if !ok {
		return fmt.Errorf("reward repository is unavailable")
	}
	// Share the settlement/purchase locks, in stable order for overlapping batches.
	uins := append([]uint32(nil), grant.UINs...)
	sort.Slice(uins, func(i, j int) bool { return uins[i] < uins[j] })
	for _, uin := range uins {
		unlock := service.lockPlayer(uin)
		defer unlock()
	}
	return repository.GrantRewards(ctx, grant)
}
