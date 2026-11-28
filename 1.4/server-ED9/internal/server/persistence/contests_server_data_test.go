package persistence

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/game/contests"
	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
)

func persistedServerDataFixture(t *testing.T, store *PlayerStore, id int, uin uint32, started time.Time) (contests.Result, ContestFinish) {
	t.Helper()
	saveRankingTestProfile(t, store, uin, 100, 10)
	initial := contestFixture(id, uin, contests.Damage, started)
	initial.RuleVersion = contests.CurrentRuleVersion
	initial.ServerDataStatus = "recording"
	if _, err := store.StartContest(t.Context(), initial); err != nil {
		t.Fatal(err)
	}
	p := match.AdventureParticipant{UIN: uin, PlayerID: 2, RoleID: 1, TeamID: 1}
	begin := game.GameBeginData{GameID: 99, MapID: 1650, ItemSeed: 42, SpawnSeed: 41, Players: []game.PlayerGameInfo{{PlayerID: 2, RoleID: 1}}}
	hash := "0123456789ABCDEF0123456789ABCDEF"
	copy(begin.MapHash[:], hash)
	state := contests.ServerDataState{Battle: match.AdventureReplaySnapshot{GameID: 99, WireGameID: 99, MapID: 1650, ItemSeed: 42, ExpectedNPCDeaths: 1, Players: []match.AdventureReplayPlayer{{Participant: p, Alive: true}}}, Geometry: contests.ServerDataGeometry{MapID: 1650, MapHash: hash, Width: 2, Height: 2, Collision: make([]byte, 4), Objects: make([]uint32, 4)}}
	header := contests.ServerDataHeader{ID: initial.ID, UIN: uin, GameID: 99, MapID: 1650, Kind: contests.Damage, RuleVersion: initial.RuleVersion, StartedAt: started, Game: begin, Stages: []contests.ServerDataStage{{MapID: 1650, MapHash: hash, ExpectedNPCDeaths: 1}}}
	a, err := contests.NewServerDataArchive(store.ContestArchiveRoot(), header, state)
	if err != nil {
		t.Fatal(err)
	}
	amount := uint32(id * 100)
	if err = a.Record(500, "damage", map[string]uint32{"sequence": 1, "tick_ms": 500, "damage": amount}, state, nil); err != nil {
		t.Fatal(err)
	}
	if err = a.Record(1000, "attestation", contests.ServerDataAttestation{UIN: uin, Sequence: 1, Total: uint64(amount)}, state, nil); err != nil {
		t.Fatal(err)
	}
	end := contests.ServerDataEnd{Status: "quit", ElapsedMS: 1500, RecordingMS: 1500, CurrentMapID: 1650, Damage: uint64(amount), DamageSequence: 1, DamageTick: 500, Attested: true, AuditComplete: true}
	summary, complete, err := a.Close(1500, end, state)
	if err != nil || !complete {
		t.Fatalf("fixture complete=%v: %v", complete, err)
	}
	return initial, ContestFinish{Status: "quit", ElapsedMS: 1500, RecordingMS: 1500, CurrentMapID: 1650, Damage: uint64(amount), InformationComplete: true, ServerDataComplete: true, ServerDataSHA256: summary.SHA256, ServerDataStatus: "complete"}
}
func TestContestServerDataCommitFailureIsAtomicAndRetryUsesSameProof(t *testing.T) {
	store := newRankingTestStore(t)
	now := time.Now()
	initial, finish := persistedServerDataFixture(t, store, 1, 2, now)
	trigger := fmt.Sprintf("CREATE TRIGGER reject_contest_finish BEFORE UPDATE OF status ON contest_runs WHEN NEW.id='%s' BEGIN SELECT RAISE(ABORT,'controlled failure'); END", initial.ID)
	if _, err := store.db.Exec(trigger); err != nil {
		t.Fatal(err)
	}
	if _, err := store.FinishContest(t.Context(), initial.ID, finish, now.Add(1500*time.Millisecond)); err == nil {
		t.Fatal("forced DB failure hidden")
	}
	current, err := store.ContestResult(t.Context(), initial.ID)
	if err != nil || current.Status != "running" || current.ServerDataComplete {
		t.Fatalf("half proof committed %+v %v", current, err)
	}
	var scores int
	if err = store.db.QueryRow("SELECT count(*) FROM contest_historical_scores WHERE run_id=?", initial.ID).Scan(&scores); err != nil || scores != 0 {
		t.Fatalf("failed write ranked score: %d %v", scores, err)
	}
	if _, err = store.db.Exec("DROP TRIGGER reject_contest_finish"); err != nil {
		t.Fatal(err)
	}
	result, err := store.FinishContest(t.Context(), initial.ID, finish, now.Add(1500*time.Millisecond))
	if err != nil || !result.ServerDataComplete || result.VideoComplete {
		t.Fatalf("retry failed %+v %v", result, err)
	}
	again, err := store.FinishContest(t.Context(), initial.ID, finish, now.Add(time.Hour))
	if err != nil || again.FinishedAt != result.FinishedAt || again.ServerDataSHA256 != result.ServerDataSHA256 {
		t.Fatal("retry changed immutable result", err)
	}
	page, err := store.ContestBestBoard(t.Context(), contests.Damage, 1650, 0, 2)
	if err != nil || page.Total != 1 || page.Mine.Entry == nil {
		t.Fatalf("valid data not ranked: %+v %v", page, err)
	}
	// Actual file change invalidates cached evidence but never rewrites raw flags.
	path := filepath.Join(contests.ServerDataRoot(store.ContestArchiveRoot()), initial.ID+".qcr")
	if err = os.WriteFile(path, []byte("damaged file"), 0600); err != nil {
		t.Fatal(err)
	}
	page, err = store.ContestBestBoard(t.Context(), contests.Damage, 1650, 0, 2)
	if err != nil || page.Total != 0 || page.PendingState != "corrupt_recording" {
		t.Fatalf("tampered file still ranked %+v %v", page, err)
	}
}
func TestContestServerDataCanceledAndCorruptProofNeverPublishes(t *testing.T) {
	for _, which := range []string{"cancel", "tamper"} {
		t.Run(which, func(t *testing.T) {
			store := newRankingTestStore(t)
			now := time.Now()
			initial, finish := persistedServerDataFixture(t, store, 1, 2, now)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if which == "cancel" {
				cancel()
			} else {
				path := filepath.Join(contests.ServerDataRoot(store.ContestArchiveRoot()), initial.ID+".qcr")
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				data[len(data)-1] ^= 1
				if err = os.WriteFile(path, data, 0600); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := store.FinishContest(ctx, initial.ID, finish, now.Add(1500*time.Millisecond)); err == nil {
				t.Fatal("bad or canceled proof accepted")
			}
			result, err := store.ContestResult(t.Context(), initial.ID)
			if err != nil || result.Status != "running" {
				t.Fatalf("rejected proof changed run %+v %v", result, err)
			}
		})
	}
}
func TestContestServerDataCleanupProtectsPodiumAndLeavesPartialFiles(t *testing.T) {
	store := newRankingTestStore(t)
	now := time.Date(2026, 10, 21, 12, 0, 0, 0, time.UTC)
	old := now.AddDate(0, 0, -3)
	var results []contests.Result
	before := map[string]string{}
	for id := 1; id <= 12; id++ {
		started := old
		if id == 12 {
			started = now.Add(-time.Hour)
		}
		initial, finish := persistedServerDataFixture(t, store, id, uint32(id), started)
		result, err := store.FinishContest(t.Context(), initial.ID, finish, started.Add(1500*time.Millisecond))
		if err != nil {
			t.Fatal(err)
		}
		results = append(results, result)
		var raw string
		if err = store.db.QueryRow("SELECT result_json FROM contest_runs WHERE id=?", result.ID).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		before[result.ID] = raw
	}
	root := contests.ServerDataRoot(store.ContestArchiveRoot())
	partial := filepath.Join(root, results[0].ID+".partial")
	unknown := filepath.Join(root, "unknown.qcr")
	for _, p := range []string{partial, unknown} {
		if err := os.WriteFile(p, []byte("keep"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	report, err := store.PruneContestReplays(t.Context(), now)
	if err != nil || report.Deleted != 2 || report.Protected != 10 {
		t.Fatalf("wrong data retention %+v %v", report, err)
	}
	for i, r := range results {
		_, err := os.Stat(filepath.Join(root, r.ID+".qcr"))
		if os.IsNotExist(err) != (i < 2) {
			t.Fatalf("wrong protected data file%d: %v", i, err)
		}
		var raw string
		if err = store.db.QueryRow("SELECT result_json FROM contest_runs WHERE id=?", r.ID).Scan(&raw); err != nil || raw != before[r.ID] {
			t.Fatal("retention rewrote raw result", err)
		}
	}
	for _, p := range []string{partial, unknown} {
		if _, err = os.Stat(p); err != nil {
			t.Fatal("partial/unrelated file deleted", err)
		}
	}
}
