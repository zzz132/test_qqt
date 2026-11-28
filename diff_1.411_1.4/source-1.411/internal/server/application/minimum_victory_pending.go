package application

import (
	"context"
	"fmt"

	"qqtang/internal/game/securityaudit"
)

type minimumVictoryProofRepository interface {
	RecordMinimumVictoryProof(context.Context, string, uint32, securityaudit.MinimumVictoryEvidence) error
}

// Only the live server's frozen stage path calls this; no client command accepts
// proof JSON or a boot nonce. Reopening a service intentionally creates a fresh
// rewardRunNonce and cannot silently charge an old boot's pending observation.
func (service *PlayerService) RecordMinimumVictoryStage(ctx context.Context, reporterUIN uint32, proof securityaudit.MinimumVictoryEvidence) error {
	repository, ok := service.repository.(minimumVictoryProofRepository)
	if !ok {
		return fmt.Errorf("repository cannot persist minimum-victory stage proof")
	}
	return repository.RecordMinimumVictoryProof(ctx, service.rewardRunNonce, reporterUIN, proof)
}
