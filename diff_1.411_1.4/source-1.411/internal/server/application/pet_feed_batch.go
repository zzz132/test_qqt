package application

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"qqtang/internal/game/petcatalog"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

type petFeedBatchRepository interface {
	PetFeedBatchReceipt(context.Context, uint32, string) (persistence.PetFeedBatchReceipt, error)
	ApplyPetFeedBatch(context.Context, persistence.PetFeedBatchRequest, petcatalog.FoodEffect, []uint32, string) (persistence.PetFeedBatchReceipt, error)
}

// Quantity zero is a status query. A use may replay an already committed
// receipt even after leaving its room, but may never change the original args.
func (service *PlayerService) PetFeedBatch(ctx context.Context, req persistence.PetFeedBatchRequest, effect petcatalog.FoodEffect, thresholds []uint32, refusal string) (persistence.PetFeedBatchReceipt, error) {
	repository, ok := service.repository.(petFeedBatchRepository)
	if !ok {
		return persistence.PetFeedBatchReceipt{}, fmt.Errorf("pet feed batch repository unavailable")
	}
	unlock := service.lockPlayer(req.UIN)
	defer unlock()
	receipt, err := repository.PetFeedBatchReceipt(ctx, req.UIN, req.Token)
	if err == nil {
		if req.Quantity != 0 && receipt.PetFeedBatchRequest != req {
			return receipt, persistence.ErrPetFeedBatchConflict
		}
		return receipt, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return receipt, err
	}
	if req.Quantity == 0 {
		return persistence.PetFeedBatchReceipt{PetFeedBatchRequest: req, Status: "unknown"}, nil
	}
	if refusal == "" {
		if _, err := service.flushPetCareLocked(ctx, req.UIN, time.Now()); err != nil {
			return receipt, err
		}
	}
	return repository.ApplyPetFeedBatch(ctx, req, effect, thresholds, refusal)
}

func (service *PlayerService) WithPetInventorySnapshot(ctx context.Context, uin uint32, publish func(game.PlayerProfile, []game.PetInfo) error) error {
	unlock := service.lockPlayer(uin)
	defer unlock()
	return service.publishPetInventorySnapshotLocked(ctx, uin, publish)
}

func (service *PlayerService) publishPetInventorySnapshotLocked(ctx context.Context, uin uint32, publish func(game.PlayerProfile, []game.PetInfo) error) error {
	profile, err := service.loadLocked(ctx, uin)
	if err != nil {
		return err
	}
	pets, err := service.repository.ListPets(ctx, uin)
	if err != nil {
		return err
	}
	return publish(profile, pets)
}
