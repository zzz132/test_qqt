package persistence

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"qqtang/internal/game/contests"
)

func TestContestNativeDataSQLiteOwnerReplayRestartAndCorruption(t *testing.T) {
	path := filepath.Join(t.TempDir(), "players.sqlite")
	store, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	const uin uint32 = 1000001
	saveRankingTestProfile(t, store, uin, 0, 0)
	result := contestFixture(930, uin, contests.Speedrun, time.Date(2026, 10, 24, 1, 0, 0, 0, time.UTC))
	if _, err = store.StartContest(t.Context(), result); err != nil {
		t.Fatal(err)
	}
	if missing, err := store.LoadContestNativeDataRun(t.Context(), uin, result.ID); err != nil || missing != nil {
		t.Fatal("legacy read changed schema or invented recording", missing, err)
	}
	var oldJSON string
	if err = store.db.QueryRowContext(t.Context(), `SELECT result_json FROM contest_runs WHERE id=?`, result.ID).Scan(&oldJSON); err != nil {
		t.Fatal(err)
	}
	run, err := contests.NewNativeDataRun(store.ContestArchiveRoot(), result.ID, contests.NativeDataOptions{QueueDepth: 64})
	if err != nil {
		t.Fatal(err)
	}
	init := contests.NativeDataStageInit{Key: contests.NativeDataStageKey{GameID: 41, StageGameID: 42, Epoch: 1, RoomID: 3, MapID: 1649}, SourceRevision: strings.Repeat("a", 40), Resources: []contests.NativeDataResource{{Name: "fixture.map", SHA256: strings.Repeat("a", 64)}}, Roster: []contests.NativeDataPlayer{{UIN: uin, PlayerID: 1, RoleID: 7}}, GameBeginWire: []byte{0xfa, 1, 0xff, 0x80}, InitialExtensionsCaptured: true}
	if _, err = run.BeginPublishedStage(t.Context(), init); err != nil {
		t.Fatal(err)
	}
	if err = run.AppendAcceptedWire(init.Key, contests.NativeDataAcceptedWire{UIN: uin, PlayerID: 1, Transport: "tcp", ArrivalOrdinal: 1, Wire: []byte{0xfa, 2, 0xff, 0x80}}); err != nil {
		t.Fatal(err)
	}
	if _, err = run.SealStage(t.Context(), init.Key, contests.NativeDataTerminal{Outcome: "victory"}); !errors.Is(err, contests.ErrNativeDataIncomplete) {
		t.Fatal(err)
	}
	report, err := run.SealRun(t.Context(), "victory", 1)
	if !errors.Is(err, contests.ErrNativeDataIncomplete) || report.NativeDataComplete {
		t.Fatal(report, err)
	}
	if err = store.SaveContestNativeDataRun(t.Context(), uin+1, report); !errors.Is(err, contests.ErrNativeDataConflict) {
		t.Fatal("cross-owner save accepted", err)
	}
	for i := 0; i < 2; i++ {
		if err = store.SaveContestNativeDataRun(t.Context(), uin, report); err != nil {
			t.Fatal(err)
		}
	}
	var count int
	if err = store.db.QueryRowContext(t.Context(), `SELECT count(*) FROM contest_native_data_runs`).Scan(&count); err != nil || count != 1 {
		t.Fatal("duplicate native manifest", count, err)
	}
	var newJSON string
	if err = store.db.QueryRowContext(t.Context(), `SELECT result_json FROM contest_runs WHERE id=?`, result.ID).Scan(&newJSON); err != nil || oldJSON != newJSON {
		t.Fatal("native evidence changed legacy replay/rank flags", err)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := store.LoadContestNativeDataRun(t.Context(), uin, result.ID)
	if err != nil || loaded == nil || loaded.ManifestSHA256 != report.ManifestSHA256 || loaded.NativeDataComplete {
		t.Fatal("restart changed native coverage", loaded, err)
	}
	if absent, err := store.LoadContestNativeDataRun(t.Context(), uin+1, result.ID); err != nil || absent != nil {
		t.Fatal("cross-owner read exposed manifest", absent, err)
	}
	changed := *loaded
	changed.Outcome = "different"
	if err = store.SaveContestNativeDataRun(t.Context(), uin, changed); !errors.Is(err, contests.ErrNativeDataConflict) {
		t.Fatal("conflicting replay overwrote original", err)
	}
	dataPath := filepath.Join(store.ContestArchiveRoot(), "native-data", result.ID, loaded.Stages[0].DataFile)
	data, err := os.ReadFile(dataPath)
	if err != nil {
		t.Fatal(err)
	}
	data[len(data)-1] ^= 1
	if err = os.WriteFile(dataPath, data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = store.LoadContestNativeDataRun(context.Background(), uin, result.ID); err == nil {
		t.Fatal("hash-corrupt file trusted after restart")
	}
	var raw map[string]any
	if json.Unmarshal([]byte(oldJSON), &raw) != nil {
		t.Fatal("legacy fixture JSON invalid")
	}
}

func TestContestNativeDataSQLiteFailureDoesNotPublishAndRetryIsAtomic(t *testing.T) {
	store := newRankingTestStore(t)
	makeRun := func(id int, uin uint32) contests.NativeDataRunReport {
		t.Helper()
		saveRankingTestProfile(t, store, uin, 0, 0)
		result := contestFixture(id, uin, contests.Speedrun, time.Date(2026, 10, 24, 1, 0, 0, 0, time.UTC))
		if _, err := store.StartContest(t.Context(), result); err != nil {
			t.Fatal(err)
		}
		run, err := contests.NewNativeDataRun(store.ContestArchiveRoot(), result.ID, contests.NativeDataOptions{})
		if err != nil {
			t.Fatal(err)
		}
		init := contests.NativeDataStageInit{Key: contests.NativeDataStageKey{GameID: 41, StageGameID: 42, Epoch: 1, RoomID: 3, MapID: 1649}}
		if _, err = run.BeginPublishedStage(t.Context(), init); err != nil {
			t.Fatal(err)
		}
		_, _ = run.SealStage(t.Context(), init.Key, contests.NativeDataTerminal{Outcome: "incomplete_fixture"})
		report, err := run.SealRun(t.Context(), "incomplete_fixture", 1)
		if !errors.Is(err, contests.ErrNativeDataIncomplete) {
			t.Fatal(err)
		}
		return report
	}
	first := makeRun(931, 1000001)
	if err := store.SaveContestNativeDataRun(t.Context(), 1000001, first); err != nil {
		t.Fatal(err)
	}
	second := makeRun(932, 1000002)
	if _, err := store.db.ExecContext(t.Context(), `CREATE TRIGGER native_manifest_failure BEFORE INSERT ON contest_native_data_runs WHEN NEW.owner_uin=1000002 BEGIN SELECT RAISE(ABORT,'injected native manifest failure'); END`); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveContestNativeDataRun(t.Context(), 1000002, second); err == nil {
		t.Fatal("injected write failure acknowledged")
	}
	var count int
	if err := store.db.QueryRowContext(t.Context(), `SELECT count(*) FROM contest_native_data_runs WHERE owner_uin=1000002`).Scan(&count); err != nil || count != 0 {
		t.Fatal("failed write escaped transaction", count, err)
	}
	actual, err := contests.ReadNativeDataRun(store.ContestArchiveRoot(), second.RunID)
	if err != nil || actual.ManifestSHA256 != second.ManifestSHA256 {
		t.Fatal("SQLite error erased immutable file evidence", err)
	}
	if _, err = store.db.ExecContext(t.Context(), `DROP TRIGGER native_manifest_failure`); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err = store.SaveContestNativeDataRun(t.Context(), 1000002, second); err != nil {
			t.Fatal(err)
		}
	}
	if err = store.db.QueryRowContext(t.Context(), `SELECT count(*) FROM contest_native_data_runs`).Scan(&count); err != nil || count != 2 {
		t.Fatal("retry duplicated native manifest", count, err)
	}
}
