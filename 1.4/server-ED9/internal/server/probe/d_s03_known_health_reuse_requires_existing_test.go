package probe

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"qqtang/internal/game/memorywindowv2"
	"qqtang/internal/server/persistence"
)

// Unlike an exact socket duplicate, the final request uses a new signed READY
// challenge and seq1. Its trusted login has already ACKed this health state.
// No clock, budget, binding, sequence, cache or grant field is read or written.
func TestDS03KnownHealthReceiptReuseCannotRecreateDeletedProofAcrossProducer(t *testing.T) {
	for _, kind := range []string{dS03Window, dS03PublicV2} {
		t.Run(kind, func(t *testing.T) {
			f, path := windowFixture(t)
			f.server.config.EnableMemoryWindowV2Monitor = true
			f.server.config.MemoryWindowV2ApprovedCatalogSHA256 = strings.Repeat("c", 64)
			o := dS03Observe(t, f)
			security := f.owner.adventureSecurity.Load()
			if security == nil {
				t.Fatal("original synthetic authenticated login prerequisite")
			}
			identity, replay := security.identity, security.replay
			assertSameGrant := func() {
				t.Helper()
				if o.f.owner.adventureSecurity.Load() != security || security.identity != identity || security.replay != replay {
					t.Fatal("fixture changed the trusted login/key while replacing producer")
				}
			}
			readyFor := func(producer string) dS03ReadyNotice {
				t.Helper()
				assertSameGrant()
				if kind == dS03Window {
					return o.ready(t, kind, producer)
				}
				return dS03PublicV2Ready(t, o, producer, memorywindowv2.ZeroDigest)
			}
			healthRequest := func(ready dS03ReadyNotice) []byte {
				text := dS03WindowReport(ready, 1, "profile_unverified", "0", strings.Repeat("0", 32))
				if kind == dS03PublicV2 {
					text = dS03PublicV2Report(ready, 1, "profile_unverified", "00000", strings.Repeat("0", 116))
				}
				return dS03PublicWindowRequest(t, o, kind, text)
			}
			ownerBefore, err := f.server.playerStore.Load(t.Context(), f.owner.UIN)
			if err != nil {
				t.Fatal(err)
			}
			peerBefore, err := f.server.playerStore.Load(t.Context(), f.peer.UIN)
			if err != nil {
				t.Fatal(err)
			}
			firstReady := readyFor(strings.Repeat("a", 32))
			id := dS03RequireACK(t, dS03PublicWindowSendBytes(t, o, kind, healthRequest(firstReady)), firstReady, 1, "monitor_health")
			rows, err := f.server.playerStore.EnforcementEvidenceAfter(t.Context(), 0, 100)
			if err != nil || len(rows) != 1 || rows[0].ID != id || rows[0].Action != "health_only" {
				t.Fatal("original health ACK/receipt prerequisite", rows, err)
			}
			originalProof := append([]byte(nil), rows[0].Evidence...)
			if kind == dS03Window {
				var proof persistence.MemoryWindowObservationAudit
				if err := json.Unmarshal(originalProof, &proof); err != nil || proof.HealthOrdinal != 1 || proof.ActualAction != "none" || proof.ExperienceDebit != 0 {
					t.Fatal("original public v1 health audit prerequisite", proof, err)
				}
			} else {
				var proof persistence.MemoryWindowV2ObservationAudit
				if err := json.Unmarshal(originalProof, &proof); err != nil || proof.HealthOrdinal != 1 || proof.QualificationSHA256 != memorywindowv2.ZeroDigest || proof.ActualAction != "none" || proof.ExperienceDebit != 0 {
					t.Fatal("original public v2 health audit prerequisite", proof, err)
				}
			}

			// Mandatory positive: producer rotation itself is legal and reuses
			// the first full proof/ID; a rate-limited or new event is not success.
			secondReady := readyFor(strings.Repeat("b", 32))
			if secondReady.challenge == firstReady.challenge {
				t.Fatal("producer replacement did not issue a fresh public challenge")
			}
			second := dS03PublicWindowSendBytes(t, o, kind, healthRequest(secondReady))
			if got := dS03RequireACK(t, second, secondReady, 1, "monitor_health"); got != id {
				t.Fatal("valid new producer did not reuse the original health ID")
			}
			rows, err = f.server.playerStore.EnforcementEvidenceAfter(t.Context(), 0, 100)
			if err != nil || len(rows) != 1 || rows[0].ID != id || !bytes.Equal(rows[0].Evidence, originalProof) {
				t.Fatal("valid new producer rewrote first health proof/ordinal/binding", rows, err)
			}
			db, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			deleted, err := db.Exec(`DELETE FROM enforcement_evidence WHERE event_id=?`, id)
			if err != nil {
				t.Fatal(err)
			}
			if count, err := deleted.RowsAffected(); err != nil || count != 1 {
				t.Fatal("owned known health row deletion prerequisite", count, err)
			}
			thirdReady := readyFor(strings.Repeat("c", 32))
			if thirdReady.challenge == secondReady.challenge {
				t.Fatal("third producer did not create a new public READY lifetime")
			}
			assertSameGrant()
			third := dS03PublicWindowSendBytes(t, o, kind, healthRequest(thirdReady))
			dS03RequireNoACK(t, third)
			wantFailure := "qqt_memorywindow_persist_failed"
			if kind == dS03PublicV2 {
				wantFailure = "qqt_memorywindow_v2_persist_failed"
			}
			if third.result != wantFailure {
				t.Errorf("known health reuse did not reject missing durable proof: result=%s", third.result)
			}
			rows, err = f.server.playerStore.EnforcementEvidenceAfter(t.Context(), 0, 100)
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("kind=%s valid_new_producer_ACKs=%d missing_health_new_producer_result=%s actual_ACK_count=%d rows_after=%d", kind, len(dS03ACKs(second)), third.result, len(dS03ACKs(third)), len(rows))
			if len(rows) != 0 {
				t.Errorf("known health state recreated its missing first proof through new producer: %d rows", len(rows))
			}
			ownerAfter, err := f.server.playerStore.Load(t.Context(), f.owner.UIN)
			if err != nil || !reflect.DeepEqual(ownerBefore, ownerAfter) {
				t.Error("health reuse changed its account", err)
			}
			peerAfter, err := f.server.playerStore.Load(t.Context(), f.peer.UIN)
			if err != nil || !reflect.DeepEqual(peerBefore, peerAfter) {
				t.Error("health reuse changed another account", err)
			}
			assertSameGrant()
			assertMonitorAccountsUntouched(t, f)
		})
	}
}
