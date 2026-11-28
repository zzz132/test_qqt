package persistence

// Authored S03 v2 tests. Root must run these on the original isolated SQLite
// fixture; local Go/SQLite/race execution is NOT_RUN.
import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"

	"qqtang/internal/game/memorywindowv2"
)

func windowV2ObservationFixture(t *testing.T) (*PlayerStore, MemoryWindowV2ObservationRequest) {
	t.Helper()
	store, previous := windowObservationFixture(t)
	sample, err := memorywindowv2.ParseSample("ok", "1ffff", memorywindowv2.BaselineHex)
	if err != nil { t.Fatal(err) }
	return store, MemoryWindowV2ObservationRequest{
		UIN: previous.UIN, RoomID: previous.RoomID, GameID: previous.GameID, StageID: previous.StageID,
		ScopeSHA256: previous.ScopeSHA256, BindingSHA256: previous.BindingSHA256,
		ManifestSHA256: memorywindowv2.ManifestSHA256(), ProfileSHA256: memorywindowv2.ProfileSHA256(),
		QualificationSHA256: strings.Repeat("d", 64), Sample: sample, BoundOnline: true,
	}
}

func readWindowV2Proof(t *testing.T, store *PlayerStore, eventID string) string {
	t.Helper()
	var proof string
	if err := store.db.QueryRow(`SELECT evidence_json FROM enforcement_evidence WHERE event_id=?`, eventID).Scan(&proof); err != nil { t.Fatal(err) }
	return proof
}

func writeWindowV2Proof(t *testing.T, store *PlayerStore, eventID string, proof any) {
	t.Helper()
	raw, err := json.Marshal(proof)
	if err != nil { t.Fatal(err) }
	if _, err = store.db.Exec(`UPDATE enforcement_evidence SET evidence_json=? WHERE event_id=?`, string(raw), eventID); err != nil { t.Fatal(err) }
}

func TestS03WindowV2RecordHealthAndCanonicalRetryNeverMutateAccounts(t *testing.T) {
	for _, status := range []string{memorywindowv2.StatusOK, memorywindowv2.StatusModuleUnknown, memorywindowv2.StatusProfileUnverified, memorywindowv2.StatusUnreadable} {
		t.Run(status, func(t *testing.T) {
			store, request := windowV2ObservationFixture(t)
			before, err := store.Load(t.Context(), request.UIN)
			if err != nil { t.Fatal(err) }
			peerBefore, err := store.Load(t.Context(), 2)
			if err != nil { t.Fatal(err) }
			wantStatus, wantAction := "monitor_recorded", "record_only"
			if status == memorywindowv2.StatusOK { request.Sample.Values[0] ^= 1 } else {
				request.Sample = memorywindowv2.Sample{Status: status}
				request.HealthOrdinal = 1
				wantStatus, wantAction = "monitor_health", "health_only"
				if status != memorywindowv2.StatusUnreadable { request.QualificationSHA256 = memorywindowv2.ZeroDigest }
			}
			firstBinding := request.BindingSHA256
			first, err := store.RecordMemoryWindowV2Observation(t.Context(), request)
			if err != nil || !first.Created || first.Status != wantStatus || len(first.EventID) != 64 { t.Fatal(first, err) }
			request.BindingSHA256 = strings.Repeat("c", 64)
			dup, err := store.RecordMemoryWindowV2Observation(t.Context(), request)
			if err != nil || dup.Created || dup.EventID != first.EventID || dup.Status != wantStatus { t.Fatal(dup, err) }
			rows, err := store.EnforcementEvidenceAfter(t.Context(), 0, 100)
			if err != nil || len(rows) != 1 || rows[0].Kind != "memory_window_v2" || rows[0].Action != wantAction { t.Fatal(rows, err) }
			var proof MemoryWindowV2ObservationAudit
			if err = json.Unmarshal(rows[0].Evidence, &proof); err != nil { t.Fatal(err) }
			if proof.SchemaVersion != 2 || proof.Action != wantAction || proof.ActualAction != "none" || proof.ExperienceDebit != 0 ||
				len(proof.Windows) != 17 || len(proof.ValuesHex) != 116 || proof.FirstBindingSHA256 != firstBinding || proof.QualificationSHA256 != request.QualificationSHA256 {
				t.Fatal(proof)
			}
			after, err := store.Load(t.Context(), request.UIN)
			peerAfter, peerErr := store.Load(t.Context(), 2)
			if err != nil || peerErr != nil || !reflect.DeepEqual(before, after) || !reflect.DeepEqual(peerBefore, peerAfter) { t.Fatal("account changed", err, peerErr) }
			var actions int
			if err = store.db.QueryRow(`SELECT count(*) FROM adventure_guard_actions`).Scan(&actions); err != nil || actions != 0 { t.Fatal("legacy penalty action created", actions, err) }
		})
	}
}

