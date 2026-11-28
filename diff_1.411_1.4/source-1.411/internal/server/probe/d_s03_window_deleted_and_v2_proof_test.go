package probe

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"qqtang/internal/game/memorywindow"
	"qqtang/internal/game/memorywindowv2"
	"qqtang/internal/server/persistence"
)

func TestDS03DeletedWindowProofCannotBeRecreatedByExactWireRetry(t *testing.T) {
	for _, kind := range []string{dS03Window, dS03PublicV2} {
		t.Run(kind, func(t *testing.T) {
			f, path := windowFixture(t) // Existing fixture creates only a t.TempDir database.
			f.server.config.EnableMemoryWindowV2Monitor = true
			f.server.config.MemoryWindowV2ApprovedCatalogSHA256 = strings.Repeat("c", 64)
			o := dS03Observe(t, f)
			var ready dS03ReadyNotice
			var text, expectedKind, expectedFailure string
			if kind == dS03Window {
				ready = o.ready(t, dS03Window, strings.Repeat("a", 32))
				text = dS03WindowReport(ready, 1, "ok", "f", "00"+memorywindow.BaselineHex[2:])
				expectedKind, expectedFailure = "memory_window_v1", "qqt_memorywindow_persist_failed"
			} else {
				ready = dS03PublicV2Ready(t, o, strings.Repeat("a", 32), strings.Repeat("c", 64))
				text = dS03PublicV2Report(ready, 1, "ok", "1ffff", "00"+memorywindowv2.BaselineHex[2:])
				expectedKind, expectedFailure = "memory_window_v2", "qqt_memorywindow_v2_persist_failed"
			}
			ownerBefore, err := f.server.playerStore.Load(t.Context(), f.owner.UIN)
			if err != nil {
				t.Fatal(err)
			}
			peerBefore, err := f.server.playerStore.Load(t.Context(), f.peer.UIN)
			if err != nil {
				t.Fatal(err)
			}
			request := dS03PublicWindowRequest(t, o, kind, text)
			firstID := dS03RequireACK(t, dS03PublicWindowSendBytes(t, o, kind, request), ready, 1, "monitor_recorded")
			if got := dS03RequireACK(t, dS03PublicWindowSendBytes(t, o, kind, request), ready, 1, "monitor_recorded"); got != firstID {
				t.Fatal("valid exact retry changed the original durable ID")
			}
			rows, err := f.server.playerStore.EnforcementEvidenceAfter(t.Context(), 0, 100)
			if err != nil || len(rows) != 1 || rows[0].ID != firstID || rows[0].Kind != expectedKind || rows[0].Action != "record_only" {
				t.Fatal("valid-ACK prerequisite did not create the expected one receipt", rows, err)
			}
			db, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			deleted, err := db.Exec(`DELETE FROM enforcement_evidence WHERE event_id=?`, firstID)
			if err != nil {
				t.Fatal(err)
			}
			if count, err := deleted.RowsAffected(); err != nil || count != 1 {
				t.Fatal("owned exact-row deletion prerequisite", count, err)
			}
			// Do not touch READY, auth, cache, grant, request bytes or sequence.
			retry := dS03PublicWindowSendBytes(t, o, kind, request)
			dS03RequireNoACK(t, retry)
			if retry.result != expectedFailure {
				t.Errorf("deleted durable receipt did not reach proof rejection: result=%s", retry.result)
			}
			rows, err = f.server.playerStore.EnforcementEvidenceAfter(t.Context(), 0, 100)
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("kind=%s result=%s actual_ACK_count=%d rows_after_exact_deleted_retry=%d", kind, retry.result, len(dS03ACKs(retry)), len(rows))
			if len(rows) != 0 {
				t.Errorf("same-sequence retry recreated deleted durable evidence: %d rows", len(rows))
			}
			ownerAfter, err := f.server.playerStore.Load(t.Context(), f.owner.UIN)
			if err != nil || !reflect.DeepEqual(ownerBefore, ownerAfter) {
				t.Error("monitor retransmission changed its account", err)
			}
			peerAfter, err := f.server.playerStore.Load(t.Context(), f.peer.UIN)
			if err != nil || !reflect.DeepEqual(peerBefore, peerAfter) {
				t.Error("monitor retransmission changed the other account", err)
			}
			assertMonitorAccountsUntouched(t, f)
		})
	}
}

