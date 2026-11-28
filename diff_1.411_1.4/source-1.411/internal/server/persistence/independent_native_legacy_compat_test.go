package persistence

import (
    "errors"
    "path/filepath"
    "reflect"
    "testing"
    "time"

    "qqtang/internal/game/contests"
)

func independentPreFeatureContests(t *testing.T) (*PlayerStore,string,[]contests.Result) {
    t.Helper()
    path:=filepath.Join(t.TempDir(),"genuine-pre-feature.sqlite")
    store,err:=OpenPlayerStore(path)
    if err!=nil {t.Fatal(err)}
    t.Cleanup(func(){store.Close()})
    var runs []contests.Result
    for i,requirement:=range []contests.ReplayEvidenceRequirement{"",contests.ReplayEvidenceLegacy,contests.ReplayEvidenceNativeMatchV1} {
        uin:=uint32(i+2)
        saveRankingTestProfile(t,store,uin,0,0)
        r:=contestFixture(i+61,uin,contests.Speedrun,time.Date(2026,10,23,1,0,i,0,time.UTC))
        r.RuleVersion=contests.CurrentRuleVersion
        r.ReplayRequirement=requirement
        if _,err=store.StartContest(t.Context(),r);err!=nil {t.Fatal(err)}
        r,err=store.FinishContest(t.Context(),r.ID,ContestFinish{Status:"cleared",ElapsedMS:60000,InformationComplete:true},r.StartedAt.Add(time.Minute))
        if err!=nil {t.Fatal(err)}
        runs=append(runs,r)
    }
    // Simulate the exact pre-feature inventory: original tables/rows remain;
    // all dedicated contract schema objects are absent.
    for _,table:=range []string{"contest_native_evidence","contest_replay_contracts","contest_replay_legacy_runs","contest_replay_cutover"} {
        nativeMustExec(t,store,`DROP TABLE `+table)
    }
    return store,path,runs
}

func TestIndependentNativePersistenceGenuineLegacyFirstActivation(t *testing.T) {
    store,path,runs:=independentPreFeatureContests(t)
    before:=nativeScoreSnapshot(t,store)
    if err:=store.Close();err!=nil {t.Fatal(err)}
    reopened,err:=OpenPlayerStore(path)
    if err!=nil {t.Fatal(err)}
    defer reopened.Close()
    if n:=contestTableCount(t,reopened,"contest_replay_legacy_runs");n!=2 {t.Fatalf("legacy whitelist rows %d want 2",n)}
    for _,r:=range runs[:2] {
        decision,err:=reopened.ContestReplayEvidenceDecision(t.Context(),r.UIN,r.ID)
        if err!=nil||!decision.LegacyRules||!decision.RequirementSatisfied {t.Fatalf("genuine historical identity rejected %+v %v",decision,err)}
    }
    if _,err:=reopened.ContestReplayEvidenceDecision(t.Context(),runs[2].UIN,runs[2].ID);!errors.Is(err,ErrContestReplayContractMissing) {t.Fatalf("native row without original freeze blessed as legacy: %v",err)}
    if !reflect.DeepEqual(before,nativeScoreSnapshot(t,reopened)) {t.Fatal("first cutover changed existing raw scores/index/selection/reward")}
    t.Log("Only empty/explicit legacy rows at the first pre-feature boundary are delegated; historical native without an independent creation freeze remains blocked")
}

func TestIndependentNativePersistenceFirstTransactionRollbackAndRetry(t *testing.T) {
    store,_,runs:=independentPreFeatureContests(t)
    before:=nativeScoreSnapshot(t,store)
    tx,err:=store.db.BeginTx(t.Context(),nil)
    if err!=nil {t.Fatal(err)}
    if err=normalizeContestReplayContractsTx(t.Context(),tx);err!=nil {tx.Rollback();t.Fatal(err)}
    var whitelisted int
    if err=tx.QueryRow(`SELECT count(*) FROM contest_replay_legacy_runs`).Scan(&whitelisted);err!=nil||whitelisted!=2 {tx.Rollback();t.Fatalf("complete uncommitted snapshot %d %v",whitelisted,err)}
    if err=tx.Rollback();err!=nil {t.Fatal(err)}
    var objects int
    if err=store.db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE name GLOB 'contest_replay_*' OR name IN ('contest_native_evidence','contest_native_evidence_immutable')`).Scan(&objects);err!=nil||objects!=0 {t.Fatalf("rolled back DDL/snapshot survived %d %v",objects,err)}
    if !reflect.DeepEqual(before,nativeScoreSnapshot(t,store)) {t.Fatal("rollback changed original run tables")}
    tx,err=store.db.BeginTx(t.Context(),nil)
    if err!=nil {t.Fatal(err)}
    if err=normalizeContestReplayContractsTx(t.Context(),tx);err!=nil {tx.Rollback();t.Fatal(err)}
    if err=tx.Commit();err!=nil {t.Fatal(err)}
    newRun:=contestFixture(64,runs[0].UIN,contests.Speedrun,runs[0].StartedAt.Add(3*time.Minute))
    if _,err=store.StartContest(t.Context(),newRun);err!=nil {t.Fatal(err)}
    nativeMustExec(t,store,`DELETE FROM contest_replay_contracts WHERE run_id=?`,newRun.ID)
    tx,err=store.db.BeginTx(t.Context(),nil)
    if err!=nil {t.Fatal(err)}
    if err=normalizeContestReplayContractsTx(t.Context(),tx);err!=nil {tx.Rollback();t.Fatal(err)}
    if err=tx.Commit();err!=nil {t.Fatal(err)}
    if n:=contestTableCount(t,store,"contest_replay_legacy_runs");n!=2 {t.Fatalf("successful repeat activation grew whitelist to %d",n)}
    if _,err=store.ContestReplayEvidenceDecision(t.Context(),newRun.UIN,newRun.ID);!errors.Is(err,ErrContestReplayContractMissing) {t.Fatalf("new missing contract was backfilled %v",err)}
}
