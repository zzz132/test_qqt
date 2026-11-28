package persistence

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"qqtang/internal/game/contests"
)

func contestFixture(id int, uin uint32, kind contests.Kind, now time.Time) contests.Result {
	mapID := uint32(1649)
	if kind == contests.Damage {
		mapID = contests.DamageMapID
	}
	return contests.Result{ID: fmt.Sprintf("%032x", id), UIN: uin, Nickname: "挑战玩家", Kind: kind,
		MapID: mapID, StartedAt: now, Status: "running", Metadata: []byte(`{"role":1,"seed":42}`)}
}

func TestContestAttemptsAtomicAndNotRefunded(t *testing.T) {
	store := newRankingTestStore(t)
	saveRankingTestProfile(t, store, 1000001, 0, 0)
	ctx := context.Background()
	now := time.Date(2026, 10, 4, 8, 0, 0, 0, rankingLocation)
	for id := 1; id <= 3; id++ {
		r := contestFixture(id, 1000001, contests.Speedrun, now)
		used, err := store.StartContest(ctx, r)
		if err != nil || used != id {
			t.Fatalf("start %d: used=%d err=%v", id, used, err)
		}
		if _, err = store.FinishContest(ctx, r.ID, ContestFinish{Status: "quit", ElapsedMS: 100}, now.Add(time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	var wg sync.WaitGroup
	for id := 4; id < 8; id++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			_, err := store.StartContest(ctx, contestFixture(id, 1000001, contests.Speedrun, now))
			if !errors.Is(err, ErrContestAttemptsExhausted) {
				t.Errorf("limit bypass: %v", err)
			}
		}(id)
	}
	wg.Wait()
	if n, err := store.ContestAttempts(ctx, 1000001, now.AddDate(0, 0, 1)); err != nil || n != 0 {
		t.Fatalf("next day n=%d err=%v", n, err)
	}
	if _, err := store.StartContest(ctx, contestFixture(8, 1000001, contests.Speedrun, now.AddDate(0, 0, 1))); err != nil {
		t.Fatal(err)
	}
	if _, err := store.StartContest(ctx, contestFixture(9, 1000001, contests.Damage, now.AddDate(0, 0, 1))); !errors.Is(err, ErrContestActive) {
		t.Fatalf("parallel challenge: %v", err)
	}
	if err := store.InterruptContests(ctx, now.AddDate(0, 0, 1).Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if n, _ := store.ContestAttempts(ctx, 1000001, now.AddDate(0, 0, 1)); n != 1 {
		t.Fatalf("restart refunded attempt: %d", n)
	}
	if _, err := store.StartContest(ctx, contestFixture(9, 1000001, contests.Damage, now.AddDate(0, 0, 1).Add(time.Hour))); err != nil {
		t.Fatal(err)
	}
}

func TestContestSelectionPreservesHistoryAndYesterdayBonuses(t *testing.T) {
	store := newRankingTestStore(t)
	ctx := context.Background()
	day := time.Date(2026, 10, 3, 10, 0, 0, 0, rankingLocation)
	for uin := uint32(1000001); uin <= 1000012; uin++ {
		saveRankingTestProfile(t, store, uin, 0, 0)
		r := contestFixture(int(uin), uin, contests.Speedrun, day)
		if _, err := store.StartContest(ctx, r); err != nil {
			t.Fatal(err)
		}
		if _, err := store.FinishContest(ctx, r.ID, ContestFinish{Status: "cleared", ElapsedMS: (uin - 1000000) * 1000, InformationComplete: true, VideoComplete: true, ArchiveSHA256: fmt.Sprintf("%064x", 1)}, day.Add(time.Minute)); err != nil {
			t.Fatal(err)
		}
		if err := store.SelectContest(ctx, uin, r.ID, day.Add(time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	// A failed later attempt is retained without replacing a selected victory.
	fail := contestFixture(77, 1000001, contests.Speedrun, day.Add(time.Hour))
	if _, err := store.StartContest(ctx, fail); err != nil {
		t.Fatal(err)
	}
	if _, err := store.FinishContest(ctx, fail.ID, ContestFinish{Status: "failed", ElapsedMS: 2000, ClearedStages: 1}, day.Add(time.Hour+time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := store.SelectContest(ctx, 1000002, fail.ID, day.Add(time.Hour+time.Minute)); err == nil {
		t.Fatal("selected another player's run")
	}
	history, err := store.ContestHistory(ctx, 1000001, contests.Speedrun, 0)
	if err != nil || len(history) != 2 {
		t.Fatalf("history=%+v err=%v", history, err)
	}
	// Damage victory adds 30%, even for rank 12 speedrunner, without summing.
	damage := contestFixture(88, 1000012, contests.Damage, day.Add(time.Hour))
	if _, err = store.StartContest(ctx, damage); err != nil {
		t.Fatal(err)
	}
	if _, err = store.FinishContest(ctx, damage.ID, ContestFinish{Status: "timeout", ElapsedMS: 300000, Damage: 99999, InformationComplete: true, VideoComplete: true, ArchiveSHA256: fmt.Sprintf("%064x", 1)}, day.Add(time.Hour+5*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err = store.SelectContest(ctx, 1000012, damage.ID, day.Add(time.Hour+5*time.Minute)); err != nil {
		t.Fatal(err)
	}
	for uin, want := range map[uint32]uint32{1000001: 30, 1000004: 25, 1000007: 20, 1000011: 0, 1000012: 30} {
		got, err := store.ContestCourageBonus(ctx, uin, day.AddDate(0, 0, 1))
		if err != nil || got != want {
			t.Fatalf("bonus %d=%d want %d err=%v", uin, got, want, err)
		}
	}
	if err = store.SelectContest(ctx, 1000001, fail.ID, day.AddDate(0, 0, 1)); err == nil {
		t.Fatal("rewrote yesterday after sealing")
	}
	if got, err := store.ContestCourageBonus(ctx, 1000001, day.AddDate(0, 0, 1).Add(time.Hour)); err != nil || got != 30 {
		t.Fatalf("sealed bonus=%d err=%v", got, err)
	}
}
