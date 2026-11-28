package application

import (
	"database/sql"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"qqtang/internal/game/securityaudit"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func recoveryParty(t *testing.T, count int) (*PlayerService, *persistence.PlayerStore, string, securityaudit.MinimumVictoryEvidence) {
	t.Helper()
	s, store, path := adventureRewardFixture(t, count)
	s.gameplayCompatibilityMode = true
	entries := []persistence.AdventureReward{}
	for n := 1; n <= count; n++ {
		entries = append(entries, persistence.AdventureReward{UIN: uint32(n), GameID: 77})
	}
	if err := s.RegisterAdventureParticipants(t.Context(), entries); err != nil {
		t.Fatal(err)
	}
	proof, ok := securityaudit.NewMinimumVictoryEvidence(77, 88, 1601, 42, time.Second)
	if !ok {
		t.Fatal("original policy missing")
	}
	return s, store, path, proof
}

func recoveryFinal(uin, base uint32, proof securityaudit.MinimumVictoryEvidence) AdventureSettlementRequest {
	r := finalAdventure(uin, 77, base, 90000, 1, true)
	r.Settlement.Reward.MinimumVictoryEvidence = []securityaudit.MinimumVictoryEvidence{proof}
	return r
}

func TestRecoveryUnknownAwardSurvivesReopenAndCannotBorrowOldBoot(t *testing.T) {
	s, store, path, proof := recoveryParty(t, 2)
	if err := s.RecordMinimumVictoryStage(t.Context(), 1, proof); err != nil {
		t.Fatal(err)
	}
	before, err := store.PendingMinimumVictoryProofsAfter(t.Context(), 0, 100)
	if err != nil || len(before) != 2 {
		t.Fatal(before, err)
	}
	for _, p := range before {
		if p.BootNonce != s.rewardRunNonce || p.State != "pending_final_award" || p.NormalFinalAward != nil || p.RequestedDeduction != nil || p.GameID != 77 || p.StageID != 88 {
			t.Fatal("pending stage invented an amount or identity", p)
		}
	}
	if err = s.RecordMinimumVictoryStage(t.Context(), 2, proof); err != nil {
		t.Fatal(err)
	}
	again, err := store.PendingMinimumVictoryProofsAfter(t.Context(), 0, 100)
	if err != nil || len(again) != 2 || before[0].Cursor != again[0].Cursor || again[0].ReporterUIN != 1 {
		t.Fatal("duplicate changed source/cursor", again, err)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := persistence.OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	restarted, err := NewPlayerService(reopened, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if restarted.rewardRunNonce == s.rewardRunNonce {
		t.Fatal("reopen did not create a new process namespace")
	}
	pending, err := reopened.PendingMinimumVictoryProofsAfter(t.Context(), 0, 100)
	if err != nil || len(pending) != 2 || pending[0].BootNonce != s.rewardRunNonce || pending[0].NormalFinalAward != nil {
		t.Fatal("reopen lost/rekeyed evidence", pending, err)
	}
	// Even reusing both numeric IDs and both UINs in a new boot cannot claim old proof.
	if err = restarted.RegisterAdventureParticipants(t.Context(), []persistence.AdventureReward{{UIN: 1, GameID: 77}, {UIN: 2, GameID: 77}}); err != nil {
		t.Fatal(err)
	}
	_, err = restarted.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{recoveryFinal(1, 101, proof), recoveryFinal(2, 51, proof)})
	if err == nil {
		t.Fatal("new boot borrowed old pending proof")
	}
	// A restarted finalizer has no live old battle/proof and must not fabricate one.
	if _, err = restarted.FinalizeDeferredAdventureRewardsWithMinimum(t.Context(), 77, 90000, 1, false, nil); err == nil {
		t.Fatal("unready new-boot owners were fabricated as settled")
	}
	for _, uin := range []uint32{1, 2} {
		p, e := reopened.Load(t.Context(), uin)
		if e != nil || p.GameInfo.ExtPoint != 100000 || p.GameInfo.Point != 100000 || p.BanActive(time.Now()) {
			t.Fatal("old pending observation changed account", p.GameInfo, e)
		}
	}
	events, err := reopened.EnforcementEvidenceAfter(t.Context(), 0, 100)
	if err != nil || len(events) != 0 {
		t.Fatal("reopen manufactured punishment/GM action", events, err)
	}
}

func TestRecoveryCaptureFailureAndChangedProofAreAtomic(t *testing.T) {
	s, store, path, proof := recoveryParty(t, 2)
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(`CREATE TRIGGER recovery_second_proof BEFORE INSERT ON minimum_victory_stage_proofs WHEN NEW.owner_uin=2 BEGIN SELECT RAISE(ABORT,'synthetic second owner'); END`); err != nil {
		t.Fatal(err)
	}
	if err = s.RecordMinimumVictoryStage(t.Context(), 1, proof); err == nil {
		t.Fatal("failed stage journal acknowledged")
	}
	pending, err := store.PendingMinimumVictoryProofsAfter(t.Context(), 0, 100)
	if err != nil || len(pending) != 0 {
		t.Fatal("half a stage proof escaped rollback", pending, err)
	}
	if _, err = s.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{recoveryFinal(1, 101, proof), recoveryFinal(2, 51, proof)}); err == nil {
		t.Fatal("a final action was fabricated while its stage journal never committed")
	}
	for _, uin := range []uint32{1, 2} {
		p, e := store.Load(t.Context(), uin)
		if e != nil || p.GameInfo.ExtPoint != 100000 {
			t.Fatal("missing proof still mutated XP", p.GameInfo, e)
		}
	}
	if _, err = db.Exec(`DROP TRIGGER recovery_second_proof`); err != nil {
		t.Fatal(err)
	}
	if err = s.RecordMinimumVictoryStage(t.Context(), 1, proof); err != nil {
		t.Fatal(err)
	}
	// Concurrent duplicate capture is also idempotent, independent of the
	// later final-settlement account locks.
	var captures sync.WaitGroup
	captureErrors := make(chan error, 12)
	for n := 0; n < 12; n++ {
		captures.Add(1)
		go func() { defer captures.Done(); captureErrors <- s.RecordMinimumVictoryStage(t.Context(), 1, proof) }()
	}
	captures.Wait()
	close(captureErrors)
	for e := range captureErrors {
		if e != nil {
			t.Fatal(e)
		}
	}
	changed := proof
	changed.ElapsedNS += int64(time.Second)
	if err = s.RecordMinimumVictoryStage(t.Context(), 1, changed); err == nil {
		t.Fatal("same stage accepted changed frozen evidence")
	}
	if err = store.RecordMinimumVictoryProof(t.Context(), strings.Repeat("a", 32), 1, proof); err == nil {
		t.Fatal("unregistered foreign boot accepted evidence")
	}
	if err = s.RecordMinimumVictoryStage(t.Context(), 99, proof); err == nil {
		t.Fatal("foreign reporter accepted")
	}
	pending, err = store.PendingMinimumVictoryProofsAfter(t.Context(), 0, 100)
	if err != nil || len(pending) != 2 || pending[0].Proof.ElapsedNS != int64(time.Second) {
		t.Fatal("rejected capture changed durable proof", pending, err)
	}
	events, err := store.EnforcementEvidenceAfter(t.Context(), 0, 100)
	if err != nil || len(events) != 0 {
		t.Fatal(events, err)
	}
}

func TestRecoveryFinalFailureKeepsPendingThenConcurrentRetryCommitsOnce(t *testing.T) {
	s, store, path, proof := recoveryParty(t, 2)
	if err := s.RecordMinimumVictoryStage(t.Context(), 1, proof); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(`CREATE TRIGGER recovery_late_profile BEFORE UPDATE ON local_players WHEN NEW.uin=2 BEGIN SELECT RAISE(ABORT,'synthetic late profile'); END`); err != nil {
		t.Fatal(err)
	}
	requests := []AdventureSettlementRequest{recoveryFinal(1, 101, proof), recoveryFinal(2, 51, proof)}
	if _, err = s.ApplyAdventureSettlements(t.Context(), requests); err == nil {
		t.Fatal("late failure became successful penalty")
	}
	for _, uin := range []uint32{1, 2} {
		p, e := store.Load(t.Context(), uin)
		if e != nil || p.GameInfo.ExtPoint != 100000 {
			t.Fatal("partial debit", p.GameInfo, e)
		}
	}
	pending, err := store.PendingMinimumVictoryProofsAfter(t.Context(), 0, 100)
	if err != nil || len(pending) != 2 {
		t.Fatal("failed final consumed proof", pending, err)
	}
	events, err := store.EnforcementEvidenceAfter(t.Context(), 0, 100)
	if err != nil || len(events) != 0 {
		t.Fatal("failed final emitted GM action", events, err)
	}
	var finals int
	if err = db.QueryRow(`SELECT count(*) FROM adventure_reward_ledger WHERE finalized=1`).Scan(&finals); err != nil || finals != 0 {
		t.Fatal("partial final ledger", finals, err)
	}
	if _, err = db.Exec(`DROP TRIGGER recovery_late_profile`); err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	errs := make(chan error, 12)
	var wg sync.WaitGroup
	for n := 0; n < 12; n++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, e := s.ApplyAdventureSettlements(t.Context(), requests)
			errs <- e
		}()
	}
	close(start)
	wg.Wait()
	close(errs)
	for e := range errs {
		if e != nil {
			t.Fatal(e)
		}
	}
	// Independent ordinary A: 101*1*low2=202, 51*1*low2=102.
	for uin, want := range map[uint32]int64{1: 97980, 2: 98980} {
		p, e := store.Load(t.Context(), uin)
		if e != nil || p.GameInfo.ExtPoint != want || p.GameInfo.Point != 100000 || p.BanActive(time.Now()) {
			t.Fatal("wrong net -10A", uin, p.GameInfo, want, e)
		}
	}
	pending, err = store.PendingMinimumVictoryProofsAfter(t.Context(), 0, 100)
	if err != nil || len(pending) != 0 {
		t.Fatal("successful final did not claim proof", pending, err)
	}
	events, err = store.EnforcementEvidenceAfter(t.Context(), 0, 100)
	if err != nil || len(events) != 2 {
		t.Fatal("duplicate final action", events, err)
	}
	for _, event := range events {
		var audit persistence.MinimumVictoryPenaltyAudit
		if e := json.Unmarshal(event.Evidence, &audit); e != nil {
			t.Fatal(e)
		}
		want := uint32(202)
		if event.UIN == 2 {
			want = 102
		}
		if audit.NormalFinalAward != want || audit.NormalCredit != 0 || audit.RequestedDeduction != uint64(want)*10 || audit.AppliedDeduction != uint64(want)*10 {
			t.Fatal(audit)
		}
	}
	if err = s.RecordMinimumVictoryStage(t.Context(), 1, proof); err != nil {
		t.Fatal("identical late capture should remain idempotent", err)
	}
	if _, err = s.ApplyAdventureSettlements(t.Context(), requests); err != nil {
		t.Fatal(err)
	}
	var wrongLinks int
	if err = db.QueryRow(`SELECT count(*) FROM minimum_victory_stage_proofs p LEFT JOIN enforcement_evidence e ON e.event_id=p.event_id WHERE p.state!='settled' OR e.uin!=p.owner_uin OR e.game_id!=p.game_id OR e.event_id IS NULL`).Scan(&wrongLinks); err != nil || wrongLinks != 0 {
		t.Fatal("proof claimed by wrong final receipt", wrongLinks, err)
	}
}

