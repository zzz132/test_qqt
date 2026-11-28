package persistence

import (
    "context"
    "encoding/json"
    "errors"
    "path/filepath"
    "reflect"
    "strings"
    "sync"
    "testing"
    "time"

    "qqtang/internal/game/contests"
)

func independentNativeFinished(t *testing.T) (*PlayerStore, contests.Result) {
    t.Helper()
    store := newRankingTestStore(t)
    saveRankingTestProfile(t, store, 2, 0, 0)
    return store, nativePersistenceFinish(t, store, nativePersistenceRun(31, 2, time.Date(2026,10,24,15,59,0,0,time.UTC)))
}

func TestIndependentNativePersistenceLostMarkerMustNotRepeatCutover(t *testing.T) {
    path := filepath.Join(t.TempDir(), "marker-loss.sqlite")
    store, err := OpenPlayerStore(path)
    if err != nil { t.Fatal(err) }
    saveRankingTestProfile(t, store, 2, 0, 0)
    r := contestFixture(42, 2, contests.Speedrun, time.Date(2026,10,24,2,0,0,0,time.UTC))
    if _, err = store.StartContest(t.Context(), r); err != nil { t.Fatal(err) }
    if got := contestTableCount(t, store, "contest_replay_legacy_runs"); got != 0 { t.Fatal(got) }
    nativeMustExec(t, store, `DELETE FROM contest_replay_cutover WHERE id=1`)
    if err = store.Close(); err != nil { t.Fatal(err) }
    reopened, err := OpenPlayerStore(path)
    if err != nil { t.Logf("lost marker rejected rather than rerun: %v", err); return }
    defer reopened.Close()
    if got := contestTableCount(t, reopened, "contest_replay_legacy_runs"); got != 0 {
        t.Fatalf("one-time cutover reran after marker deletion and whitelisted %d post-cutover run(s)", got)
    }
}

func TestIndependentNativePersistenceLostMarkerCannotResurrectDowngradedNative(t *testing.T) {
    path := filepath.Join(t.TempDir(), "native-downgrade.sqlite")
    store, err := OpenPlayerStore(path)
    if err != nil { t.Fatal(err) }
    saveRankingTestProfile(t, store, 2, 0, 0)
    r := nativePersistenceFinish(t, store, nativePersistenceRun(43, 2, time.Date(2026,10,24,3,0,0,0,time.UTC)))
    var changed contests.Result
    if err = json.Unmarshal([]byte(nativeReadRaw(t, store, r.ID)), &changed); err != nil { t.Fatal(err) }
    changed.ReplayRequirement = ""
    encoded, err := json.Marshal(changed)
    if err != nil { t.Fatal(err) }
    nativeMustExec(t, store, `DELETE FROM contest_replay_contracts WHERE run_id=?`, r.ID)
    nativeMustExec(t, store, `UPDATE contest_runs SET result_json=? WHERE id=?`, string(encoded), r.ID)
    if _, err = store.ContestReplayEvidenceDecision(t.Context(), 2, r.ID); !errors.Is(err, ErrContestReplayContractMissing) {
        t.Fatalf("precondition: missing native contract was not blocked: %v", err)
    }
    nativeMustExec(t, store, `DELETE FROM contest_replay_cutover WHERE id=1`)
    if err = store.Close(); err != nil { t.Fatal(err) }
    reopened, err := OpenPlayerStore(path)
    if err != nil { t.Logf("lost marker rejected: %v", err); return }
    defer reopened.Close()
    decision, err := reopened.ContestReplayEvidenceDecision(t.Context(), 2, r.ID)
    if err == nil && (decision.AllowRanking || decision.LegacyRules || decision.RequirementSatisfied) {
        t.Fatalf("lost-marker restart downgraded native run without any manifest or report: %+v", decision)
    }
}

