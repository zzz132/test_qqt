package probe

import (
	"database/sql"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

// This same production-stage-path fixture is run against unchanged641 first.
// A is still unknown; restart must retain observations without granting/deducting.
func TestRecoveryStageProofIsDurableBeforeFinalAward(t *testing.T) {
	s, sessions, battle, path := adventurePenaltyParty(t, 2)
	s.config.EnableMinimumVictoryPenalty = true
	if err := s.freezeAdventureGuard(sessions[0], battle, game.GameBeginData{GameID: 88, MapID: 1649, ItemSeed: battle.ItemSeed()}); err != nil {
		t.Fatal(err)
	}
	if _, err := battle.RecordNPCDeathFromSource(100, sessions[0].Profile.PlayerID, sessions[0].UIN); err != nil {
		t.Fatal(err)
	}
	if err := s.enforceAdventureGuardTime(sessions[0], battle); err != nil {
		t.Fatal(err)
	}
	if len(battle.MinimumVictoryEvidence()) != 1 {
		t.Fatal("no genuine completed-stage memory proof")
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	var count int
	err = db.QueryRow(`SELECT count(*) FROM minimum_victory_stage_proofs WHERE state='pending_final_award' AND event_id=''`).Scan(&count)
	db.Close()
	if err != nil || count != 2 {
		t.Fatalf("completed-stage proof is not durable for the two original owners: count=%d err=%v", count, err)
	}
	if err = s.playerStore.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := persistence.OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	for _, session := range sessions {
		p, err := reopened.Load(t.Context(), session.UIN)
		if err != nil || p.GameInfo.ExtPoint != 100000 || p.GameInfo.Point != 100000 {
			t.Fatal("stage-only proof changed XP", p.GameInfo, err)
		}
	}
	db, err = sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	err = db.QueryRow(`SELECT count(*) FROM minimum_victory_stage_proofs WHERE state='pending_final_award' AND event_id=''`).Scan(&count)
	if err != nil || count != 2 {
		t.Fatal("restart lost pending proof", count, err)
	}
	events, err := reopened.EnforcementEvidenceAfter(t.Context(), 0, 100)
	if err != nil || len(events) != 0 {
		t.Fatal("pending proof manufactured punishment/notification", events, err)
	}
}

func TestRecoveryStageWriteFailureDoesNotStrandAndFinalRetriesBeforeA(t *testing.T) {
	s, sessions, battle, path := adventurePenaltyParty(t, 1)
	a := sessions[0]
	s.config.EnableMinimumVictoryPenalty = true
	s.config.EnableGameplayCompatibilityMode = true
	if err := s.freezeAdventureGuard(a, battle, game.GameBeginData{GameID: 88, MapID: 1649, ItemSeed: battle.ItemSeed()}); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(`CREATE TRIGGER recovery_stage_fail BEFORE INSERT ON minimum_victory_stage_proofs BEGIN SELECT RAISE(ABORT,'synthetic stage store unavailable'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err = battle.RecordNPCDeathFromSource(100, a.Profile.PlayerID, a.UIN); err != nil {
		t.Fatal(err)
	}
	if err = s.enforceAdventureGuardTime(a, battle); err != nil {
		t.Fatal("a completed NPC stage must not be stranded by journal error", err)
	}
	if len(battle.MinimumVictoryEvidence()) != 1 {
		t.Fatal("failed capture discarded original memory proof")
	}
	if _, err = battle.BeginFinalStageVictory(); err != nil {
		t.Fatal(err)
	}
	if _, err = battle.FinalizePendingVictory(); err != nil {
		t.Fatal(err)
	}
	data := game.GameOverData{CodexAt: time.Date(2026, 10, 26, 4, 0, 0, 0, time.UTC), GameMode: game.SettlementGameModeAdventure, Results: []game.GameResultData{{PlayerID: a.Profile.PlayerID, Result: game.GameResultWin, Fields: (game.AdventureResultStatistics{KillScore: 100}).GameResultFields()}}}
	s.applyAdventurePetCourageBonus(&data, sessions, battle)
	if data.Results[0].TotalFieldScore() != 110 {
		t.Fatal("fixed solo one-low participant oracle changed", data.Results)
	}
	settlement, err := adventureSettlementForPlayer(data, a.Profile.PlayerID)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Millisecond)
	prepared, err := s.prepareAdventureRoomSettlement(a, settlement)
	if err != nil {
		t.Fatal(err)
	}
	if prepared.settlement.Reward.WholeElapsedMS == 0 || prepared.settlement.Reward.WholeElapsedMS >= 40000 {
		t.Fatal("fixture not in known30% positive short-round interval")
	}
	if err = s.persistAdventureRoomSettlements([]preparedAdventureRoomSettlement{prepared}); err == nil {
		t.Fatal("final penalty succeeded without durable proof")
	}
	p, err := s.playerStore.Load(t.Context(), a.UIN)
	if err != nil || p.GameInfo.ExtPoint != 100000 {
		t.Fatal("failed capture invented debit/credit", p.GameInfo, err)
	}
	events, err := s.playerStore.EnforcementEvidenceAfter(t.Context(), 0, 100)
	if err != nil || len(events) != 0 {
		t.Fatal("failed capture made GM punishment", events, err)
	}
	if _, err = db.Exec(`DROP TRIGGER recovery_stage_fail`); err != nil {
		t.Fatal(err)
	}
	for n := 0; n < 2; n++ {
		if err = s.persistAdventureRoomSettlements([]preparedAdventureRoomSettlement{prepared}); err != nil {
			t.Fatal(err)
		}
	}
	// 100*1.10=110; positive short-round30%=33; low progression2x => A66.
	p, err = s.playerStore.Load(t.Context(), a.UIN)
	if err != nil || p.GameInfo.ExtPoint != 99340 || p.GameInfo.Point != 100000 {
		t.Fatal("final retry did not replace +66 with -660 once", p.GameInfo, err)
	}
	events, err = s.playerStore.EnforcementEvidenceAfter(t.Context(), 0, 100)
	if err != nil || len(events) != 1 {
		t.Fatal("retry duplicated GM action", events, err)
	}
}