func TestRecoveryFinalCannotOmitOrSwapCapturedProof(t *testing.T) {
	for _, kind := range []string{"omitted", "changed", "wrong_owner", "wrong_game"} {
		t.Run(kind, func(t *testing.T) {
			s, store, _, proof := recoveryParty(t, 1)
			if err := s.RecordMinimumVictoryStage(t.Context(), 1, proof); err != nil {
				t.Fatal(err)
			}
			r := recoveryFinal(1, 101, proof)
			switch kind {
			case "omitted":
				r.Settlement.Reward.MinimumVictoryEvidence = nil
			case "changed":
				r.Settlement.Reward.MinimumVictoryEvidence[0].ElapsedNS++
			case "wrong_owner":
				p := game.DefaultPlayerProfile()
				p.GameInfo.ExtPoint = 100000
				if err := store.Save(t.Context(), 2, p); err != nil {
					t.Fatal(err)
				}
				r.UIN = 2
				r.Settlement.Reward.UIN = 2
			case "wrong_game":
				r.Settlement.Reward.GameID = 78
			}
			if _, err := s.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{r}); err == nil {
				t.Fatal("unbound final accepted", kind)
			}
			p, err := store.Load(t.Context(), 1)
			if err != nil || p.GameInfo.ExtPoint != 100000 {
				t.Fatal("invalid final changed account", p.GameInfo, err)
			}
			pending, err := store.PendingMinimumVictoryProofsAfter(t.Context(), 0, 100)
			if err != nil || len(pending) != 1 {
				t.Fatal("invalid final consumed pending proof", pending, err)
			}
			events, err := store.EnforcementEvidenceAfter(t.Context(), 0, 100)
			if err != nil || len(events) != 0 {
				t.Fatal(events, err)
			}
		})
	}
}

