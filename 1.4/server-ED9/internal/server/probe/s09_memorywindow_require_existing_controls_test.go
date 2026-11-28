package probe

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"strings"
	"testing"

	"qqtang/internal/game/memorywindow"
	"qqtang/internal/game/memorywindowv2"
	"qqtang/internal/server/persistence"
)

// These controls use Root's unchanged public request/actual-wire observer.
// They do not read or write monitor bindings, login budgets, clocks or sequence
// fields. All SQL changes are limited to windowFixture's t.TempDir database.
func TestS09WindowNoChangeRetryRemainsEventlessBeforeFirstChanged(t *testing.T) {
	for _, kind := range []string{dS03Window, dS03PublicV2} {
		t.Run(kind, func(t *testing.T) {
			f, _ := windowFixture(t)
			f.server.config.EnableMemoryWindowV2Monitor = true
			f.server.config.MemoryWindowV2ApprovedCatalogSHA256 = strings.Repeat("c", 64)
			o := dS03Observe(t, f)
			var ready dS03ReadyNotice
			var baseline, changed string
			if kind == dS03Window {
				ready = o.ready(t, kind, strings.Repeat("a", 32))
				baseline = dS03WindowReport(ready, 1, "ok", "f", memorywindow.BaselineHex)
				changed = dS03WindowReport(ready, 2, "ok", "f", "00"+memorywindow.BaselineHex[2:])
			} else {
				ready = dS03PublicV2Ready(t, o, strings.Repeat("a", 32), strings.Repeat("c", 64))
				baseline = dS03PublicV2Report(ready, 1, "ok", "1ffff", memorywindowv2.BaselineHex)
				changed = dS03PublicV2Report(ready, 2, "ok", "1ffff", "00"+memorywindowv2.BaselineHex[2:])
			}
			request := dS03PublicWindowRequest(t, o, kind, baseline)
			for attempt := 0; attempt < 2; attempt++ {
				reply := dS03PublicWindowSendBytes(t, o, kind, request)
				if id := dS03RequireACK(t, reply, ready, 1, "no_change"); id != "" {
					t.Fatal("unchanged sample acquired a durable event ID", id)
				}
				rows, err := f.server.playerStore.EnforcementEvidenceAfter(t.Context(), 0, 100)
				if err != nil || len(rows) != 0 {
					t.Fatal("eventless first send or exact retry wrote evidence", rows, err)
				}
			}
			// The eventless seq1 receipt cannot turn a genuinely new seq2
			// change into a require-existing lookup of a nonexistent event.
			changedRequest := dS03PublicWindowRequest(t, o, kind, changed)
			id := dS03RequireACK(t, dS03PublicWindowSendBytes(t, o, kind, changedRequest), ready, 2, "monitor_recorded")
			if got := dS03RequireACK(t, dS03PublicWindowSendBytes(t, o, kind, changedRequest), ready, 2, "monitor_recorded"); got != id {
				t.Fatal("present changed proof was not reused by exact retry")
			}
			rows, err := f.server.playerStore.EnforcementEvidenceAfter(t.Context(), 0, 100)
			if err != nil || len(rows) != 1 || rows[0].ID != id || rows[0].Action != "record_only" {
				t.Fatal("first changed sample after no_change did not leave one record-only proof", rows, err)
			}
			assertMonitorAccountsUntouched(t, f)
		})
	}
}

