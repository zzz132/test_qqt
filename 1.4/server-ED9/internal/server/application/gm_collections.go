package application

import (
	"context"
	"errors"
	"fmt"

	"qqtang/internal/server/persistence"
)

var ErrCollectionResetOnline = errors.New("collection reset account is online")

type collectionResetRepository interface {
	ResetPlayerCollections(context.Context, uint32, persistence.CollectionResetAudit) error
}

// ResetPlayerCollections shares the account lock with purchases, pet care and
// settlement. Check presence after acquiring that lock, and discard transient
// pet clocks only when the entire durable reset has committed.
func (service *PlayerService) ResetPlayerCollections(ctx context.Context, uin uint32, audit persistence.CollectionResetAudit, online func(uint32) bool) error {
	if service == nil || service.repository == nil || uin == 0 || online == nil {
		return fmt.Errorf("collection reset requires a player service, UIN and presence check")
	}
	repository, ok := service.repository.(collectionResetRepository)
	if !ok {
		return fmt.Errorf("collection reset repository is unavailable")
	}
	unlock := service.lockPlayer(uin)
	defer unlock()
	if online(uin) {
		return ErrCollectionResetOnline
	}
	if err := repository.ResetPlayerCollections(ctx, uin, audit); err != nil {
		return err
	}
	service.petRounds.Delete(uin)
	service.petCare.Delete(uin)
	return nil
}
