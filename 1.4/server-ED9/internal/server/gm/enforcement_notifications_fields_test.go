package gm

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"qqtang/internal/game/securityaudit"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/application"
	"qqtang/internal/server/persistence"
)

// Own synthetic SQLite only: use the real XP transaction and authenticated GM
// handler. This test does not enable or exercise any fifteen-point ban action.
func TestEnforcementGMMinimumVictoryRetainsCommittedStageLedgerAndAmounts(t *testing.T) {
	s, store := enforcementGM(t, true)
	profile := game.DefaultPlayerProfile()
	profile.GameInfo.ExtPoint = 100000
	if err := store.Save(t.Context(), 1, profile); err != nil {
		t.Fatal(err)
	}
	service, err := application.NewPlayerService(store, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if err = service.RegisterAdventureParticipants(t.Context(), []persistence.AdventureReward{{UIN: 1, GameID: 77}}); err != nil {
		t.Fatal(err)
	}
	proof, valid := securityaudit.NewMinimumVictoryEvidence(77, 88, 1601, 42, time.Second)
	if !valid {
		t.Fatal("reviewed synthetic minimum-time policy missing")
	}
	if err = service.RecordMinimumVictoryStage(t.Context(), 1, proof); err != nil {
		t.Fatal(err)
	}
	request := application.AdventureSettlementRequest{UIN: 1, Settlement: application.AdventureSettlement{
		Result: game.GameResultWin, AdventurePoints: 100,
		PetRound: application.PetRoundSettlement{GameID: 77},
		Reward: &persistence.AdventureReward{UIN: 1, GameID: 77, RemoteIP: "203.0.113.9", Final: true,
			WholeElapsedMS: 90000, ShortestStageMS: 1, MinimumVictoryEvidence: []securityaudit.MinimumVictoryEvidence{proof}},
	}}
	if _, err = service.ApplyAdventureSettlements(t.Context(), []application.AdventureSettlementRequest{request}); err != nil {
		t.Fatal(err)
	}
	call := func(method string, authenticated bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "/gm/api/enforcement-notifications", nil)
		if authenticated {
			r.SetBasicAuth("synthetic-evidence-admin", "test-secret")
		}
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, r)
		return w
	}
	if w := call(http.MethodGet, false); w.Code != http.StatusUnauthorized {
		t.Fatal("private ledger escaped GM authentication", w.Code)
	}
	if w := call(http.MethodPost, true); w.Code != http.StatusMethodNotAllowed {
		t.Fatal("read-only GM ledger gained a mutation endpoint", w.Code)
	}
	w := call(http.MethodGet, true)
	if w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("authenticated ledger feed failed", w.Code)
	}
	var feed struct {
		Events []persistence.EnforcementEvidence `json:"events"`
	}
	if err = json.Unmarshal(w.Body.Bytes(), &feed); err != nil || len(feed.Events) != 1 {
		t.Fatal("wrong number of committed events", err)
	}
	event := feed.Events[0]
	var audit persistence.MinimumVictoryPenaltyAudit
	if err = json.Unmarshal(event.Evidence, &audit); err != nil {
		t.Fatal(err)
	}
	if event.Kind != "minimum_victory" || event.UIN != 1 || len(event.ID) != 64 || event.Action != "deduct_normal_award_x10" ||
		audit.UIN != 1 || !audit.Won || audit.NormalFinalAward != 200 || audit.RequestedDeduction != 2000 || audit.AppliedDeduction != 2000 ||
		audit.NormalCredit != 0 || audit.BalanceBefore != 100000 || audit.BalanceAfter != 98000 || len(audit.Stages) != 1 || audit.Stages[0] != proof {
		t.Fatal("committed identity/time/policy/amount fields were lost", audit)
	}
	if _, err = service.ApplyAdventureSettlements(t.Context(), []application.AdventureSettlementRequest{request}); err != nil {
		t.Fatal(err)
	}
	if repeat := call(http.MethodGet, true); repeat.Body.String() != w.Body.String() {
		t.Fatal("reading or duplicate settlement generated another ledger entry")
	}
	after, err := store.Load(t.Context(), 1)
	if err != nil || after.GameInfo.ExtPoint != 98000 || after.BanActive(time.Now()) {
		t.Fatal("ledger read repeated debit or generated an account ban")
	}
	if output := os.Getenv("QQT_GM_MINIMUM_FIXTURE_OUT"); output != "" {
		out, err := os.OpenFile(output, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = out.Write(w.Body.Bytes()); err != nil {
			out.Close()
			t.Fatal(err)
		}
		if err = out.Close(); err != nil {
			t.Fatal(err)
		}
	}
	t.Log("owned SQLite -10*A transaction -> authenticated httptest ledger: exact stage/time/policy/debit, duplicate once, no ban")
}