func TestIndependentNativePersistenceNativeEnumsCannotSelfCertify(t *testing.T) {
    store, r := independentNativeFinished(t)
    original := nativePersistenceReport(t, r)
    // The report hash must never be able to register its own expected manifest.
    if _, err := store.AttachContestNativeEvidenceFromTrustedVerifier(t.Context(), 2, r.ID, original, r.FinishedAt); err == nil { t.Fatal("report self registered") }
    nativeRegister(t, store, r)
    for _, verification := range []contests.NativeEvidenceVerificationState{contests.NativeVerificationUnverified, contests.NativeVerificationRunning, contests.NativeVerificationPartial, contests.NativeVerificationFailed, "unknown"} {
        t.Run(string(verification), func(t *testing.T) {
            report := original
            report.Verification = verification
            if _, err := store.AttachContestNativeEvidenceFromTrustedVerifier(t.Context(), 2, r.ID, report, r.FinishedAt); err == nil { t.Fatal("incomplete enum accepted") }
            decision, err := store.ContestReplayEvidenceDecision(t.Context(), 2, r.ID)
            if err != nil || decision.RequirementSatisfied || decision.AllowRanking || decision.LegacyRules { t.Fatalf("incomplete report affected decision %+v %v", decision, err) }
        })
    }
    if got := contestTableCount(t, store, "contest_native_evidence"); got != 0 { t.Fatal(got) }
    if _, err := store.AttachContestNativeEvidenceFromTrustedVerifier(t.Context(), 2, r.ID, original, r.FinishedAt); err != nil { t.Fatal(err) }
    decision, err := store.ContestReplayEvidenceDecision(t.Context(), 2, r.ID)
    if err != nil || !decision.AllowRanking || !decision.RequirementSatisfied || decision.Playback != contests.NativePlaybackUnavailable { t.Fatalf("valid synthetic report %+v %v", decision, err) }
    t.Log("Only tests a synthetic trusted server report; source file existence/native validation is not certified here; unavailable playback is independent of score completeness")
}

func TestIndependentNativePersistenceFinalBytesAndIdentityMutation(t *testing.T) {
    for _, mode := range []string{"raw_whitespace", "owner_column", "rule", "start", "map", "metadata_whitespace", "report_json"} {
        t.Run(mode, func(t *testing.T) {
            store, r := independentNativeFinished(t)
            nativeRegister(t, store, r)
            report := nativePersistenceReport(t, r)
            if _, err := store.AttachContestNativeEvidenceFromTrustedVerifier(t.Context(), 2, r.ID, report, r.FinishedAt); err != nil { t.Fatal(err) }
            switch mode {
            case "raw_whitespace":
                nativeMustExec(t, store, `UPDATE contest_runs SET result_json=result_json||' ' WHERE id=?`, r.ID)
            case "owner_column":
                saveRankingTestProfile(t, store, 3, 0, 0)
                nativeMustExec(t, store, `UPDATE contest_runs SET uin=3 WHERE id=?`, r.ID)
            case "rule", "start", "map":
                var mutated contests.Result
                if err := json.Unmarshal([]byte(nativeReadRaw(t, store, r.ID)), &mutated); err != nil { t.Fatal(err) }
                if mode == "rule" { mutated.RuleVersion += "-changed" }
                if mode == "start" { mutated.StartedAt = mutated.StartedAt.Add(time.Millisecond) }
                if mode == "map" { mutated.MapID++ }
                encoded, err := json.Marshal(mutated)
                if err != nil { t.Fatal(err) }
                nativeMustExec(t, store, `UPDATE contest_runs SET result_json=? WHERE id=?`, string(encoded), r.ID)
            case "metadata_whitespace":
                nativeMustExec(t, store, `UPDATE contest_runs SET metadata_json=metadata_json||' ' WHERE id=?`, r.ID)
            case "report_json":
                // Simulate storage corruption without weakening the immutable trigger.
                var raw, manifest, finalSHA, reportSHA, attached string
                if err := store.db.QueryRow(`SELECT report_json,manifest_sha256,final_result_sha256,report_sha256,attached_utc FROM contest_native_evidence WHERE run_id=?`, r.ID).Scan(&raw,&manifest,&finalSHA,&reportSHA,&attached); err != nil { t.Fatal(err) }
                nativeMustExec(t, store, `DELETE FROM contest_native_evidence WHERE run_id=?`, r.ID)
                nativeMustExec(t, store, `INSERT INTO contest_native_evidence VALUES(?,?,?,?,?,?,?)`, r.ID, r.UIN, manifest, finalSHA, reportSHA, raw+" ", attached)
            }
            if decision, err := store.ContestReplayEvidenceDecision(t.Context(), 2, r.ID); err == nil {
                t.Fatalf("corrupt immutable input returned decision instead of error: %+v", decision)
            }
        })
    }
}

