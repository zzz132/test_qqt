package application

import (
	"context"
	"fmt"

	"qqtang/internal/server/persistence"
)

func (s *PlayerService) CompetitiveSettlementReceipt(ctx context.Context, uin, gameID uint32) (persistence.CompetitiveSettlementReceipt, bool, error) {
	repo, ok := s.repository.(interface {
		CompetitiveSettlementReceipt(context.Context, string, uint32, uint32) (persistence.CompetitiveSettlementReceipt, bool, error)
	})
	if !ok {
		return persistence.CompetitiveSettlementReceipt{}, false, nil
	}
	return repo.CompetitiveSettlementReceipt(ctx, s.rewardRunNonce, uin, gameID)
}

// MatchRewardEventApplied is the read-only commitment probe for one account's
// match settlement event. Callers must treat an error as unknown, never as
// "not committed".
func (s *PlayerService) MatchRewardEventApplied(ctx context.Context, uin, stageGameID uint32) (bool, error) {
	if s == nil || s.repository == nil {
		return false, fmt.Errorf("player service is unavailable")
	}
	repo, ok := s.repository.(interface {
		MatchRewardEventApplied(context.Context, string, uint32, uint32) (bool, error)
	})
	if !ok {
		return false, fmt.Errorf("repository does not support settlement journal lookup")
	}
	return repo.MatchRewardEventApplied(ctx, s.rewardRunNonce, uin, stageGameID)
}
