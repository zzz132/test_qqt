package probe

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"qqtang/internal/game/memorywindow"
	"qqtang/internal/server/persistence"
)

// This is an independent reproduction request, not a claim that S03 has the
// same flaw. A valid retransmission must ACK; the identical retransmission
// after contradictory durable proof must not use only a socket ACK cache.
func TestDS03CachedACKRechecksDurableProof(t *testing.T) {
	for _, kind := range []string{dS03Window, dS03I15} {
		t.Run(kind, func(t *testing.T) {
			f, path := windowFixture(t)
			o := dS03Observe(t, f)
			ready := o.ready(t, kind, strings.Repeat("a", 32))
			text := dS03WindowReport(ready, 1, "ok", "f", "00"+memorywindow.BaselineHex[2:])
			if kind == dS03I15 {
				values := integrity15OriginalBytes()
				values[0] ^= 1
				text = dS03I15Report(ready, 1, values)
			}
			before, err := f.server.playerStore.Load(t.Context(), f.owner.UIN)
			if err != nil {
				t.Fatal(err)
			}
			firstID := dS03RequireACK(t, o.send(t, kind, text), ready, 1, "monitor_recorded")
			if got := dS03RequireACK(t, o.send(t, kind, text), ready, 1, "monitor_recorded"); got != firstID {
				t.Fatal("valid retry changed its durable event ID")
			}
			rows, err := f.server.playerStore.EnforcementEvidenceAfter(t.Context(), 0, 100)
			if err != nil || len(rows) != 1 || rows[0].ID != firstID || rows[0].Action != "record_only" {
				t.Fatal(rows, err)
			}
			var corrupt []byte
			if kind == dS03Window {
				var proof persistence.MemoryWindowObservationAudit
				if err = json.Unmarshal(rows[0].Evidence, &proof); err != nil || len(proof.Windows) != 4 {
					t.Fatal(err)
				}
				proof.Windows[0].RVA++
				corrupt, err = json.Marshal(proof)
			} else {
				var proof persistence.Integrity15ObservationAudit
				if err = json.Unmarshal(rows[0].Evidence, &proof); err != nil || len(proof.Points) != 15 {
					t.Fatal(err)
				}
				proof.Points[0].RVA++
				corrupt, err = json.Marshal(proof)
			}
			if err != nil {
				t.Fatal(err)
			}
			db, err := sql.Open("sqlite", path) // Existing fixture path is t.TempDir only.
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if _, err = db.Exec(`UPDATE enforcement_evidence SET evidence_json=? WHERE event_id=?`, string(corrupt), firstID); err != nil {
				t.Fatal(err)
			}
			retry := o.send(t, kind, text) // Exact same socket, challenge, sequence and request bytes.
			t.Logf("kind=%s result=%s actual_ACK_count=%d", kind, retry.result, len(dS03ACKs(retry)))
			dS03RequireNoACK(t, retry)
			rows, err = f.server.playerStore.EnforcementEvidenceAfter(t.Context(), 0, 100)
			if err != nil || len(rows) != 1 || rows[0].ID != firstID || !bytes.Equal(rows[0].Evidence, corrupt) {
				t.Fatal("receipt conflict silently repaired/added proof", rows, err)
			}
			after, err := f.server.playerStore.Load(t.Context(), f.owner.UIN)
			if err != nil || !reflect.DeepEqual(before, after) {
				t.Fatal("read-only retransmission changed account", err)
			}
		})
	}
}

func TestDS03FailedHealthCommitDoesNotConsumeBudgetOrdinalOrWireSequence(t *testing.T) {
	f, path := windowFixture(t)
	o := dS03Observe(t, f)
	ready := o.ready(t, dS03Window, strings.Repeat("a", 32))
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(`CREATE TRIGGER d_s03_fail_health BEFORE INSERT ON enforcement_evidence BEGIN SELECT RAISE(ABORT,'owned_synthetic_failure'); END`); err != nil {
		t.Fatal(err)
	}
	pending := dS03WindowReport(ready, 1, "module_unknown", "0", strings.Repeat("0", 32))
	for i := 0; i < 2; i++ {
		r := o.send(t, dS03Window, pending)
		if r.result != "qqt_memorywindow_persist_failed" {
			t.Fatal("commit-failure fixture did not reach the persistence guard", r.result)
		}
		dS03RequireNoACK(t, r)
	}
	rows, err := f.server.playerStore.EnforcementEvidenceAfter(t.Context(), 0, 100)
	if err != nil || len(rows) != 0 {
		t.Fatal("failed commit produced durable evidence", rows, err)
	}
	if _, err = db.Exec(`DROP TRIGGER d_s03_fail_health`); err != nil {
		t.Fatal(err)
	}
	firstID := dS03RequireACK(t, o.send(t, dS03Window, pending), ready, 1, "monitor_health")
	if got := dS03RequireACK(t, o.send(t, dS03Window, pending), ready, 1, "monitor_health"); got != firstID {
		t.Fatal("committed exact retry changed identity")
	}
	rows, err = f.server.playerStore.EnforcementEvidenceAfter(t.Context(), 0, 100)
	if err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	var proof persistence.MemoryWindowObservationAudit
	if err = json.Unmarshal(rows[0].Evidence, &proof); err != nil || proof.HealthOrdinal != 1 || rows[0].Action != "health_only" || proof.ActualAction != "none" || proof.ExperienceDebit != 0 {
		t.Fatal("failed commits consumed a persisted ordinal or changed action", proof, err)
	}
	different := dS03WindowReport(ready, 2, "profile_unverified", "0", strings.Repeat("0", 32))
	r := o.send(t, dS03Window, different)
	if r.result != "qqt_memorywindow_health_rate_limited" {
		t.Error("successful retry did not start the one health budget", r.result)
	}
	dS03RequireNoACK(t, r)
	assertMonitorAccountsUntouched(t, f)
}