func TestIndependentNativePersistenceConflictAtomicAndLateReopen(t *testing.T) {
    path := filepath.Join(t.TempDir(), "late-reopen.sqlite")
    store, err := OpenPlayerStore(path)
    if err != nil { t.Fatal(err) }
    saveRankingTestProfile(t, store, 2, 0, 0)
    r := nativePersistenceFinish(t, store, nativePersistenceRun(44, 2, time.Date(2026,10,24,15,59,0,0,time.UTC)))
    before := nativeScoreSnapshot(t, store)
    report := nativePersistenceReport(t, r)
    nativeRegister(t, store, r)
    nativeMustExec(t, store, `CREATE TRIGGER own_receipt_failure AFTER INSERT ON contest_native_evidence BEGIN SELECT RAISE(ABORT,'independent insert rollback'); END`)
    if _, err = store.AttachContestNativeEvidenceFromTrustedVerifier(t.Context(), 2, r.ID, report, r.FinishedAt); err == nil { t.Fatal("trigger failure ignored") }
    if n := contestTableCount(t, store, "contest_native_evidence"); n != 0 { t.Fatalf("partial receipt %d", n) }
    nativeMustExec(t, store, `DROP TRIGGER own_receipt_failure`)
    ctx, cancel := context.WithCancel(t.Context()); cancel()
    if _, err = store.AttachContestNativeEvidenceFromTrustedVerifier(ctx, 2, r.ID, report, r.FinishedAt); err == nil { t.Fatal("cancel ignored") }
    var wg sync.WaitGroup
    outcomes := make(chan ContestNativeEvidenceReceipt, 8)
    errs := make(chan error, 8)
    for i:=0; i<8; i++ { wg.Add(1); go func() { defer wg.Done(); receipt, err := store.AttachContestNativeEvidenceFromTrustedVerifier(t.Context(),2,r.ID,report,r.FinishedAt.Add(48*time.Hour)); if err != nil { errs<-err; return }; outcomes<-receipt }() }
    wg.Wait(); close(outcomes); close(errs)
    for err := range errs { t.Error(err) }
    created := 0
    for row := range outcomes { if !row.AlreadyAttached { created++ } }
    if created != 1 || contestTableCount(t, store, "contest_native_evidence") != 1 { t.Fatalf("created %d", created) }
    if _, err = store.RegisterContestNativeManifestFromTrustedRepository(t.Context(),2,r.ID,strings.Repeat("e",64)); err == nil { t.Fatal("replaced independent manifest") }
    altered := report; altered.Playback=contests.NativePlaybackReady
    if _, err = store.AttachContestNativeEvidenceFromTrustedVerifier(t.Context(),2,r.ID,altered,r.FinishedAt.Add(49*time.Hour)); err == nil { t.Fatal("conflicting final report was overwritten") }
    if !reflect.DeepEqual(before,nativeScoreSnapshot(t,store)) { t.Fatal("raw score/attempt/selection/reward/index changed") }
    if err=store.Close(); err != nil { t.Fatal(err) }
    reopened, err := OpenPlayerStore(path)
    if err != nil { t.Fatal(err) }; defer reopened.Close()
    decision, err := reopened.ContestReplayEvidenceDecision(t.Context(),2,r.ID)
    if err != nil || !decision.AllowRanking { t.Fatalf("reopen decision %+v %v",decision,err) }
    duplicate, err := reopened.AttachContestNativeEvidenceFromTrustedVerifier(t.Context(),2,r.ID,report,r.FinishedAt.Add(96*time.Hour))
    if err != nil || !duplicate.AlreadyAttached || !duplicate.AttachedAt.Equal(r.FinishedAt.Add(48*time.Hour)) { t.Fatalf("late retry %+v %v",duplicate,err) }
    if !reflect.DeepEqual(before,nativeScoreSnapshot(t,reopened)) { t.Fatal("restart changed score state") }
}
