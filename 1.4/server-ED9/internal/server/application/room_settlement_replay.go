package application

import (
	"context"
	"fmt"

	"qqtang/internal/server/persistence"
)

// verifyRoomSettlementReplay upgrades a historical "already applied" outcome
// for a room-wide batch into a durable-marker check. A per-stage event can
// belong to an earlier individual departure settlement; the batch is only a
// legitimate replay when this exact run, game, owner, completion key and frozen
// recipient plan already committed together.
func (service *PlayerService) verifyRoomSettlementReplay(ctx context.Context, rounds map[uint32]PetRoundSettlement) error {
	var claim *persistence.RoomSettlementClaim
	for _, round := range rounds {
		if round.RoomClaim != nil {
			claim = round.RoomClaim
			break
		}
	}
	if claim == nil {
		// Single-account/departure idempotency is unchanged.
		return nil
	}
	repository, ok := service.repository.(interface {
		RoomSettlementBatch(context.Context, string, uint32) (persistence.RoomSettlementBatch, bool, error)
	})
	if !ok {
		return fmt.Errorf("repository does not support room settlement replay verification")
	}
	batch, found, err := repository.RoomSettlementBatch(ctx, service.rewardRunNonce, claim.GameID)
	if err != nil {
		return fmt.Errorf("read room settlement marker: %w", err)
	}
	if !found {
		return fmt.Errorf("room settlement replay has no durable marker for game %d", claim.GameID)
	}
	plan := make([]persistence.RoomSettlementRecipient, 0, len(claim.Recipients))
	for _, recipient := range claim.Recipients {
		plan = append(plan, persistence.RoomSettlementRecipient{UIN: recipient.UIN, Stage: recipient.Stage})
	}
	if batch.Owner != claim.Owner || batch.CompletionKey != claim.CompletionKey ||
		batch.PlanDigest != persistence.RoomSettlementPlanDigest(plan) || batch.Recipients != len(plan) {
		return fmt.Errorf("room settlement replay marker does not match the original batch")
	}
	return nil
}
