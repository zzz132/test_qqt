package persistence

import (
	"encoding/json"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"qqtang/internal/game/clientintegrity15"
)

func observationRequest(request Integrity15BanRequest) Integrity15ObservationRequest {
	return Integrity15ObservationRequest{UIN:request.UIN,RoomID:request.RoomID,GameID:request.GameID,StageID:request.StageID,
		BindingSHA256:request.BindingSHA256,ScopeSHA256:strings.Repeat("c",64),ManifestSHA256:request.ManifestSHA256,
		Modules:request.Modules,Readings:request.Readings,BoundOnline:request.BoundOnline}
}

func TestIntegrity15MonitorCommitsEvidenceOnlyAndDeduplicatesCanonicalChanges(t *testing.T) {
	store, original := integrity15Store(t) // A new t.TempDir SQLite, never a live DB.
	request := observationRequest(original)
	before, err := store.Load(t.Context(), request.UIN)
	if err != nil {
		t.Fatal(err)
	}
	peerBefore, err := store.Load(t.Context(), 2)
	if err != nil {
		t.Fatal(err)
	}
	request.Readings[0].Actual ^= 1
	first, err := store.RecordIntegrity15Observation(t.Context(), request)
	if err != nil || !first.Created || first.Confirmed != 1 || len(first.EventID) != 64 {
		t.Fatal(first, err)
	}
	// Evaluation canonicalizes point order; unverified point8 is background.
	request.Readings[7].Actual ^= 0xff
	for i, j := 0, len(request.Readings)-1; i < j; i, j = i+1, j-1 {
		request.Readings[i], request.Readings[j] = request.Readings[j], request.Readings[i]
	}
	duplicate, err := store.RecordIntegrity15Observation(t.Context(), request)
	if err != nil || duplicate.Created || duplicate.EventID != first.EventID {
		t.Fatal("same canonical confirmed evidence was not idempotent", duplicate, err)
	}
	events, err := store.EnforcementEvidenceAfter(t.Context(), 0, 100)
	if err != nil || len(events) != 1 || events[0].Action != "record_only" || events[0].Kind != "integrity15" || events[0].At == "" {
		t.Fatal(events, err)
	}
	var audit Integrity15ObservationAudit
	if err = json.Unmarshal(events[0].Evidence, &audit); err != nil || audit.Action != "record_only" || audit.ExperienceDebit != 0 ||
		audit.UIN != request.UIN || audit.GameID != request.GameID || audit.StageID != request.StageID || audit.RoomID != request.RoomID ||
		audit.BindingSHA256 != request.BindingSHA256 || audit.ScopeSHA256 != request.ScopeSHA256 || audit.ManifestSHA256 != request.ManifestSHA256 ||
		len(audit.Modules) != 2 || len(audit.Points) != 15 || audit.Points[7].Verdict != clientintegrity15.UnverifiedData {
		t.Fatal("record-only evidence lost its full scope/baseline/actual action", audit, err)
	}
	after, err := store.Load(t.Context(), request.UIN)
	peerAfter, peerErr := store.Load(t.Context(), 2)
	if err != nil || peerErr != nil || !reflect.DeepEqual(before, after) || !reflect.DeepEqual(peerBefore, peerAfter) {
		t.Fatal("evidence-only writer mutated an account", err, peerErr)
	}
	var actions int
	if err = store.db.QueryRow(`SELECT count(*) FROM adventure_guard_actions`).Scan(&actions); err != nil || actions != 0 {
		t.Fatal("monitor created a legacy moderation action", actions, err)
	}
}

