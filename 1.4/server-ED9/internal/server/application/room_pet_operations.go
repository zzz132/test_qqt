package application

import (
	"context"
	"fmt"
	"time"

	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

type roomPetOperationRepository interface {
	RoomPetOperation(context.Context, uint32, string) (persistence.RoomPetOperation, bool, error)
	ApplyRoomPetOperation(context.Context, persistence.RoomPetMutation) (persistence.RoomPetOperation, error)
}

func (service *PlayerService) ApplyRoomPetOperation(ctx context.Context, mutation persistence.RoomPetMutation) (persistence.RoomPetOperation, error) {
	if service == nil {
		return persistence.RoomPetOperation{}, fmt.Errorf("room pet operation service is unavailable")
	}
	repository, ok := service.repository.(roomPetOperationRepository)
	if !ok {
		return persistence.RoomPetOperation{}, fmt.Errorf("repository does not support room pet operation receipts")
	}
	unlock := service.lockPlayer(mutation.Operation.UIN)
	defer unlock()
	_, found, err := repository.RoomPetOperation(ctx, mutation.Operation.UIN, mutation.Operation.Token)
	if err != nil {
		return persistence.RoomPetOperation{}, err
	}
	if !found && mutation.Reject == "" && mutation.Operation.EventID == game.PetEventFeed {
		// Keep the legacy feeding clock contract. Status/cancel/replay never
		// advances care and never invokes the item mutation a second time.
		if _, err = service.flushPetCareLocked(ctx, mutation.Operation.UIN, time.Now()); err != nil {
			return persistence.RoomPetOperation{}, err
		}
	}
	return repository.ApplyRoomPetOperation(ctx, mutation)
}

// WithRoomPetOperationSnapshot only reconciles a known receipt. Publish must
// build/enqueue bounded notifications without taking a session lock, reentering
// account services or waiting for network I/O. The account lock prevents a
// later purchase/feed from being followed by this older inventory snapshot.
func (service *PlayerService) WithRoomPetOperationSnapshot(ctx context.Context, uin uint32, token string, publish func(persistence.RoomPetOperation, bool, game.PlayerProfile, []game.PetInfo) error) error {
	if service == nil || publish == nil {
		return fmt.Errorf("room pet snapshot requires a service and publisher")
	}
	repository, ok := service.repository.(roomPetOperationRepository)
	if !ok {
		return fmt.Errorf("repository does not support room pet operation receipts")
	}
	unlock := service.lockPlayer(uin)
	defer unlock()
	operation, found, err := repository.RoomPetOperation(ctx, uin, token)
	if err != nil {
		return err
	}
	if !found {
		return publish(persistence.RoomPetOperation{UIN: uin, Token: token}, false, game.PlayerProfile{}, nil)
	}
	return service.publishPetInventorySnapshotLocked(ctx, uin, func(profile game.PlayerProfile, pets []game.PetInfo) error {
		return publish(operation, true, profile, pets)
	})
}
