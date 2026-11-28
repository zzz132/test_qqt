package application

import (
	"database/sql"
	"encoding/json"
	"testing"
	"time"

	"qqtang/internal/game/securityaudit"
	"qqtang/internal/server/persistence"
)

// This helper changes only the old synthetic author fixtures. The original
// owner set is registered before any stage is recorded, and negative tests
// corrupt their request only AFTER this authentic proof has been captured.
func captureMinimumFixture(t *testing.T, service *PlayerService, requests ...AdventureSettlementRequest) {
	t.Helper()
	entries := []persistence.AdventureReward{}
	for _, request := range requests {
		if reward := request.Settlement.Reward; reward != nil && len(reward.MinimumVictoryEvidence) > 0 {
			entries = append(entries, persistence.AdventureReward{UIN: request.UIN, GameID: reward.GameID})
		}
	}
	if len(entries) == 0 {
		return
	}
	if err := service.RegisterAdventureParticipants(t.Context(), entries); err != nil {
		t.Fatal(err)
	}
	for _, request := range requests {
		if reward := request.Settlement.Reward; reward != nil {
			for _, proof := range reward.MinimumVictoryEvidence {
				if err := service.RecordMinimumVictoryStage(t.Context(), request.UIN, proof); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
}

func TestQQ3DurableClaimFailureOnSecondOwnerRollsBackWholeParty(t *testing.T) {
	service, store, path, proof := recoveryParty(t, 2)
	if err := service.RecordMinimumVictoryStage(t.Context(), 1, proof); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`CREATE TRIGGER qq3_second_claim BEFORE UPDATE OF state ON minimum_victory_stage_proofs WHEN NEW.state='settled' AND NEW.owner_uin=2 BEGIN SELECT RAISE(ABORT,'independent second claim failure'); END`)
	if err != nil {
		t.Fatal(err)
	}
	requests := []AdventureSettlementRequest{recoveryFinal(1, 101, proof), recoveryFinal(2, 51, proof)}
	if _, err = service.ApplyAdventureSettlements(t.Context(), requests); err == nil {
		t.Fatal("second durable claim failure was acknowledged")
	}
	for _, uin := range []uint32{1, 2} {
		profile, loadErr := store.Load(t.Context(), uin)
		if loadErr != nil || profile.GameInfo.ExtPoint != 100000 || profile.GameInfo.Point != 100000 {
			t.Fatal("partial XP change", uin, profile.GameInfo, loadErr)
		}
	}
	var claims, finals int
	if err = db.QueryRow(`SELECT count(*) FROM minimum_victory_stage_proofs WHERE state!='pending_final_award' OR event_id!=''`).Scan(&claims); err != nil || claims != 0 {
		t.Fatal("partial proof claim", claims, err)
	}
	if err = db.QueryRow(`SELECT count(*) FROM adventure_reward_ledger WHERE finalized=1`).Scan(&finals); err != nil || finals != 0 {
		t.Fatal("partial final ledger", finals, err)
	}
	events, err := store.EnforcementEvidenceAfter(t.Context(), 0, 100)
	if err != nil || len(events) != 0 {
		t.Fatal("orphan enforcement event", events, err)
	}
	if _, err = db.Exec(`DROP TRIGGER qq3_second_claim`); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if _, err = service.ApplyAdventureSettlements(t.Context(), requests); err != nil {
			t.Fatal(err)
		}
	}
	for uin, expected := range map[uint32]int64{1: 97980, 2: 98980} {
		profile, loadErr := store.Load(t.Context(), uin)
		if loadErr != nil || profile.GameInfo.ExtPoint != expected || profile.BanActive(time.Now()) {
			t.Fatal("recovery changed the ordinary -10A rule", uin, profile.GameInfo, loadErr)
		}
	}
	events, err = store.EnforcementEvidenceAfter(t.Context(), 0, 100)
	if err != nil || len(events) != 2 {
		t.Fatal("recovery duplicated enforcement", events, err)
	}
}

func TestQQ3TwoStageAllDepartedRetryClaimsWinnerOnly(t *testing.T) {
	service, store, path, proof1 := recoveryParty(t, 2)
	proof2, ok := securityaudit.NewMinimumVictoryEvidence(77, 89, 1601, 43, 2*time.Second)
	if !ok {
		t.Fatal("existing policy does not cover fixture")
	}
	// A former winner retains the existing final grace status; the other
	// original participant is a real loser. Neither departure awards XP yet.
	departures := []AdventureSettlementRequest{
		finalAdventure(1, 77, 101, 90000, 1, true),
		finalAdventure(2, 77, 51, 90000, 1, false),
	}
	for i := range departures {
		departures[i].Settlement.Reward.Final = false
	}
	if _, err := service.ApplyAdventureSettlements(t.Context(), departures); err != nil {
		t.Fatal(err)
	}
	if err := service.RecordMinimumVictoryStage(t.Context(), 1, proof1); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`CREATE TRIGGER qq3_second_stage_owner BEFORE INSERT ON minimum_victory_stage_proofs WHEN NEW.stage_id=89 AND NEW.owner_uin=2 BEGIN SELECT RAISE(ABORT,'independent second stage owner failure'); END`)
	if err != nil {
		t.Fatal(err)
	}
	proofs := []securityaudit.MinimumVictoryEvidence{proof1, proof2}
	if _, err = service.FinalizeDeferredAdventureRewardsWithMinimum(t.Context(), 77, 90000, 1, false, proofs); err == nil {
		t.Fatal("all-departed final accepted an incomplete second stage")
	}
	pending, err := store.PendingMinimumVictoryProofsAfter(t.Context(), 0, 100)
	if err != nil || len(pending) != 2 {
		t.Fatal("first durable stage lost or half of second stage committed", pending, err)
	}
	for _, row := range pending {
		if row.StageID != 88 || row.NormalFinalAward != nil || row.RequestedDeduction != nil {
			t.Fatal("failed second stage invented evidence or A", row)
		}
	}
	for _, uin := range []uint32{1, 2} {
		profile, loadErr := store.Load(t.Context(), uin)
		if loadErr != nil || profile.GameInfo.ExtPoint != 100000 {
			t.Fatal("capture failure still awarded or deducted", uin, profile.GameInfo, loadErr)
		}
	}
	if _, err = db.Exec(`DROP TRIGGER qq3_second_stage_owner`); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if _, err = service.FinalizeDeferredAdventureRewardsWithMinimum(t.Context(), 77, 90000, 1, false, proofs); err != nil {
			t.Fatal(err)
		}
	}
	for uin, expected := range map[uint32]int64{1: 97980, 2: 100102} {
		profile, loadErr := store.Load(t.Context(), uin)
		if loadErr != nil || profile.GameInfo.ExtPoint != expected || profile.GameInfo.Point != 100000 || profile.BanActive(time.Now()) {
			t.Fatal("winner/loser final rule changed", uin, profile.GameInfo, loadErr)
		}
	}
	events, err := store.EnforcementEvidenceAfter(t.Context(), 0, 100)
	if err != nil || len(events) != 1 || events[0].UIN != 1 {
		t.Fatal("loser was charged or retry created a duplicate event", events, err)
	}
	var audit persistence.MinimumVictoryPenaltyAudit
	if err = json.Unmarshal(events[0].Evidence, &audit); err != nil || len(audit.Stages) != 2 || audit.NormalFinalAward != 202 || audit.RequestedDeduction != 2020 {
		t.Fatal("two stages must result in one actual -10A", audit, err)
	}
	var winnerRows, loserRows int
	if err = db.QueryRow(`SELECT count(*) FROM minimum_victory_stage_proofs WHERE owner_uin=1 AND state='settled' AND event_id=?`, events[0].ID).Scan(&winnerRows); err != nil || winnerRows != 2 {
		t.Fatal("wrong winner proof links", winnerRows, err)
	}
	if err = db.QueryRow(`SELECT count(*) FROM minimum_victory_stage_proofs WHERE owner_uin=2 AND state='not_winner' AND event_id=''`).Scan(&loserRows); err != nil || loserRows != 2 {
		t.Fatal("loser proof falsely linked to punishment", loserRows, err)
	}
	proof3, ok := securityaudit.NewMinimumVictoryEvidence(77, 90, 1601, 44, time.Second)
	if !ok || service.RecordMinimumVictoryStage(t.Context(), 1, proof3) == nil {
		t.Fatal("a finalized party accepted a new stage")
	}
	pending, err = store.PendingMinimumVictoryProofsAfter(t.Context(), 0, 100)
	if err != nil || len(pending) != 0 {
		t.Fatal("successful final left pending or late-capture rows", pending, err)
	}
}
