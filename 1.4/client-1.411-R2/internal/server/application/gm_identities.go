package application

import (
	"context"
	"fmt"
	"sort"

	"qqtang/internal/server/persistence"
)

type identityBatchRepository interface {
	SetIdentities(context.Context, persistence.IdentityBatch) error
}

func (service *PlayerService) SetIdentities(ctx context.Context, batch persistence.IdentityBatch) error {
	if service == nil || service.repository == nil {
		return fmt.Errorf("player service is unavailable")
	}
	if err := batch.Validate(); err != nil {
		return err
	}
	repository, ok := service.repository.(identityBatchRepository)
	if !ok {
		return fmt.Errorf("identity batch repository is unavailable")
	}
	// Use the same account locks as settlement and GM edits, in stable order.
	uins := append([]uint32(nil), batch.UINs...)
	sort.Slice(uins, func(i, j int) bool { return uins[i] < uins[j] })
	for _, uin := range uins {
		unlock := service.lockPlayer(uin)
		defer unlock()
	}
	return repository.SetIdentities(ctx, batch)
}
