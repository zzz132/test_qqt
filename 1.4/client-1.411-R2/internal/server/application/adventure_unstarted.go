package application

import (
	"context"
	"fmt"
)

// CancelUnstartedAdventureParticipants is only for a newly allocated game that
// its room actor has not started. Ordinary removal must retain held rewards.
func (service *PlayerService) CancelUnstartedAdventureParticipants(ctx context.Context, gameID uint32) error {
	if gameID == 0 {
		return fmt.Errorf("unstarted adventure cancellation requires a game identity")
	}
	held := false
	service.adventureDeferred.Range(func(key, _ any) bool {
		held = key.(adventureDeferredKey).gameID == gameID
		return !held
	})
	if held {
		return fmt.Errorf("adventure game %d has a captured departure reward", gameID)
	}
	repository, ok := service.repository.(interface {
		CancelUnstartedAdventureRewards(context.Context, string, uint32) error
	})
	if !ok {
		return fmt.Errorf("repository does not support unstarted adventure cancellation")
	}
	return repository.CancelUnstartedAdventureRewards(ctx, service.rewardRunNonce, gameID)
}