func TestS03WindowV2RejectsEveryCorruptHeader(t *testing.T) {
	mutations := []struct { name string; apply func(*MemoryWindowV2ObservationAudit) }{
		{"version", func(p *MemoryWindowV2ObservationAudit) { p.SchemaVersion = 1 }},
		{"uin", func(p *MemoryWindowV2ObservationAudit) { p.UIN++ }},
		{"room", func(p *MemoryWindowV2ObservationAudit) { p.RoomID++ }},
		{"game", func(p *MemoryWindowV2ObservationAudit) { p.GameID++ }},
		{"stage", func(p *MemoryWindowV2ObservationAudit) { p.StageID++ }},
		{"scope", func(p *MemoryWindowV2ObservationAudit) { p.ScopeSHA256 = strings.Repeat("c", 64) }},
		{"first_binding", func(p *MemoryWindowV2ObservationAudit) { p.FirstBindingSHA256 = strings.Repeat("B", 64) }},
		{"manifest", func(p *MemoryWindowV2ObservationAudit) { p.ManifestSHA256 = strings.Repeat("c", 64) }},
		{"profile", func(p *MemoryWindowV2ObservationAudit) { p.ProfileSHA256 = strings.Repeat("c", 64) }},
		{"qualification", func(p *MemoryWindowV2ObservationAudit) { p.QualificationSHA256 = strings.Repeat("c", 64) }},
		{"status", func(p *MemoryWindowV2ObservationAudit) { p.Status = memorywindowv2.StatusModuleUnknown }},
		{"mask", func(p *MemoryWindowV2ObservationAudit) { p.ReadMask = 0 }},
		{"values", func(p *MemoryWindowV2ObservationAudit) { p.ValuesHex = strings.Repeat("0", 116) }},
		{"health_ordinal", func(p *MemoryWindowV2ObservationAudit) { p.HealthOrdinal = 1 }},
		{"windows_missing", func(p *MemoryWindowV2ObservationAudit) { p.Windows = nil }},
		{"window_order", func(p *MemoryWindowV2ObservationAudit) { p.Windows[0], p.Windows[1] = p.Windows[1], p.Windows[0] }},
		{"function", func(p *MemoryWindowV2ObservationAudit) { p.Function = "confirmed cheating" }},
		{"action", func(p *MemoryWindowV2ObservationAudit) { p.Action = "ban_matching_account" }},
		{"actual_action", func(p *MemoryWindowV2ObservationAudit) { p.ActualAction = "ban_matching_account" }},
		{"experience_debit", func(p *MemoryWindowV2ObservationAudit) { p.ExperienceDebit = 1 }},
		{"source_claim", func(p *MemoryWindowV2ObservationAudit) { p.SourceClaim = "remote attestation proved" }},
	}
	for _, mutation := range mutations {
		t.Run(mutation.name, func(t *testing.T) {
			store, request := windowV2ObservationFixture(t)
			request.Sample.Values[0] ^= 1
			first, err := store.RecordMemoryWindowV2Observation(t.Context(), request)
			if err != nil || !first.Created { t.Fatal(first, err) }
			var proof MemoryWindowV2ObservationAudit
			if err = json.Unmarshal([]byte(readWindowV2Proof(t, store, first.EventID)), &proof); err != nil { t.Fatal(err) }
			mutation.apply(&proof)
			writeWindowV2Proof(t, store, first.EventID, proof)
			got, err := store.RecordMemoryWindowV2Observation(t.Context(), request)
			if err == nil || got.EventID != "" || got.Status != "" || got.Created { t.Fatal("corrupt proof acknowledged", got, err) }
		})
	}
}

func TestS03WindowV2AllSeventeenWindowsValidateModuleAndObservedBytes(t *testing.T) {
	for i := 0; i < memorywindowv2.WindowCount; i++ {
		for _, field := range []string{"module", "observed"} {
			t.Run(fmt.Sprintf("window-%d-%s", i, field), func(t *testing.T) {
				store, request := windowV2ObservationFixture(t)
				request.Sample.Values[0] ^= 1
				first, err := store.RecordMemoryWindowV2Observation(t.Context(), request)
				if err != nil || !first.Created { t.Fatal(first, err) }
				var proof MemoryWindowV2ObservationAudit
				if err = json.Unmarshal([]byte(readWindowV2Proof(t, store, first.EventID)), &proof); err != nil { t.Fatal(err) }
				if field == "module" { proof.Windows[i].ModuleID++ } else { proof.Windows[i].ObservedHex = strings.Repeat("0", int(proof.Windows[i].Width)*2) }
				writeWindowV2Proof(t, store, first.EventID, proof)
				got, err := store.RecordMemoryWindowV2Observation(t.Context(), request)
				if err == nil || got.EventID != "" || got.Status != "" || got.Created { t.Fatal("invalid instruction proof accepted", got, err) }
			})
		}
	}
}