func TestS09WindowFailedFirstInsertStillAllowsExactRequestAsFirstWrite(t *testing.T) {
	for _, kind := range []string{dS03Window, dS03PublicV2} {
		for _, health := range []bool{false, true} {
			name := kind + "/changed"
			if health {
				name = kind + "/health"
			}
			t.Run(name, func(t *testing.T) {
				f, path := windowFixture(t)
				f.server.config.EnableMemoryWindowV2Monitor = true
				f.server.config.MemoryWindowV2ApprovedCatalogSHA256 = strings.Repeat("c", 64)
				o := dS03Observe(t, f)
				var ready dS03ReadyNotice
				var report, failure string
				status, action := "monitor_recorded", "record_only"
				if health {
					status, action = "monitor_health", "health_only"
				}
				if kind == dS03Window {
					ready = o.ready(t, kind, strings.Repeat("a", 32))
					failure = "qqt_memorywindow_persist_failed"
					report = dS03WindowReport(ready, 1, "ok", "f", "00"+memorywindow.BaselineHex[2:])
					if health {
						report = dS03WindowReport(ready, 1, "profile_unverified", "0", strings.Repeat("0", 32))
					}
				} else {
					qualification := strings.Repeat("c", 64)
					if health {
						qualification = memorywindowv2.ZeroDigest
					}
					ready = dS03PublicV2Ready(t, o, strings.Repeat("a", 32), qualification)
					failure = "qqt_memorywindow_v2_persist_failed"
					report = dS03PublicV2Report(ready, 1, "ok", "1ffff", "00"+memorywindowv2.BaselineHex[2:])
					if health {
						report = dS03PublicV2Report(ready, 1, "profile_unverified", "00000", strings.Repeat("0", 116))
					}
				}
				request := dS03PublicWindowRequest(t, o, kind, report)
				db, err := sql.Open("sqlite", path)
				if err != nil {
					t.Fatal(err)
				}
				defer db.Close()
				denyInsert := func() {
					t.Helper()
					if _, err := db.Exec(`CREATE TRIGGER s09_deny_insert BEFORE INSERT ON enforcement_evidence BEGIN SELECT RAISE(ABORT,'owned_s09_insert_failure'); END`); err != nil {
						t.Fatal(err)
					}
				}
				denyInsert()
				for attempt := 0; attempt < 2; attempt++ {
					reply := dS03PublicWindowSendBytes(t, o, kind, request)
					dS03RequireNoACK(t, reply)
					if reply.result != failure {
						t.Fatal("owned failing insertion did not reach persistence", reply.result)
					}
				}
				rows, err := f.server.playerStore.EnforcementEvidenceAfter(t.Context(), 0, 100)
				if err != nil || len(rows) != 0 {
					t.Fatal("failed first insertion left durable evidence", rows, err)
				}
				if _, err := db.Exec(`DROP TRIGGER s09_deny_insert`); err != nil {
					t.Fatal(err)
				}
				// Reuse the same serialized request and original signed READY.
				// There was no committed seq1 and no consumed health transition.
				id := dS03RequireACK(t, dS03PublicWindowSendBytes(t, o, kind, request), ready, 1, status)
				rows, err = f.server.playerStore.EnforcementEvidenceAfter(t.Context(), 0, 100)
				if err != nil || len(rows) != 1 || rows[0].ID != id || rows[0].Action != action {
					t.Fatal("unconsumed first write could not be retried", rows, err)
				}
				proofBytes := append([]byte(nil), rows[0].Evidence...)
				ordinal := uint64(0)
				if health {
					ordinal = 1
				}
				if kind == dS03Window {
					var audit persistence.MemoryWindowObservationAudit
					if err := json.Unmarshal(proofBytes, &audit); err != nil || audit.HealthOrdinal != ordinal || audit.ActualAction != "none" || audit.ExperienceDebit != 0 {
						t.Fatal("first successful v1 proof consumed the wrong transition or action", audit, err)
					}
				} else {
					var audit persistence.MemoryWindowV2ObservationAudit
					if err := json.Unmarshal(proofBytes, &audit); err != nil || audit.HealthOrdinal != ordinal || audit.ActualAction != "none" || audit.ExperienceDebit != 0 {
						t.Fatal("first successful v2 proof consumed the wrong transition or action", audit, err)
					}
				}
				// A now-known exact retry must validate SELECTed proof without
				// attempting another INSERT (including INSERT OR IGNORE).
				denyInsert()
				if got := dS03RequireACK(t, dS03PublicWindowSendBytes(t, o, kind, request), ready, 1, status); got != id {
					t.Fatal("known present proof did not survive the no-new-insert control")
				}
				rows, err = f.server.playerStore.EnforcementEvidenceAfter(t.Context(), 0, 100)
				if err != nil || len(rows) != 1 || rows[0].ID != id || !bytes.Equal(rows[0].Evidence, proofBytes) {
					t.Fatal("known exact retry changed the original durable proof", rows, err)
				}
				assertMonitorAccountsUntouched(t, f)
			})
		}
	}
}
