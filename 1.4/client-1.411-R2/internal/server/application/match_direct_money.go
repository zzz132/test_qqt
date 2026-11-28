package application

import (
	"context"
	"fmt"

	"qqtang/internal/server/persistence"
)

// MatchDirectMoneyReceipt reads one exact committed event, including after a
// completion retry. Callers must not infer zero from a failed/absent read.
func (s *PlayerService) MatchDirectMoneyReceipt(ctx context.Context, uin, eventGameID uint32) (persistence.DirectMoneyReceipt, bool, error) {
	if s == nil || s.repository == nil {
		return persistence.DirectMoneyReceipt{}, false, fmt.Errorf("player service is unavailable")
	}
	repo, ok := s.repository.(interface {
		MatchDirectMoneyReceipt(context.Context, string, uint32, uint32) (persistence.DirectMoneyReceipt, bool, error)
	})
	if !ok {
		return persistence.DirectMoneyReceipt{}, false, fmt.Errorf("repository does not support direct money receipts")
	}
	return repo.MatchDirectMoneyReceipt(ctx, s.rewardRunNonce, eventGameID, uin)
}