func TestS03WindowV2StrictShapeSharedWithA01(t *testing.T) {
	for _, kind := range []string{"missing_version", "duplicate_version", "null_version", "unknown_window_field", "null_readability"} {
		t.Run(kind, func(t *testing.T) {
			store, request := windowV2ObservationFixture(t)
			request.Sample = memorywindowv2.Sample{Status: memorywindowv2.StatusModuleUnknown}
			request.QualificationSHA256 = memorywindowv2.ZeroDigest
			request.HealthOrdinal = 1
			first, err := store.RecordMemoryWindowV2Observation(t.Context(), request)
			if err != nil || !first.Created { t.Fatal(first, err) }
			raw := readWindowV2Proof(t, store, first.EventID)
			mutated := raw
			switch kind {
			case "missing_version": mutated = strings.Replace(raw, `"schema_version":2,`, "", 1)
			case "duplicate_version": mutated = `{"schema_version":2,` + raw[1:]
			case "null_version": mutated = strings.Replace(raw, `"schema_version":2`, `"schema_version":null`, 1)
			case "unknown_window_field": mutated = strings.Replace(raw, `"windows":[{`, `"windows":[{"invented":0,`, 1)
			case "null_readability": mutated = strings.Replace(raw, `"stable_readable":false`, `"stable_readable":null`, 1)
			}
			if mutated == raw { t.Fatal("mutation missed target") }
			if _, err = store.db.Exec(`UPDATE enforcement_evidence SET evidence_json=? WHERE event_id=?`, mutated, first.EventID); err != nil { t.Fatal(err) }
			got, err := store.RecordMemoryWindowV2Observation(t.Context(), request)
			if err == nil || got.EventID != "" || got.Status != "" || got.Created { t.Fatal(got, err) }
		})
	}
}

func TestS03WindowV2EligibilityAndNoChange(t *testing.T) {
	for _, kind := range []string{"baseline", "offline", "zero_uin", "wrong_stage", "bad_manifest", "bad_profile", "bad_qualification", "zero_qualification_ok", "zero_qualification_unreadable", "unknown_with_qualification", "profile_with_qualification", "bad_mask", "health_without_ordinal", "ok_with_ordinal"} {
		t.Run(kind, func(t *testing.T) {
			store, request := windowV2ObservationFixture(t)
			switch kind {
			case "offline": request.BoundOnline = false
			case "zero_uin": request.UIN = 0
			case "wrong_stage": request.StageID = 0
			case "bad_manifest": request.ManifestSHA256 = strings.Repeat("e", 64)
			case "bad_profile": request.ProfileSHA256 = strings.Repeat("e", 64)
			case "bad_qualification": request.QualificationSHA256 = "not-a-digest"
			case "zero_qualification_ok": request.QualificationSHA256 = memorywindowv2.ZeroDigest
			case "zero_qualification_unreadable": request.QualificationSHA256 = memorywindowv2.ZeroDigest; request.Sample = memorywindowv2.Sample{Status: memorywindowv2.StatusUnreadable}; request.HealthOrdinal = 1
			case "unknown_with_qualification": request.Sample = memorywindowv2.Sample{Status: memorywindowv2.StatusModuleUnknown}; request.HealthOrdinal = 1
			case "profile_with_qualification": request.Sample = memorywindowv2.Sample{Status: memorywindowv2.StatusProfileUnverified}; request.HealthOrdinal = 1
			case "bad_mask": request.Sample.Mask |= 1 << 17
			case "health_without_ordinal": request.Sample = memorywindowv2.Sample{Status: memorywindowv2.StatusModuleUnknown}; request.QualificationSHA256 = memorywindowv2.ZeroDigest
			case "ok_with_ordinal": request.HealthOrdinal = 1
			}
			got, err := store.RecordMemoryWindowV2Observation(t.Context(), request)
			if (err == nil) != (kind == "baseline") || got.EventID != "" || got.Created { t.Fatal(kind, got, err) }
			if kind == "baseline" && got.Status != "no_change" { t.Fatal(got) }
			rows, err := store.EnforcementEvidenceAfter(t.Context(), 0, 100)
			if err != nil || len(rows) != 0 { t.Fatal(rows, err) }
		})
	}
}

