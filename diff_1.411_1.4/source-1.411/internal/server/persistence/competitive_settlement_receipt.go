package persistence

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
)

type CompetitiveSettlementReceipt struct {
	CompletionKey       string
	Points, TotalPoints uint32
	Money, TotalMoney   uint32
	MoneyReceipt        *CompetitiveMoneyReceipt `json:",omitempty"`
	DailyPointsCapped   bool
}

type CompetitiveMoneyReceipt struct {
	MoneyCredit
	DailyLimit uint32
}

func (s *PlayerStore) CompetitiveSettlementReceipt(ctx context.Context, nonce string, uin, gameID uint32) (CompetitiveSettlementReceipt, bool, error) {
	var receipt CompetitiveSettlementReceipt
	var encoded string
	err := s.db.QueryRowContext(ctx, `SELECT payload FROM competitive_settlement_receipts WHERE run_nonce=? AND game_id=? AND uin=?`, nonce, gameID, uin).Scan(&encoded)
	if err == sql.ErrNoRows {
		return receipt, false, nil
	}
	if err != nil {
		return receipt, false, err
	}
	err = json.Unmarshal([]byte(encoded), &receipt)
	return receipt, err == nil, err
}

// MatchRewardEventApplied reports whether this process already committed the
// durable reward event for one account. The journal row is inserted inside the
// same transaction as the profile/reward write and before COMMIT, so a true
// result proves the settlement committed and a false result can only be
// trusted together with a non-error read.
func (s *PlayerStore) MatchRewardEventApplied(ctx context.Context, nonce string, uin, stageGameID uint32) (bool, error) {
	if nonce == "" || uin == 0 || stageGameID == 0 {
		return false, fmt.Errorf("match reward event lookup requires a nonce, UIN, and stage game ID")
	}
	var applied int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM player_match_reward_events WHERE uin=? AND run_nonce=? AND stage_game_id=?`, uin, nonce, stageGameID).Scan(&applied)
	if err != nil {
		return false, err
	}
	return applied != 0, nil
}
