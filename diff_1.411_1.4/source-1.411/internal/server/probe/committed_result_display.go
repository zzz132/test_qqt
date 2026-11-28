package probe

import (
	"fmt"

	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
)

// The terminal table is a receipt, never a second preview against changed caps.
// Departed players retain their original round receipt; virtual actors earn zero.
func committedCompetitiveDisplay(data game.GameOverData, battle *match.CompetitiveBattle) game.GameOverData {
	data = competitiveGameOverDisplayProjection(data, battle)
	for i := range data.Results {
		result := &data.Results[i]
		points, _ := battle.CommittedExperience(result.PlayerID)
		if result.TotalFieldScore() == 0 {
			for len(result.Fields) < game.GameResultKnownFieldCount {
				result.Fields = append(result.Fields, game.GameResultField{})
			}
			result.Fields[game.GameResultRewardFieldIndex].Score = points
		} else {
			scaleGameResultFieldsToTotal(result, points)
		}
		result.Point = points
	}
	return data
}

// logCompetitiveReceipt keeps the pre/post session reconciliation detail. It
// repeats the applied points already recorded by the committed settlement
// receipt, so it stays at debug instead of adding a second info line per player
// and round.
func (server *Server) logCompetitiveReceipt(session *connectionSession, before, after game.GameInfo, applied uint32) {
	if !server.rewardDetailLoggingEnabled() {
		return
	}
	server.log(logEvent{Level: "debug", Event: "competitive_reward_receipt", ConnectionID: session.connectionID, AccountID: fmt.Sprint(session.UIN), GameID: session.CurrentGameID,
		Result: fmt.Sprintf("session_points_%d_committed_points_%d_applied_%d_session_wld_%d_%d_%d_committed_wld_%d_%d_%d", before.Point, after.Point, applied, before.WinNum, before.LossNum, before.EqualNum, after.WinNum, after.LossNum, after.EqualNum)})
}