func TestS03WindowV2GuardRollbackFailureRetryAndConcurrentDistinctBinding(t *testing.T) {
	for _, health := range []bool{false, true} {
		t.Run(fmt.Sprint(health), func(t *testing.T) {
			store, request := windowV2ObservationFixture(t)
			if health { request.Sample = memorywindowv2.Sample{Status: memorywindowv2.StatusProfileUnverified}; request.QualificationSHA256 = memorywindowv2.ZeroDigest; request.HealthOrdinal = 1 } else { request.Sample.Values[30] ^= 1 }
			denied := errors.New("synthetic revoked owner")
			request.BeforeCommit = func() error { return denied }
			got, err := store.RecordMemoryWindowV2Observation(t.Context(), request)
			if !errors.Is(err, denied) || got.EventID != "" || got.Status != "" || got.Created { t.Fatal(got, err) }
			if rows, err := store.EnforcementEvidenceAfter(t.Context(), 0, 100); err != nil || len(rows) != 0 { t.Fatal(rows, err) }
			request.BeforeCommit = nil
			if _, err = store.db.Exec(`CREATE TRIGGER fail_window_v2 BEFORE INSERT ON enforcement_evidence BEGIN SELECT RAISE(ABORT,'synthetic'); END`); err != nil { t.Fatal(err) }
			got, err = store.RecordMemoryWindowV2Observation(t.Context(), request)
			if err == nil || got.EventID != "" || got.Status != "" || got.Created { t.Fatal("failed insert acknowledged", got, err) }
			if _, err = store.db.Exec(`DROP TRIGGER fail_window_v2`); err != nil { t.Fatal(err) }
			type result struct { receipt MemoryWindowObservationReceipt; err error }
			out := make(chan result, 8); start := make(chan struct{}); var wg sync.WaitGroup
			for i := 0; i < 8; i++ {
				wg.Add(1)
				go func(index int) { defer wg.Done(); r := request; r.BindingSHA256 = fmt.Sprintf("%064x", index+1); <-start; receipt, err := store.RecordMemoryWindowV2Observation(t.Context(), r); out <- result{receipt, err} }(i)
			}
			close(start); wg.Wait(); close(out)
			created := 0; id := ""
			for item := range out {
				if item.err != nil || item.receipt.EventID == "" { t.Fatal(item) }
				if item.receipt.Created { created++ }
				if id == "" { id = item.receipt.EventID } else if id != item.receipt.EventID { t.Fatal(id, item.receipt.EventID) }
			}
			if rows, err := store.EnforcementEvidenceAfter(t.Context(), 0, 100); err != nil || len(rows) != 1 || created != 1 { t.Fatal(rows, created, err) }
			request.BeforeCommit = func() error { return denied }
			got, err = store.RecordMemoryWindowV2Observation(t.Context(), request)
			if !errors.Is(err, denied) || got.EventID != "" || got.Status != "" || got.Created { t.Fatal("duplicate ignored guard", got, err) }
		})
	}
}

func TestS03WindowV2QualificationAndProtocolVersionBelongToIdentity(t *testing.T) {
	store, request := windowV2ObservationFixture(t)
	request.Sample.Values[0] ^= 1
	first, err := store.RecordMemoryWindowV2Observation(t.Context(), request)
	if err != nil || !first.Created { t.Fatal(first, err) }
	request.QualificationSHA256 = strings.Repeat("e", 64)
	second, err := store.RecordMemoryWindowV2Observation(t.Context(), request)
	if err != nil || !second.Created || second.EventID == first.EventID { t.Fatal(second, err) }
	var proof MemoryWindowV2ObservationAudit
	if err = json.Unmarshal([]byte(readWindowV2Proof(t, store, first.EventID)), &proof); err != nil { t.Fatal(err) }
	if proof.QualificationSHA256 != strings.Repeat("d", 64) || proof.SchemaVersion != 2 { t.Fatal(proof) }
	// Existing v1 writer, identity and direct policy remain independent.
	_, legacy := windowObservationFixture(t)
	legacy.Sample.Values[0] ^= 1
	v1, err := store.RecordMemoryWindowObservation(t.Context(), legacy)
	if err != nil || !v1.Created || v1.EventID == first.EventID || v1.EventID == second.EventID { t.Fatal(v1, err) }
	rows, err := store.EnforcementEvidenceAfter(t.Context(), 0, 100)
	if err != nil || len(rows) != 3 || rows[0].Kind != "memory_window_v2" || rows[1].Kind != "memory_window_v2" || rows[2].Kind != "memory_window_v1" { t.Fatal(rows, err) }
}
