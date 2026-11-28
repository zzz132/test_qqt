package probe

import (
	"context"
	"fmt"
	"time"

	"qqtang/internal/game/securityaudit"

	"qqtang/internal/game/match"
)

// Runs only after the ordinary authenticated stage producer has completed an
// objective. Final outcome and per-account reward logic decide whether any XP
// deduction is applicable; stage evidence alone never bans or charges anyone.
func (server *Server) recordMinimumVictoryStage(session *connectionSession, battle *match.AdventureBattle) error {
	if !server.config.EnableMinimumVictoryPenalty || session == nil || battle == nil || server.adventureGuardContestExempt(session) {
		return nil
	}
	if err := server.validateMatchInputConnection(session); err != nil {
		return err
	}
	if err := server.validateMatchInputMembership(session); err != nil {
		return err
	}
	state := battle.ReplaySnapshot()
	if state.GameID != session.CurrentGameID || state.MapID != session.CurrentMapID ||
		battle.WireStageGameID() != session.CurrentStageGameID || !battle.HasParticipant(session.Profile.PlayerID) ||
		!battle.OriginalRewardParticipant(session.Profile.PlayerID, session.UIN) {
		return fmt.Errorf("minimum-victory producer belongs to another match")
	}
	if evidence, recorded := battle.RecordMinimumVictoryStage(); recorded {
		if err := server.persistMinimumVictoryStages(session.UIN, []securityaudit.MinimumVictoryEvidence{evidence}); err != nil {
			// Do not strand a stage already marked complete. Its in-memory proof
			// is retried before final A calculation, and missing durable proof
			// can never authorize a successful final penalty transaction.
			server.log(logEvent{Level: "error", Event: "minimum_victory_stage_not_durable", GameID: evidence.GameID, Result: "journal_write_failed_pending_live_final_retry_no_charge"})
		}
		server.log(logEvent{Level: "warn", Event: "minimum_victory_stage_evidence", AccountID: fmt.Sprint(session.UIN),
			RoomID: fmt.Sprint(session.RoomID), GameID: evidence.GameID,
			Result: fmt.Sprintf("stage_%d_map_%d_seed_%d_elapsed_%dns_min_%dms_pending_final_winner",
				evidence.StageID, evidence.MapID, evidence.ItemSeed, evidence.ElapsedNS, evidence.MinimumMS)})
	}
	return nil
}

// A bounded store operation only; no room/session/network callback is invoked.
func (server *Server) persistMinimumVictoryStages(reporterUIN uint32, proofs []securityaudit.MinimumVictoryEvidence) error {
	if len(proofs) == 0 {
		return nil
	}
	if server.playerStore == nil {
		return fmt.Errorf("minimum-victory proof store unavailable")
	}
	players, err := server.players()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	for _, proof := range proofs {
		if err := players.RecordMinimumVictoryStage(ctx, reporterUIN, proof); err != nil {
			return err
		}
	}
	return nil
}
