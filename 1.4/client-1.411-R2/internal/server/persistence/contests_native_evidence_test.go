package persistence

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"qqtang/internal/game/contests"
)

const syntheticNativeManifest = "be6e810fb93b70349f0709b51972cd815b338e68a4f28cb8e729d6903b2b6ccc"

func nativePersistenceRun(id int, uin uint32, at time.Time) contests.Result {
	r := contestFixture(id, uin, contests.Speedrun, at)
	r.RuleVersion, r.ReplayRequirement = contests.CurrentRuleVersion, contests.ReplayEvidenceNativeMatchV1
	return r
}

func nativePersistenceFinish(t *testing.T, store *PlayerStore, r contests.Result) contests.Result {
	t.Helper()
	if _, err := store.StartContest(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	finished, err := store.FinishContest(t.Context(), r.ID, ContestFinish{Status: "cleared", ElapsedMS: 120000, CurrentMapID: 1602, ClearedStages: 2,
		InformationComplete: true, ServerDataStatus: "failed"}, r.StartedAt.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	return finished
}

// Synthetic trusted verifier fixture only. These tests do NOT implement or
// authenticate real native capture, read real recordings, or prove playback.
func nativePersistenceReport(t *testing.T, r contests.Result) contests.NativeEvidenceReport {
	t.Helper()
	binding, err := contests.SnapshotNativeRunBinding(r)
	if err != nil {
		t.Fatal(err)
	}
	return contests.NativeEvidenceReport{Run: binding, SourceVersion: contests.NativeMatchEvidenceSourceV1, ManifestSHA256: syntheticNativeManifest,
		Source: contests.NativeSourceUploaded, Playback: contests.NativePlaybackUnavailable, Verification: contests.NativeVerificationComplete}
}

func nativeMustExec(t *testing.T, store *PlayerStore, q string, args ...any) {
	t.Helper()
	if _, err := store.db.ExecContext(t.Context(), q, args...); err != nil {
		t.Fatal(err)
	}
}

func nativeReadRaw(t *testing.T, store *PlayerStore, id string) string {
	t.Helper()
	var raw string
	if err := store.db.QueryRow(`SELECT result_json FROM contest_runs WHERE id=?`, id).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	return raw
}

func nativeScoreSnapshot(t *testing.T, store *PlayerStore) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, table := range []string{"contest_runs", "contest_selected_results", "contest_historical_scores", "contest_best_candidates", "contest_reward_days", "contest_courage_bonuses"} {
		rows, err := store.db.Query(`SELECT * FROM ` + table + ` ORDER BY rowid`)
		if err != nil {
			t.Fatal(err)
		}
		cols, err := rows.Columns()
		if err != nil {
			rows.Close()
			t.Fatal(err)
		}
		var all [][]any
		for rows.Next() {
			values := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for i := range values {
				ptrs[i] = &values[i]
			}
			if err = rows.Scan(ptrs...); err != nil {
				rows.Close()
				t.Fatal(err)
			}
			all = append(all, values)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			t.Fatal(err)
		}
		encoded, err := json.Marshal(all)
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(encoded)
		out[table] = hex.EncodeToString(sum[:])
	}
	return out
}

func nativeRegister(t *testing.T, store *PlayerStore, r contests.Result) {
	t.Helper()
	again, err := store.RegisterContestNativeManifestFromTrustedRepository(t.Context(), r.UIN, r.ID, syntheticNativeManifest)
	if err != nil || again {
		t.Fatalf("first registration %t %v", again, err)
	}
}

func TestContestNativePersistenceStartAtomicFreezeAndDowngrade(t *testing.T) {
	store := newRankingTestStore(t)
	saveRankingTestProfile(t, store, 2, 0, 0)
	now := time.Date(2026, 10, 24, 1, 0, 0, 0, time.UTC)
	r := nativePersistenceRun(1, 2, now)
	nativeMustExec(t, store, `CREATE TRIGGER fixture_freeze_failure BEFORE INSERT ON contest_replay_contracts BEGIN SELECT RAISE(ABORT,'fixture rollback'); END`)
	if _, err := store.StartContest(t.Context(), r); err == nil {
		t.Fatal("freeze insertion failure accepted")
	}
	if contestTableCount(t, store, "contest_runs") != 0 || contestTableCount(t, store, "contest_replay_contracts") != 0 {
		t.Fatal("failed freeze consumed run/attempt")
	}
	nativeMustExec(t, store, `DROP TRIGGER fixture_freeze_failure`)
	used, err := store.StartContest(t.Context(), r)
	if err != nil || used != 1 {
		t.Fatalf("retry %d %v", used, err)
	}
	var requirement, identity string
	if err = store.db.QueryRow(`SELECT requirement,identity_json FROM contest_replay_contracts WHERE run_id=?`, r.ID).Scan(&requirement, &identity); err != nil {
		t.Fatal(err)
	}
	if requirement != string(contests.ReplayEvidenceNativeMatchV1) || !strings.Contains(identity, `"AttemptDay":"2026-10-24"`) {
		t.Fatal("creation freeze absent/un-normalized")
	}
	if _, err = store.db.Exec(`UPDATE contest_replay_contracts SET requirement='legacy' WHERE run_id=?`, r.ID); err == nil {
		t.Fatal("SQL identity update was not blocked")
	}
	original := nativeReadRaw(t, store, r.ID)
	for _, req := range []contests.ReplayEvidenceRequirement{"", contests.ReplayEvidenceLegacy} {
		var changed contests.Result
		if err = json.Unmarshal([]byte(original), &changed); err != nil {
			t.Fatal(err)
		}
		changed.ReplayRequirement = req
		encoded, _ := json.Marshal(changed)
		nativeMustExec(t, store, `UPDATE contest_runs SET result_json=? WHERE id=?`, string(encoded), r.ID)
		if _, err = store.ContestReplayEvidenceDecision(t.Context(), 2, r.ID); !errors.Is(err, ErrContestReplayContractMismatch) {
			t.Fatalf("downgrade escaped independent freeze: %v", err)
		}
	}
	// Deleting both a native contract and the mutable field cannot turn this
	// post-cutover run into one of the independently whitelisted old records.
	nativeMustExec(t, store, `DELETE FROM contest_replay_contracts WHERE run_id=?`, r.ID)
	if _, err = store.ContestReplayEvidenceDecision(t.Context(), 2, r.ID); !errors.Is(err, ErrContestReplayContractMissing) {
		t.Fatalf("missing native freeze became legacy: %v", err)
	}
	if contestTableCount(t, store, "contest_replay_legacy_runs") != 0 {
		t.Fatal("lookup filled legacy allowlist")
	}
}

func TestContestNativePersistenceOneTimeLegacyCutover(t *testing.T) {
	store := newRankingTestStore(t)
	saveRankingTestProfile(t, store, 2, 0, 0)
	saveRankingTestProfile(t, store, 3, 0, 0)
	// Own disposable DB only: recreate the exact pre-feature table state.
	for _, name := range []string{"contest_native_evidence", "contest_replay_contracts", "contest_replay_legacy_runs", "contest_replay_cutover"} {
		nativeMustExec(t, store, `DROP TABLE `+name)
	}
	insertOld := func(id int, uin uint32, req contests.ReplayEvidenceRequirement) {
		r := contestFixture(id, uin, contests.Speedrun, time.Date(2026, 10, 23, 1, 0, 0, 0, time.UTC))
		r.AttemptDay = ContestDay(r.StartedAt)
		r.ReplayRequirement = req
		r.Status, r.FinishedAt, r.ResultDay, r.ElapsedMS, r.InformationComplete = "cleared", r.StartedAt.Add(time.Minute), r.AttemptDay, 60000, true
		encoded, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		nativeMustExec(t, store, `INSERT INTO contest_runs(id,uin,kind,map_id,attempt_day,status,started_utc,result_json,metadata_json) VALUES(?,?,?,?,?,?,?,?,?)`, r.ID, r.UIN, string(r.Kind), r.MapID, r.AttemptDay, r.Status, r.StartedAt.UTC().Format(time.RFC3339Nano), string(encoded), string(r.Metadata))
	}
	insertOld(1, 2, "")
	insertOld(2, 3, contests.ReplayEvidenceNativeMatchV1)
	insertOld(4, 3, contests.ReplayEvidenceLegacy)
	migrate := func() {
		tx, err := store.db.BeginTx(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		if err = normalizeContestsTx(t.Context(), tx); err != nil {
			t.Fatal(err)
		}
		if err = tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	// A genuine first migration creates every replay table and freezes its
	// snapshot inside the caller transaction. Roll it back in full, including
	// the newly created schema, then retry the same pre-feature boundary.
	firstTx, err := store.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = normalizeContestsTx(t.Context(), firstTx); err != nil {
		firstTx.Rollback()
		t.Fatal(err)
	}
	var pending int
	if err = firstTx.QueryRow(`SELECT count(*) FROM contest_replay_legacy_runs`).Scan(&pending); err != nil || pending != 2 {
		firstTx.Rollback()
		t.Fatalf("initial in-transaction allowlist %d %v", pending, err)
	}
	if err = firstTx.Rollback(); err != nil {
		t.Fatal(err)
	}
	var replayObjects int
	if err = store.db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE name LIKE 'contest_replay_%' OR name IN ('contest_native_evidence','contest_native_evidence_immutable')`).Scan(&replayObjects); err != nil {
		t.Fatal(err)
	}
	if replayObjects != 0 {
		t.Fatal("rolled-back first migration retained partial schema or marker")
	}
	migrate()
	oldID := fmt.Sprintf("%032x", 1)
	nativeID := fmt.Sprintf("%032x", 2)
	if contestTableCount(t, store, "contest_replay_legacy_runs") != 2 {
		t.Fatal("cutover included native or omitted legacy")
	}
	d, err := store.ContestReplayEvidenceDecision(t.Context(), 2, oldID)
	if err != nil || !d.LegacyRules {
		t.Fatalf("true old legacy denied: %+v %v", d, err)
	}
	if _, err = store.ContestReplayEvidenceDecision(t.Context(), 3, nativeID); !errors.Is(err, ErrContestReplayContractMissing) {
		t.Fatal("old native without freeze was allowed")
	}
	// A missing new contract cannot be blessed on subsequent startup/migration.
	insertOld(3, 2, "")
	migrate()
	if _, err = store.ContestReplayEvidenceDecision(t.Context(), 2, fmt.Sprintf("%032x", 3)); !errors.Is(err, ErrContestReplayContractMissing) {
		t.Fatalf("repeated migration backfilled new legacy: %v", err)
	}
	if contestTableCount(t, store, "contest_replay_legacy_runs") != 2 {
		t.Fatal("one-time allowlist grew")
	}
	if _, err = store.ContestReplayEvidenceDecision(t.Context(), 3, oldID); !errors.Is(err, ErrContestReplayContractMismatch) {
		t.Fatal("cross-owner legacy read allowed")
	}
	var originalMetadata string
	if err = store.db.QueryRow(`SELECT metadata_json FROM contest_runs WHERE id=?`, oldID).Scan(&originalMetadata); err != nil {
		t.Fatal(err)
	}
	nativeMustExec(t, store, `UPDATE contest_runs SET metadata_json=? WHERE id=?`, originalMetadata+" ", oldID)
	if _, err = store.ContestReplayEvidenceDecision(t.Context(), 2, oldID); !errors.Is(err, ErrContestReplayContractMismatch) {
		t.Fatal("historical metadata bytes drift was ignored")
	}
	nativeMustExec(t, store, `UPDATE contest_runs SET metadata_json=? WHERE id=?`, originalMetadata, oldID)
	if d, err = store.ContestReplayEvidenceDecision(t.Context(), 2, oldID); err != nil || !d.LegacyRules {
		t.Fatal("original historical bytes no longer legal")
	}
}

func TestContestNativePersistenceExactMetadataBytesFrozen(t *testing.T) {
	store := newRankingTestStore(t)
	saveRankingTestProfile(t, store, 2, 0, 0)
	r := nativePersistenceFinish(t, store, nativePersistenceRun(1, 2, time.Date(2026, 10, 24, 5, 0, 0, 0, time.UTC)))
	nativeRegister(t, store, r)
	report := nativePersistenceReport(t, r)
	if _, err := store.AttachContestNativeEvidenceFromTrustedVerifier(t.Context(), 2, r.ID, report, r.FinishedAt); err != nil {
		t.Fatal(err)
	}
	var original, frozen string
	if err := store.db.QueryRow(`SELECT r.metadata_json,c.metadata_sha256 FROM contest_runs r JOIN contest_replay_contracts c ON c.run_id=r.id WHERE r.id=?`, r.ID).Scan(&original, &frozen); err != nil {
		t.Fatal(err)
	}
	if frozen != contestNativeSHA(original) {
		t.Fatal("initial metadata hash differs from actual inserted bytes")
	}
	changed := original + " " // Still valid, semantically identical JSON, different original bytes.
	if !json.Valid([]byte(changed)) || contestNativeSHA(changed) == frozen {
		t.Fatal("byte-only fixture not distinct")
	}
	raw := nativeReadRaw(t, store, r.ID)
	nativeMustExec(t, store, `UPDATE contest_runs SET metadata_json=? WHERE id=?`, changed, r.ID)
	if _, err := store.ContestReplayEvidenceDecision(t.Context(), 2, r.ID); !errors.Is(err, ErrContestReplayContractMismatch) {
		t.Fatal("metadata changed after attachment was accepted")
	}
	if _, err := store.RegisterContestNativeManifestFromTrustedRepository(t.Context(), 2, r.ID, syntheticNativeManifest); !errors.Is(err, ErrContestReplayContractMismatch) {
		t.Fatal("registration ignored metadata drift")
	}
	if _, err := store.AttachContestNativeEvidenceFromTrustedVerifier(t.Context(), 2, r.ID, report, r.FinishedAt); !errors.Is(err, ErrContestReplayContractMismatch) {
		t.Fatal("idempotent retry ignored metadata drift")
	}
	if raw != nativeReadRaw(t, store, r.ID) {
		t.Fatal("rejection rewrote result JSON")
	}
	nativeMustExec(t, store, `UPDATE contest_runs SET metadata_json=? WHERE id=?`, original, r.ID)
	if d, err := store.ContestReplayEvidenceDecision(t.Context(), 2, r.ID); err != nil || !d.AllowRanking {
		t.Fatal("exact original metadata restore failed")
	}
}

func TestContestNativePersistenceLateAttachImmutableAcrossDaysAndReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "synthetic-native.sqlite")
	store, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { store.Close() }()
	saveRankingTestProfile(t, store, 2, 0, 0)
	r := nativePersistenceRun(1, 2, time.Date(2026, 10, 24, 15, 59, 0, 0, time.UTC))
	r = nativePersistenceFinish(t, store, r)
	if r.AttemptDay != "2026-10-24" || r.ResultDay != "2026-10-25" {
		t.Fatal("cross-day fixture invalid")
	}
	if err = store.SelectContest(t.Context(), 2, r.ID, r.FinishedAt); err != nil {
		t.Fatal(err)
	}
	nativeMustExec(t, store, `INSERT INTO contest_reward_days(day,sealed_utc) VALUES('2026-10-26','2026-10-25T16:00:00Z')`)
	nativeMustExec(t, store, `INSERT INTO contest_courage_bonuses(day,uin,percent) VALUES('2026-10-26',2,0)`)
	before := nativeScoreSnapshot(t, store)
	raw := nativeReadRaw(t, store, r.ID)
	report := nativePersistenceReport(t, r)
	if _, err = store.AttachContestNativeEvidenceFromTrustedVerifier(t.Context(), 2, r.ID, report, r.FinishedAt.Add(48*time.Hour)); !errors.Is(err, ErrContestNativeManifestConflict) {
		t.Fatalf("report self-pinned missing manifest: %v", err)
	}
	nativeRegister(t, store, r)
	receipt, err := store.AttachContestNativeEvidenceFromTrustedVerifier(t.Context(), 2, r.ID, report, r.FinishedAt.Add(48*time.Hour))
	if err != nil || receipt.AlreadyAttached || !receipt.Decision.AllowRanking || receipt.Decision.Playback != contests.NativePlaybackUnavailable {
		t.Fatalf("late attach: %+v %v", receipt, err)
	}
	again, err := store.AttachContestNativeEvidenceFromTrustedVerifier(t.Context(), 2, r.ID, report, r.FinishedAt.Add(72*time.Hour))
	if err != nil || !again.AlreadyAttached || !again.AttachedAt.Equal(receipt.AttachedAt) {
		t.Fatalf("non-idempotent attach: %+v %v", again, err)
	}
	if !reflect.DeepEqual(before, nativeScoreSnapshot(t, store)) || raw != nativeReadRaw(t, store, r.ID) {
		t.Fatal("attachment rewrote result/selection/score/attempt/reward state")
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	d, err := store.ContestReplayEvidenceDecision(t.Context(), 2, r.ID)
	if err != nil || !d.AllowRanking || !d.RequirementSatisfied {
		t.Fatalf("reopened trusted receipt unavailable: %+v %v", d, err)
	}
	if !reflect.DeepEqual(before, nativeScoreSnapshot(t, store)) {
		t.Fatal("reopen migrated or changed original score")
	}
	t.Log("synthetic trusted report attached after 48h; original raw JSON/attempt-day/result-day/selection/index/reward hashes unchanged; reopened independently frozen receipt passed value checks; no native source was verified")
}

func TestContestNativePersistenceAttachRejectionsAndRollback(t *testing.T) {
	store := newRankingTestStore(t)
	saveRankingTestProfile(t, store, 2, 0, 0)
	saveRankingTestProfile(t, store, 3, 0, 0)
	r := nativePersistenceFinish(t, store, nativePersistenceRun(1, 2, time.Date(2026, 10, 24, 2, 0, 0, 0, time.UTC)))
	nativeRegister(t, store, r)
	original := nativePersistenceReport(t, r)
	baseline := nativeScoreSnapshot(t, store)
	for _, tc := range []struct {
		name   string
		change func(*contests.NativeEvidenceReport)
	}{
		{"partial", func(v *contests.NativeEvidenceReport) { v.Verification = contests.NativeVerificationPartial }},
		{"uploaded_only", func(v *contests.NativeEvidenceReport) { v.Verification = contests.NativeVerificationUnverified }},
		{"failed", func(v *contests.NativeEvidenceReport) { v.Verification = contests.NativeVerificationFailed }},
		{"wrong_manifest", func(v *contests.NativeEvidenceReport) { v.ManifestSHA256 = strings.Repeat("f", 64) }},
		{"wrong_owner", func(v *contests.NativeEvidenceReport) { v.Run.UIN = 3 }},
		{"wrong_run", func(v *contests.NativeEvidenceReport) { v.Run.ID = strings.Repeat("3", 32) }},
		{"wrong_score", func(v *contests.NativeEvidenceReport) { v.Run.ElapsedMS++ }},
		{"wrong_finish", func(v *contests.NativeEvidenceReport) { v.Run.FinishedUTC = "2026-10-24T02:02:00.001Z" }},
		{"wrong_rule", func(v *contests.NativeEvidenceReport) { v.Run.RuleVersion = "other-rule" }},
		{"old_source", func(v *contests.NativeEvidenceReport) { v.SourceVersion = "server-data-v1" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			report := original
			tc.change(&report)
			if _, err := store.AttachContestNativeEvidenceFromTrustedVerifier(t.Context(), 2, r.ID, report, r.FinishedAt); err == nil {
				t.Fatal("invalid attachment accepted")
			}
			if contestTableCount(t, store, "contest_native_evidence") != 0 {
				t.Fatal("rejected report left receipt")
			}
		})
	}
	if _, err := store.AttachContestNativeEvidenceFromTrustedVerifier(t.Context(), 3, r.ID, original, r.FinishedAt); err == nil {
		t.Fatal("caller owner not bound")
	}
	if _, err := store.RegisterContestNativeManifestFromTrustedRepository(t.Context(), 2, r.ID, strings.Repeat("f", 64)); !errors.Is(err, ErrContestNativeManifestConflict) {
		t.Fatal("changed manifest replaced CAS pin")
	}
	for _, bad := range []string{"", strings.Repeat("0", 64), strings.Repeat("F", 64), "nohash"} {
		if _, err := store.RegisterContestNativeManifestFromTrustedRepository(t.Context(), 2, r.ID, bad); err == nil {
			t.Fatal("bad pin accepted")
		}
	}
	nativeMustExec(t, store, `CREATE TRIGGER fixture_attach_failure BEFORE INSERT ON contest_native_evidence BEGIN SELECT RAISE(ABORT,'fixture rollback'); END`)
	if _, err := store.AttachContestNativeEvidenceFromTrustedVerifier(t.Context(), 2, r.ID, original, r.FinishedAt); err == nil {
		t.Fatal("insert failure committed")
	}
	nativeMustExec(t, store, `DROP TRIGGER fixture_attach_failure`)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := store.AttachContestNativeEvidenceFromTrustedVerifier(ctx, 2, r.ID, original, r.FinishedAt); err == nil {
		t.Fatal("cancelled attach committed")
	}
	if contestTableCount(t, store, "contest_native_evidence") != 0 || !reflect.DeepEqual(baseline, nativeScoreSnapshot(t, store)) {
		t.Fatal("rollback changed source score")
	}
	if _, err := store.AttachContestNativeEvidenceFromTrustedVerifier(t.Context(), 2, r.ID, original, r.FinishedAt); err != nil {
		t.Fatal(err)
	}
	conflict := original
	conflict.Playback = contests.NativePlaybackReady
	if _, err := store.AttachContestNativeEvidenceFromTrustedVerifier(t.Context(), 2, r.ID, conflict, r.FinishedAt); !errors.Is(err, ErrContestNativeEvidenceConflict) {
		t.Fatal("different report silently overwrote receipt")
	}
	if !reflect.DeepEqual(baseline, nativeScoreSnapshot(t, store)) {
		t.Fatal("accepted attachment changed score state")
	}
}

func TestContestNativePersistenceConcurrentCAS(t *testing.T) {
	store := newRankingTestStore(t)
	saveRankingTestProfile(t, store, 2, 0, 0)
	r := nativePersistenceFinish(t, store, nativePersistenceRun(1, 2, time.Date(2026, 10, 24, 3, 0, 0, 0, time.UTC)))
	const workers = 8
	var wg sync.WaitGroup
	first, duplicates := make(chan bool, workers), make(chan bool, workers)
	errorsCh := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			again, err := store.RegisterContestNativeManifestFromTrustedRepository(t.Context(), 2, r.ID, syntheticNativeManifest)
			if err != nil {
				errorsCh <- err
				return
			}
			first <- again
		}()
	}
	wg.Wait()
	close(first)
	newPins := 0
	for repeated := range first {
		if !repeated {
			newPins++
		}
	}
	if len(errorsCh) != 0 || newPins != 1 {
		t.Fatalf("CAS manifest writers first%d errors%d", newPins, len(errorsCh))
	}
	report := nativePersistenceReport(t, r)
	at := r.FinishedAt.Add(time.Hour)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			receipt, err := store.AttachContestNativeEvidenceFromTrustedVerifier(t.Context(), 2, r.ID, report, at)
			if err != nil {
				errorsCh <- err
				return
			}
			duplicates <- receipt.AlreadyAttached
		}()
	}
	wg.Wait()
	close(duplicates)
	newAttachments := 0
	for duplicate := range duplicates {
		if !duplicate {
			newAttachments++
		}
	}
	if len(errorsCh) != 0 || newAttachments != 1 || contestTableCount(t, store, "contest_native_evidence") != 1 {
		t.Fatalf("CAS attachments first%d errors%d", newAttachments, len(errorsCh))
	}
}

func TestContestNativePersistenceRunningAndMutableFinalRejected(t *testing.T) {
	store := newRankingTestStore(t)
	saveRankingTestProfile(t, store, 2, 0, 0)
	r := nativePersistenceRun(1, 2, time.Date(2026, 10, 24, 4, 0, 0, 0, time.UTC))
	if _, err := store.StartContest(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	nativeRegister(t, store, r)
	pretend := r
	pretend.AttemptDay = ContestDay(r.StartedAt)
	pretend.Status = "cleared"
	pretend.FinishedAt = r.StartedAt.Add(time.Minute)
	pretend.ElapsedMS = 60000
	report := nativePersistenceReport(t, pretend)
	if _, err := store.AttachContestNativeEvidenceFromTrustedVerifier(t.Context(), 2, r.ID, report, pretend.FinishedAt); err == nil {
		t.Fatal("unfinished DB result accepted a fabricated terminal")
	}
	finished, err := store.FinishContest(t.Context(), r.ID, ContestFinish{Status: "cleared", ElapsedMS: 60000, InformationComplete: false}, pretend.FinishedAt)
	if err != nil {
		t.Fatal(err)
	}
	report = nativePersistenceReport(t, finished)
	receipt, err := store.AttachContestNativeEvidenceFromTrustedVerifier(t.Context(), 2, r.ID, report, finished.FinishedAt)
	if err != nil || !receipt.Decision.RequirementSatisfied || receipt.Decision.AllowRanking || receipt.Decision.ScoreReviewState != "audit_incomplete" {
		t.Fatalf("data attachment fabricated audit: %+v %v", receipt, err)
	}
	var changed contests.Result
	if err = json.Unmarshal([]byte(nativeReadRaw(t, store, r.ID)), &changed); err != nil {
		t.Fatal(err)
	}
	changed.ElapsedMS++
	encoded, _ := json.Marshal(changed)
	nativeMustExec(t, store, `UPDATE contest_runs SET result_json=? WHERE id=?`, string(encoded), r.ID)
	if _, err = store.ContestReplayEvidenceDecision(t.Context(), 2, r.ID); !errors.Is(err, ErrContestNativeEvidenceConflict) {
		t.Fatalf("mutable final result reused receipt: %v", err)
	}
}
