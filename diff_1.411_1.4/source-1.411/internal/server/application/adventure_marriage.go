package application

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"qqtang/internal/server/persistence"
)

type adventureMarriageRepository interface {
	PendingAdventureMarriageRewards(context.Context, time.Time, int) ([]persistence.AdventureMarriageReward, error)
	ApplyAdventureMarriageReward(context.Context, persistence.AdventureMarriageReward, time.Time) (bool, error)
	RetryAdventureMarriageReward(context.Context, persistence.AdventureMarriageReward, time.Time, error) error
	DeferAdventureMarriageReward(context.Context, persistence.AdventureMarriageReward, time.Time, error) error
}

// ErrAdventureMarriagePlayerBusy is a scheduling deferral, not a failed award.
var ErrAdventureMarriagePlayerBusy = errors.New("adventure marriage player is busy")

// Delivery is deliberately separate from room settlement. Failed intimacy
// writes cannot keep an already-finalized room in its settling state.
func (service *PlayerService) ProcessAdventureMarriageRewards(ctx context.Context, at time.Time, limit int) (int, error) {
	return service.processAdventureMarriageRewards(ctx, at, at, limit)
}

// DrainAdventureMarriageRewards is shutdown-only: call after all producers and
// workers have stopped. It bypasses backoff, using real time for level prizes.
// Busy accounts and full backpacks are deferred beyond this drain window; the
// next server startup must call RecoverAdventureMarriageRewards to requeue them.
func (service *PlayerService) DrainAdventureMarriageRewards(ctx context.Context, limit int) (int, error) {
	at := time.Now()
	return service.processAdventureMarriageRewards(ctx, at.Add(24*time.Hour), at, limit)
}

func (service *PlayerService) processAdventureMarriageRewards(ctx context.Context, readyAt, at time.Time, limit int) (int, error) {
	repository, ok := service.repository.(adventureMarriageRepository)
	if !ok {
		return 0, fmt.Errorf("repository does not support adventure marriage rewards")
	}
	jobs, err := repository.PendingAdventureMarriageRewards(ctx, readyAt, limit)
	if err != nil {
		return 0, err
	}
	var failures error
	processed := 0
	for _, job := range jobs {
		err := service.applyAdventureMarriageReward(ctx, repository, job, at)
		if err != nil {
			failures = errors.Join(failures, fmt.Errorf("adventure marriage %s/%d/%d: %w", job.RunNonce, job.GameID, job.MarriageID, err))
			var retryErr error
			if errors.Is(err, ErrAdventureMarriagePlayerBusy) || errors.Is(err, persistence.ErrInventoryKindLimitReached) {
				// Account contention and a full backpack are scheduling deferrals,
				// not failed awards. Preserve the pending award until space is freed.
				deferUntil := readyAt.Add(time.Second)
				if readyAt.After(at) || errors.Is(err, persistence.ErrInventoryKindLimitReached) {
					deferUntil = readyAt.Add(time.Minute)
				}
				retryErr = repository.DeferAdventureMarriageReward(ctx, job, deferUntil, err)
			} else {
				retryErr = repository.RetryAdventureMarriageReward(ctx, job, at, err)
			}
			if retryErr != nil {
				return processed, errors.Join(failures, retryErr)
			}
		}
		processed++
	}
	return processed, failures
}

func (service *PlayerService) applyAdventureMarriageReward(ctx context.Context, repository adventureMarriageRepository, job persistence.AdventureMarriageReward, at time.Time) error {
	// Snapshots are canonical UIN order, matching ordinary multi-player saves.
	for _, uin := range []uint32{job.UIN, job.SpouseUIN} {
		unlock, err := service.lockAdventureMarriagePlayer(ctx, uin)
		if err != nil {
			return err
		}
		defer unlock()
	}
	_, err := repository.ApplyAdventureMarriageReward(ctx, job, at)
	return err
}

// Never wait on one account in the shared delivery pass. The first spouse's
// lock is released by the caller if the second spouse is currently busy.
func (service *PlayerService) lockAdventureMarriagePlayer(ctx context.Context, uin uint32) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	value, _ := service.playerMu.LoadOrStore(uin, &sync.Mutex{})
	mutex := value.(*sync.Mutex)
	if mutex.TryLock() {
		return mutex.Unlock, nil
	}
	return nil, ErrAdventureMarriagePlayerBusy
}