func TestDS03V2ExactWireRetryRechecksPersistedWindowAndQualification(t *testing.T) {
	for _, field := range []string{"window_width", "window_rva", "qualification"} {
		t.Run(field, func(t *testing.T) {
			f, path := windowFixture(t)
			f.server.config.EnableMemoryWindowV2Monitor = true
			f.server.config.MemoryWindowV2ApprovedCatalogSHA256 = strings.Repeat("c", 64)
			o := dS03Observe(t, f)
			ready := dS03PublicV2Ready(t, o, strings.Repeat("a", 32), strings.Repeat("c", 64))
			request := dS03PublicWindowRequest(t, o, dS03PublicV2, dS03PublicV2Report(ready, 1, "ok", "1ffff", "00"+memorywindowv2.BaselineHex[2:]))
			ownerBefore, err := f.server.playerStore.Load(t.Context(), f.owner.UIN)
			if err != nil {
				t.Fatal(err)
			}
			peerBefore, err := f.server.playerStore.Load(t.Context(), f.peer.UIN)
			if err != nil {
				t.Fatal(err)
			}
			id := dS03RequireACK(t, dS03PublicWindowSendBytes(t, o, dS03PublicV2, request), ready, 1, "monitor_recorded")
			if got := dS03RequireACK(t, dS03PublicWindowSendBytes(t, o, dS03PublicV2, request), ready, 1, "monitor_recorded"); got != id {
				t.Fatal("valid original v2 retransmission changed receipt")
			}
			rows, err := f.server.playerStore.EnforcementEvidenceAfter(t.Context(), 0, 100)
			if err != nil || len(rows) != 1 || rows[0].ID != id || rows[0].Kind != "memory_window_v2" || rows[0].Action != "record_only" {
				t.Fatal(rows, err)
			}
			var proof persistence.MemoryWindowV2ObservationAudit
			if err = json.Unmarshal(rows[0].Evidence, &proof); err != nil || len(proof.Windows) != 17 || proof.QualificationSHA256 != strings.Repeat("c", 64) {
				t.Fatal("expected public v2 audit DTO prerequisite", proof, err)
			}
			switch field {
			case "window_width":
				proof.Windows[0].Width++
			case "window_rva":
				proof.Windows[0].RVA++
			case "qualification":
				proof.QualificationSHA256 = strings.Repeat("d", 64)
			}
			corrupt, err := json.Marshal(proof)
			if err != nil {
				t.Fatal(err)
			}
			db, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			changed, err := db.Exec(`UPDATE enforcement_evidence SET evidence_json=? WHERE event_id=?`, string(corrupt), id)
			if err != nil {
				t.Fatal(err)
			}
			if count, err := changed.RowsAffected(); err != nil || count != 1 {
				t.Fatal("owned exact-row mutation prerequisite", count, err)
			}
			retry := dS03PublicWindowSendBytes(t, o, dS03PublicV2, request)
			dS03RequireNoACK(t, retry)
			if retry.result != "qqt_memorywindow_v2_persist_failed" {
				t.Errorf("contradictory v2 proof did not reach persistence rejection: %s", retry.result)
			}
			rows, err = f.server.playerStore.EnforcementEvidenceAfter(t.Context(), 0, 100)
			if err != nil || len(rows) != 1 || rows[0].ID != id || !bytes.Equal(rows[0].Evidence, corrupt) {
				t.Error("invalid original v2 proof was repaired or duplicated", rows, err)
			}
			ownerAfter, err := f.server.playerStore.Load(t.Context(), f.owner.UIN)
			if err != nil || !reflect.DeepEqual(ownerBefore, ownerAfter) {
				t.Error("failed v2 monitor validation changed its account", err)
			}
			peerAfter, err := f.server.playerStore.Load(t.Context(), f.peer.UIN)
			if err != nil || !reflect.DeepEqual(peerBefore, peerAfter) {
				t.Error("failed v2 monitor validation changed another account", err)
			}
			t.Logf("v2_field=%s result=%s actual_ACK_count=%d", field, retry.result, len(dS03ACKs(retry)))
			assertMonitorAccountsUntouched(t, f)
		})
	}
}
