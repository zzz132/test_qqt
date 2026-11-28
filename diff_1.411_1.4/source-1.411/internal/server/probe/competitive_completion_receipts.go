package probe

import (
	"context"
	"fmt"

	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

// persistOrRecoverCompetitiveCompletion runs the room-wide SQL or recovers an
// already committed batch. Recovery is authorized only by the same-transaction
// RoomSettlementClaim (owner, game, completion key and frozen recipient plan),
// never by per-account competitive receipts: an individual departure can write
// those at the same stage with an empty/foreign key, and a legal zero-award
// batch writes none at all.
func (s *Server) persistOrRecoverCompetitiveCompletion(prepared []preparedCompetitiveRoomSettlement) error {
	claim := preparedCompetitiveClaim(prepared)
	if claim == nil {
		return fmt.Errorf("competitive room batch has no same-transaction credential")
	}
	players, err := s.players()
	if err != nil {
		return err
	}
	batch, found, err := players.RoomSettlementBatch(context.Background(), claim.GameID)
	if err != nil {
		return err
	}
	if found {
		plan := make([]persistence.RoomSettlementRecipient, 0, len(claim.Recipients))
		for _, recipient := range claim.Recipients {
			plan = append(plan, persistence.RoomSettlementRecipient{UIN: recipient.UIN, Stage: recipient.Stage})
		}
		if batch.Owner == claim.Owner && batch.CompletionKey == claim.CompletionKey &&
			batch.PlanDigest == persistence.RoomSettlementPlanDigest(plan) && batch.Recipients == len(plan) {
			// Restore the original deltas for the normal finalize path. The
			// marker proves this batch committed, so its receipts are safe.
			_, err = s.recoverCompetitiveCompletionReceipts(prepared)
			return err
		}
		return fmt.Errorf("game %d has a different committed room batch credential", claim.GameID)
	}
	return s.persistCompetitiveRoomSettlements(prepared)
}

func preparedCompetitiveClaim(prepared []preparedCompetitiveRoomSettlement) *persistence.RoomSettlementClaim {
	var claim *persistence.RoomSettlementClaim
	digest := ""
	for _, item := range prepared {
		current := item.petRound.RoomClaim
		if current == nil {
			continue
		}
		currentDigest := persistence.RoomSettlementPlanDigest(current.Recipients)
		if claim == nil {
			claim, digest = current, currentDigest
			continue
		}
		if claim.GameID != current.GameID || claim.Owner != current.Owner || claim.CompletionKey != current.CompletionKey || digest != currentDigest {
			return nil
		}
	}
	return claim
}

// recoverCompetitiveCompletionReceipts is a restore-only helper. It may run
// only after the durable room marker for this exact owner/plan/key proved the
// batch committed. The receipt row is then written by that same transaction
// (a departure receipt at the same key would have blocked the batch insert),
// so its deltas and completion key describe this attempt. A partial receipt
// set is an error, never a reason to pay again.
func (s *Server) recoverCompetitiveCompletionReceipts(prepared []preparedCompetitiveRoomSettlement) (bool, error) {
	players, err := s.players()
	if err != nil {
		return false, err
	}
	receipts := make([]persistence.CompetitiveSettlementReceipt, len(prepared))
	found := 0
	for i, item := range prepared {
		receipt, ok, lookupErr := players.CompetitiveSettlementReceipt(context.Background(), item.uin, item.petRound.RewardEventID)
		if lookupErr != nil {
			return false, lookupErr
		}
		if ok {
			found++
			receipts[i] = receipt
		}
	}
	if found == 0 {
		return false, nil
	}
	if found != len(prepared) {
		return false, fmt.Errorf("competitive completion has a partial durable receipt set")
	}
	for i := range prepared {
		item := &prepared[i]
		receipt := receipts[i]
		profile, loadErr := players.Load(context.Background(), item.uin)
		if loadErr != nil {
			return false, loadErr
		}
		item.profile = profile
		item.moneyReceipt = receipt.MoneyReceipt
		item.dailyPointsCapped = receipt.DailyPointsCapped
		item.progression = game.ProgressionChange{PreviousPoints: int64(receipt.TotalPoints - receipt.Points), CurrentPoints: int64(receipt.TotalPoints), EarnedPoints: item.pointEffects.FinalPoints, AppliedPoints: receipt.Points, CurrentLevel: game.CompetitiveRankForPoints(receipt.TotalPoints).Degree}
		item.pointsReplayed = false
		if item.petRound.MatchTasks != nil && receipt.CompletionKey != "" {
			item.petRound.MatchTasks.CompletionKey = receipt.CompletionKey
		}
	}
	return true, nil
}
