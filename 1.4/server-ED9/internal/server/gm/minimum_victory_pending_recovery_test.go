package gm

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"qqtang/internal/game/securityaudit"
	"qqtang/internal/server/persistence"
)

func TestRecoveryPendingGMFeedHasNoEmptyAuthOrMutationPath(t *testing.T) {
	for _, configured := range []bool{false, true} {
		t.Run(map[bool]string{false: "no_admin", true: "configured_admin"}[configured], func(t *testing.T) {
			s, store := enforcementGM(t, configured)
			nonce := strings.Repeat("a", 32)
			if err := store.InitializeAdventureRewards(t.Context(), nonce, []persistence.AdventureReward{{UIN: 1, GameID: 77}}); err != nil {
				t.Fatal(err)
			}
			proof, ok := securityaudit.NewMinimumVictoryEvidence(77, 88, 1601, 42, time.Second)
			if !ok {
				t.Fatal("original rule missing")
			}
			if err := store.RecordMinimumVictoryProof(t.Context(), nonce, 1, proof); err != nil {
				t.Fatal(err)
			}
			call := func(method, path, user, pass string) *httptest.ResponseRecorder {
				r := httptest.NewRequest(method, path, nil)
				if user != "" {
					r.SetBasicAuth(user, pass)
				}
				w := httptest.NewRecorder()
				s.Handler().ServeHTTP(w, r)
				return w
			}
			path := "/gm/api/minimum-victory-pending"
			if !configured {
				w := call(http.MethodGet, path, "", "")
				if w.Code != 503 || strings.Contains(w.Body.String(), "proofs") {
					t.Fatal("nil credentials opened pending feed", w.Code, w.Body.String())
				}
			} else {
				for _, pair := range [][2]string{{"", ""}, {"synthetic-evidence-admin", "wrong"}} {
					w := call(http.MethodGet, path, pair[0], pair[1])
					if w.Code != 401 {
						t.Fatal("auth bypass", w.Code)
					}
				}
				w := call(http.MethodGet, path, "synthetic-evidence-admin", "test-secret")
				if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" {
					t.Fatal(w.Code, w.Body.String())
				}
				var out map[string]any
				if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
					t.Fatal(err)
				}
				if out["action"] != "pending_review_no_charge" {
					t.Fatal("pending observation claims action", out)
				}
				stream, ok := out["stream_id"].(string)
				if !ok || len(stream) != 64 || out["principal"] != "synthetic-evidence-admin" {
					t.Fatal("pending cursor lacks administrator/database namespace", out)
				}
				rows, ok := out["proofs"].([]any)
				if !ok || len(rows) != 1 {
					t.Fatal(out)
				}
				row := rows[0].(map[string]any)
				for _, key := range []string{"normal_final_award", "requested_deduction"} {
					v, exists := row[key]
					if !exists || v != nil {
						t.Fatal("unknown A/debit must explicitly be null", key, row)
					}
				}
				if row["state"] != "pending_final_award" {
					t.Fatal(row)
				}
				w = call(http.MethodPost, path, "synthetic-evidence-admin", "test-secret")
				if w.Code != 405 {
					t.Fatal("pending endpoint permits mutation", w.Code)
				}
				for _, query := range []string{"?limit=101", "?limit=0", "?after=-1", "?after=bad"} {
					w = call(http.MethodGet, path+query, "synthetic-evidence-admin", "test-secret")
					if w.Code != 400 {
						t.Fatal("unbounded/malformed page", query, w.Code)
					}
				}
			}
			pending, err := store.PendingMinimumVictoryProofsAfter(t.Context(), 0, 100)
			if err != nil || len(pending) != 1 {
				t.Fatal("read changed pending proof", pending, err)
			}
			events, err := store.EnforcementEvidenceAfter(t.Context(), 0, 100)
			if err != nil || len(events) != 0 {
				t.Fatal("pending feed created punishment", events, err)
			}
		})
	}
}