func TestIntegrity15MonitorNonProofAndMalformedInputNeverCreateChanges(t *testing.T) {
	for _, kind := range []string{"unchanged", "point8", "unreadable", "unknown_module", "unknown_manifest", "offline", "bad_binding", "missing_point", "duplicate_point", "foreign_point", "zero_uin", "bad_stage"} {
		t.Run(kind, func(t *testing.T) {
			store, original := integrity15Store(t)
			request := observationRequest(original)
			wantError := false
			switch kind {
			case "point8":
				request.Readings[7].Actual ^= 0xff
			case "unreadable":
				request.Readings[0].Actual ^= 1
				request.Readings[0].Readable = false
			case "unknown_module":
				request.Readings[0].Actual ^= 1
				request.Modules[0].SHA256 = strings.Repeat("b", 64)
			case "unknown_manifest":
				request.Readings[0].Actual ^= 1
				request.ManifestSHA256 = strings.Repeat("b", 64)
			case "offline":
				request.Readings[0].Actual ^= 1
				request.BoundOnline = false
			case "bad_binding":
				request.BindingSHA256, wantError = strings.Repeat("z", 64), true
			case "missing_point":
				request.Readings, wantError = request.Readings[:14], true
			case "duplicate_point":
				request.Readings[14].PointID, wantError = 1, true
			case "foreign_point":
				request.Readings[14].PointID, wantError = 16, true
			case "zero_uin":
				request.UIN, wantError = 0, true
			case "bad_stage":
				request.StageID, wantError = 0, true
			}
			receipt, err := store.RecordIntegrity15Observation(t.Context(), request)
			if (err != nil) != wantError || receipt.Created || receipt.EventID != "" || receipt.Confirmed != 0 {
				t.Fatal("non-proof became a confirmed monitor event", receipt, err)
			}
			events, err := store.EnforcementEvidenceAfter(t.Context(), 0, 100)
			if err != nil || len(events) != 0 {
				t.Fatal("health/invalid data mislabeled as a change", events, err)
			}
		})
	}
}

func TestIntegrity15MonitorWriteFailureAndConcurrentRetryCommitOnce(t *testing.T) {
	store, original := integrity15Store(t)
	request := observationRequest(original)
	request.Readings[0].Actual ^= 1
	if _, err := store.db.Exec(`CREATE TRIGGER fail_monitor BEFORE INSERT ON enforcement_evidence BEGIN SELECT RAISE(ABORT,'synthetic-monitor-failure'); END`); err != nil {
		t.Fatal(err)
	}
	if receipt, err := store.RecordIntegrity15Observation(t.Context(), request); err == nil || receipt.Created || receipt.EventID != "" {
		t.Fatal("failed transaction returned a durable receipt", receipt, err)
	}
	if events, err := store.EnforcementEvidenceAfter(t.Context(), 0, 100); err != nil || len(events) != 0 {
		t.Fatal("failed transaction left evidence", events, err)
	}
	if _, err := store.db.Exec(`DROP TRIGGER fail_monitor`); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var created atomic.Int32
	errors := make(chan error, 16)
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			receipt, err := store.RecordIntegrity15Observation(t.Context(), request)
			if receipt.Created {
				created.Add(1)
			}
			errors <- err
		}()
	}
	wg.Wait()
	close(errors)
	for err := range errors {
		if err != nil {
			t.Fatal(err)
		}
	}
	events, err := store.EnforcementEvidenceAfter(t.Context(), 0, 100)
	if err != nil || created.Load() != 1 || len(events) != 1 {
		t.Fatal("concurrent monitor writes duplicated GM records", created.Load(), events, err)
	}
	if _, err = store.db.Exec(`UPDATE enforcement_evidence SET action='ban_matching_account' WHERE event_id=?`, events[0].ID); err != nil {
		t.Fatal(err)
	}
	if receipt, err := store.RecordIntegrity15Observation(t.Context(), request); err == nil || receipt.EventID != "" {
		t.Fatal("wrong stored action accepted as a monitor ACK", receipt, err)
	}
}

func TestIntegrity15MonitorIdentityNeverConsumesLegacyBanTombstone(t *testing.T) {
	store, request := integrity15Store(t)
	request.Readings[0].Actual ^= 1
	monitor, err := store.RecordIntegrity15Observation(t.Context(), observationRequest(request))
	if err != nil || !monitor.Created {
		t.Fatal(monitor, err)
	}
	ban, err := store.ApplyIntegrity15Ban(t.Context(), request)
	if err != nil || !ban.Applied || ban.EventID == monitor.EventID {
		t.Fatal("monitor reused or prevented the explicit legacy ban identity", monitor, ban, err)
	}
	if err = store.OverrideAdventureGuardBan(t.Context(), request.UIN, 0, ""); err != nil {
		t.Fatal(err)
	}
	if duplicate, err := store.ApplyIntegrity15Ban(t.Context(), request); err != nil || duplicate.Applied || duplicate.EventID != ban.EventID {
		t.Fatal("original GM-clear tombstone behavior changed", duplicate, err)
	}
	if duplicate, err := store.RecordIntegrity15Observation(t.Context(), observationRequest(request)); err != nil || duplicate.Created || duplicate.EventID != monitor.EventID {
		t.Fatal("legacy action changed monitor identity", duplicate, err)
	}
}
