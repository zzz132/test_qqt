package application

import (
	"context"
	"fmt"

	"qqtang/internal/game/craftcatalog"
	"qqtang/internal/server/persistence"
)

func (service *PlayerService) CombineBatch(ctx context.Context, uin uint32, catalog *craftcatalog.CombineCatalog, product uint16, count uint32, requestID string) (CombineResult, error) {
	if service == nil || service.repository == nil || catalog == nil || uin == 0 {
		return CombineResult{}, fmt.Errorf("combine service unavailable")
	}
	recipe, found := catalog.Lookup(product)
	if !found {
		return CombineResult{}, persistence.ErrCombineBatchInvalid
	}
	unlock := service.lockPlayer(uin)
	defer unlock()
	items, err := service.repository.ApplyCombineBatch(ctx, uin, recipe, count, requestID)
	if err != nil {
		return CombineResult{}, err
	}
	profile, err := service.loadLocked(ctx, uin)
	if err != nil {
		// The durable receipt makes a retry safe even if the commit succeeded
		// and only this projection reload failed.
		return CombineResult{}, fmt.Errorf("reload combine batch: %w", err)
	}
	return CombineResult{Recipe: recipe, Items: items, Profile: profile}, nil
}