func TestRecoveryLossClosesObservationWithoutNewPunishmentAndOrdinaryUnchanged(t *testing.T) {
	for _, captured := range []bool{false, true} {
		t.Run(map[bool]string{false: "ordinary_no_proof", true: "captured_but_final_loss"}[captured], func(t *testing.T) {
			s, store, _, proof := recoveryParty(t, 1)
			if captured {
				if err := s.RecordMinimumVictoryStage(t.Context(), 1, proof); err != nil {
					t.Fatal(err)
				}
			}
			r := finalAdventure(1, 77, 101, 90000, 1, !captured)
			if captured {
				r.Settlement.Reward.MinimumVictoryEvidence = []securityaudit.MinimumVictoryEvidence{proof}
			}
			if _, err := s.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{r}); err != nil {
				t.Fatal(err)
			}
			p, err := store.Load(t.Context(), 1)
			if err != nil || p.GameInfo.ExtPoint != 100202 {
				t.Fatal("ordinary/loss reward rule changed", p.GameInfo, err)
			}
			pending, err := store.PendingMinimumVictoryProofsAfter(t.Context(), 0, 100)
			if err != nil || len(pending) != 0 {
				t.Fatal(pending, err)
			}
			events, err := store.EnforcementEvidenceAfter(t.Context(), 0, 100)
			if err != nil || len(events) != 0 {
				t.Fatal("loss became punitive", events, err)
			}
		})
	}
}
