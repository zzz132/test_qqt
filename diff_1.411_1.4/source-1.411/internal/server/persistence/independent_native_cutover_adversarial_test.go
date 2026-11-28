package persistence

import (
    "path/filepath"
    "testing"
    "time"
    "qqtang/internal/game/contests"
)

// All malformed state is in a disposable SQLite file. The original raw runs
// are never allowed to determine a new legacy boundary on restart.
func TestIndependentNativePersistenceCutoverMarkerAnomalies(t *testing.T) {
    cases := []struct{name, statement string}{
        {"missing_table", `DROP TABLE contest_replay_cutover`},
        {"empty_marker", `DELETE FROM contest_replay_cutover`},
        {"wrong_version", `DROP TABLE contest_replay_cutover; CREATE TABLE contest_replay_cutover(id INTEGER PRIMARY KEY,version INTEGER); INSERT INTO contest_replay_cutover VALUES(1,2)`},
        {"multiple_markers", `DROP TABLE contest_replay_cutover; CREATE TABLE contest_replay_cutover(id INTEGER PRIMARY KEY,version INTEGER); INSERT INTO contest_replay_cutover VALUES(1,1),(2,1)`},
        {"wrong_id", `DROP TABLE contest_replay_cutover; CREATE TABLE contest_replay_cutover(id INTEGER PRIMARY KEY,version INTEGER); INSERT INTO contest_replay_cutover VALUES(2,1)`},
        {"null_version", `DROP TABLE contest_replay_cutover; CREATE TABLE contest_replay_cutover(id INTEGER PRIMARY KEY,version INTEGER); INSERT INTO contest_replay_cutover VALUES(1,NULL)`},
        {"partial_contract_schema", `DROP TABLE contest_native_evidence; DROP TABLE contest_replay_legacy_runs; DROP TABLE contest_replay_cutover`},
    }
    for _, tc := range cases { t.Run(tc.name,func(t *testing.T){
        path := filepath.Join(t.TempDir(),"schema-anomaly.sqlite")
        store,err:=OpenPlayerStore(path)
        if err!=nil {t.Fatal(err)}
        saveRankingTestProfile(t,store,2,0,0)
        r:=contestFixture(51,2,contests.Speedrun,time.Date(2026,10,24,1,0,0,0,time.UTC))
        if _,err=store.StartContest(t.Context(),r);err!=nil {t.Fatal(err)}
        nativeMustExec(t,store,tc.statement)
        raw:=nativeReadRaw(t,store,r.ID)
        if err=store.Close();err!=nil {t.Fatal(err)}
        reopened,err:=OpenPlayerStore(path)
        if err==nil {reopened.Close(); t.Fatal("malformed/partial existing cutover schema was accepted")}
        t.Logf("exact original raw run remains %d bytes; anomalous cutover rejected: %v",len(raw),err)
    })}
}
