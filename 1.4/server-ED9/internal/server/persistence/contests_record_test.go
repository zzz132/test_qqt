package persistence

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"qqtang/internal/game/contests"
)

func requirePersonalRecord(t *testing.T, store *PlayerStore, result contests.Result) {
	t.Helper()
	got, err := store.ContestPersonalRecord(t.Context(), result.UIN, result.Kind, result.MapID)
	if err != nil || got == nil || got.ID != result.ID || got.Damage != result.Damage || got.CombatHP != result.CombatHP || got.ElapsedMS != result.ElapsedMS {
		t.Fatalf("personal record: got=%+v want=%+v err=%v", got, result, err)
	}
}

func TestContestPersonalRecordSurvivesWorseFailedUnpublishedAndRestart(t *testing.T) {
	store := newRankingTestStore(t)
	now := time.Date(2026, 10, 10, 9, 0, 0, 0, rankingLocation)
	const uin = uint32(1000001)
	saveRankingTestProfile(t, store, uin, 0, 0)
	old := finishHistoricalFixture(t, store, contestFixture(1, uin, contests.Speedrun, now), ContestFinish{Status: "cleared", ElapsedMS: 60000, InformationComplete: true}, true)
	best := finishHistoricalFixture(t, store, contestFixture(2, uin, contests.Speedrun, now.AddDate(0, 0, 1)), ContestFinish{Status: "cleared", ElapsedMS: 30000}, false)
	worse := finishHistoricalFixture(t, store, contestFixture(3, uin, contests.Speedrun, now.AddDate(0, 0, 2)), ContestFinish{Status: "cleared", ElapsedMS: 90000, InformationComplete: true}, false)
	finishHistoricalFixture(t, store, contestFixture(4, uin, contests.Speedrun, now.AddDate(0, 0, 3)), ContestFinish{Status: "failed", ElapsedMS: 1000}, false)
	if err := store.SelectContest(t.Context(), uin, worse.ID, worse.FinishedAt); err != nil {
		t.Fatal(err)
	}
	formal := readHistoricalBest(t, store, old.Kind, old.MapID, 0, uin)
	if formal.Mine.Entry == nil || formal.Mine.Entry.Result.ID != old.ID {
		t.Fatalf("fixture lost its separate certified result: %+v", formal.Mine)
	}
	before := []int{contestTableCount(t, store, "contest_runs"), contestTableCount(t, store, "contest_selected_results"), contestTableCount(t, store, "contest_reward_days")}
	// Official archive verification contention must not hide a saved PB.
	store.contestBestMu.Lock()
	requirePersonalRecord(t, store, best)
	store.contestBestMu.Unlock()
	if got, err := store.ContestSelection(t.Context(), uin, best.Kind, worse.FinishedAt); err != nil || got != worse.ID {
		t.Fatalf("personal record changed today's choice: %s %v", got, err)
	}
	after := []int{contestTableCount(t, store, "contest_runs"), contestTableCount(t, store, "contest_selected_results"), contestTableCount(t, store, "contest_reward_days")}
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("read changed contest/reward history: %v -> %v", before, after)
	}
	path := filepath.Join(filepath.Dir(store.ContestArchiveRoot()), "players.sqlite")
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	requirePersonalRecord(t, reopened, best)
}

func TestContestPersonalRecordSeparatesPlayersMapsModesAndUint64(t *testing.T) {
	store := newRankingTestStore(t)
	now := time.Date(2026, 10, 10, 9, 0, 0, 0, rankingLocation)
	for _, uin := range []uint32{1000001, 1000002} {
		saveRankingTestProfile(t, store, uin, 0, 0)
	}
	speed := finishHistoricalFixture(t, store, contestFixture(1, 1000001, contests.Speedrun, now), ContestFinish{Status: "cleared", ElapsedMS: 60000}, false)
	peer := finishHistoricalFixture(t, store, contestFixture(2, 1000002, contests.Speedrun, now), ContestFinish{Status: "cleared", ElapsedMS: 1000}, false)
	other := contestFixture(3, speed.UIN, speed.Kind, now.Add(time.Hour))
	other.MapID = 1700
	other = finishHistoricalFixture(t, store, other, ContestFinish{Status: "cleared", ElapsedMS: 2000}, false)
	var low contests.Result
	for i, pair := range [][2]uint32{{1400, 60000}, {1700, 1000}, {1400, 30000}} {
		r := contestFixture(10+i, speed.UIN, contests.LowTier, now.AddDate(0, 0, i))
		tier := byte(7)
		r.CombatTier, r.CombatHP, r.CombatRole = &tier, pair[0], 2
		r = finishHistoricalFixture(t, store, r, ContestFinish{Status: "cleared", ElapsedMS: pair[1]}, false)
		if i == 2 {
			low = r
		}
	}
	damage := finishHistoricalFixture(t, store, contestFixture(20, speed.UIN, contests.Damage, now), ContestFinish{Status: "timeout", ElapsedMS: 300000, Damage: ^uint64(0)}, false)
	finishHistoricalFixture(t, store, contestFixture(21, speed.UIN, contests.Damage, now.AddDate(0, 0, 1)), ContestFinish{Status: "failed", ElapsedMS: 1000, Damage: uint64(1) << 63}, false)
	for _, want := range []contests.Result{speed, peer, other, low, damage} {
		requirePersonalRecord(t, store, want)
	}
}

func TestContestPersonalRecordNoResultCancellationAndIdentityFailure(t *testing.T) {
	store := newRankingTestStore(t)
	if record, err := store.ContestPersonalRecord(t.Context(), 1000001, contests.Speedrun, 1649); err != nil || record != nil {
		t.Fatalf("empty record: %+v %v", record, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if record, err := store.ContestPersonalRecord(ctx, 1000001, contests.Speedrun, 1649); !errors.Is(err, context.Canceled) || record != nil {
		t.Fatalf("cancellation became an empty record: %+v %v", record, err)
	}
	if _, err := store.ContestPersonalRecord(t.Context(), 0, contests.Speedrun, 1649); err == nil {
		t.Fatal("anonymous read accepted")
	}
	saveRankingTestProfile(t, store, 1000001, 0, 0)
	r := finishHistoricalFixture(t, store, contestFixture(1, 1000001, contests.Speedrun, time.Now()), ContestFinish{Status: "cleared", ElapsedMS: 10000}, false)
	if _, err := store.db.Exec(`UPDATE contest_runs SET result_json=json_set(result_json,'$.uin',1000002) WHERE id=?`, r.ID); err != nil {
		t.Fatal(err)
	}
	if record, err := store.ContestPersonalRecord(t.Context(), r.UIN, r.Kind, r.MapID); err == nil || record != nil {
		t.Fatalf("mismatched identity supplied a personal record: %+v %v", record, err)
	}
}
