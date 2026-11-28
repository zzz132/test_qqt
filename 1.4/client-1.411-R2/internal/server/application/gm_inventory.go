package application

import (
	"context"
	"fmt"
	"qqtang/internal/server/persistence"
)

type gmInventoryRepository interface {
	UpdateGMInventoryItem(context.Context, uint32, persistence.GMInventoryUpdate) error
}

func (service *PlayerService) UpdateGMInventoryItem(ctx context.Context, uin uint32, update persistence.GMInventoryUpdate) error {
	if service == nil || service.repository == nil {
		return fmt.Errorf("player service is unavailable")
	}
	repository, ok := service.repository.(gmInventoryRepository)
	if !ok {
		return fmt.Errorf("GM inventory repository is unavailable")
	}
	unlock := service.lockPlayer(uin)
	defer unlock()
	return repository.UpdateGMInventoryItem(ctx, uin, update)
}
