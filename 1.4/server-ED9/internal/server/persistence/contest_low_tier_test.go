package persistence

import (
	"errors"
	"fmt"
	"qqtang/internal/game/contests"
	"strings"
	"testing"
	"time"
)

func lowTierFixture(id int, uin uint32, now time.Time) contests.Result {
	r := contestFixture(id, uin, contests.LowTier, now)
	tier := byte(9)
	r.CombatTier = &tier
	r.CombatHP = 1400
	r.CombatPoints = 10000
	return r
}

func TestContestIndependentDailyAllowancesAcrossThreeKinds(t *testing.T) {
	store := newRankingTestStore(t)
	ctx := t.Context()
	now := time.Now()
	uin := uint32(1000001)
	saveRankingTestProfile(t, store, uin, 0, 0)
	id := 0
	for _, kind := range []contests.Kind{contests.Speedrun, contests.LowTier, contests.Damage} {
		for n := 1; n <= 4; n++ {
			id++
			r := contestFixture(id, uin, kind, now)
			if kind == contests.LowTier {
				r = lowTierFixture(id, uin, now)
			}
			used, err := store.StartContest(ctx, r)
			if n == 4 && kind.DailyAttempts() > 0 {
				if !errors.Is(err, ErrContestAttemptsExhausted) {
					t.Fatalf("%s exceeded: %v", kind, err)
				}
				continue
			}
			if err != nil || used != n {
				t.Fatalf("%s attempt %d = %d %v", kind, n, used, err)
			}
			other := lowTierFixture(id+100, uin, now)
			if _, err = store.StartContest(ctx, other); !errors.Is(err, ErrContestActive) {
				t.Fatalf("overlapping events allowed: %v", err)
			}
			if _, err = store.FinishContest(ctx, r.ID, ContestFinish{Status: "quit", ElapsedMS: 100}, now.Add(time.Second)); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, kind := range []contests.Kind{contests.Speedrun, contests.LowTier} {
		if used, err := store.ContestAttemptsForKind(ctx, uin, kind, now.AddDate(0, 0, 1)); err != nil || used != 0 {
			t.Fatalf("next day %s %d %v", kind, used, err)
		}
	}
}

func TestContestThreeBoardsMaximumBonusIsSealedOnce(t *testing.T) {
	store := newRankingTestStore(t)
	ctx := t.Context()
	now := time.Date(2026, 10, 5, 10, 0, 0, 0, rankingLocation)
	target := uint32(1000008)
	for i := 1; i <= 12; i++ {
		uin := uint32(1000000 + i)
		saveRankingTestProfile(t, store, uin, 0, 0)
		for k, kind := range []contests.Kind{contests.Speedrun, contests.Damage, contests.LowTier} {
			r := contestFixture(k*100+i, uin, kind, now)
			if kind == contests.LowTier {
				r = lowTierFixture(k*100+i, uin, now)
				r.CombatHP = 1700
				if uin == target {
					r.CombatHP = 1400
				}
			}
			if _, err := store.StartContest(ctx, r); err != nil {
				t.Fatal(err)
			}
			damage := uint64(100 - i)
			if uin == target {
				damage = 1
			}
			f := ContestFinish{Status: "cleared", ElapsedMS: uint32(i * 1000), Damage: damage, InformationComplete: true, VideoComplete: true, ArchiveSHA256: strings.Repeat("a", 64)}
			if _, err := store.FinishContest(ctx, r.ID, f, now.Add(time.Minute)); err != nil {
				t.Fatal(err)
			}
			if err := store.SelectContest(ctx, uin, r.ID, now.Add(time.Minute)); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, tc := range []struct {
		kind  contests.Kind
		rank  int
		bonus uint32
	}{{contests.Speedrun, 8, 20}, {contests.Damage, 12, 25}, {contests.LowTier, 1, 30}} {
		mapID := uint32(1649)
		if tc.kind == contests.Damage {
			mapID = 1650
		}
		rows, err := store.ContestLeaderboard(ctx, ContestDay(now), tc.kind, mapID)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, e := range rows {
			if e.Result.UIN == target {
				found = true
				if e.Rank != tc.rank || contests.CouragePercent(tc.kind, e.Rank) != tc.bonus {
					t.Fatalf("%s %+v", tc.kind, e)
				}
			}
		}
		if !found {
			t.Fatalf("missing %s", tc.kind)
		}
	}
	for n := 0; n < 3; n++ {
		got, err := store.ContestCourageBonus(ctx, target, now.AddDate(0, 0, 1))
		if err != nil || got != 30 {
			t.Fatalf("max bonus=%d %v", got, err)
		}
	}
	var count int
	if err := store.db.QueryRow(`SELECT count(*) FROM contest_courage_bonuses WHERE day=? AND uin=?`, ContestDay(now.AddDate(0, 0, 1)), target).Scan(&count); err != nil || count != 1 {
		t.Fatalf("duplicate bonus rows=%d %v", count, err)
	}
}

func TestContestKindMigrationRetainsHistorySelectionsAndActiveLock(t *testing.T) {
	store := newRankingTestStore(t)
	ctx := t.Context()
	now := time.Now()
	uin := uint32(1000001)
	saveRankingTestProfile(t, store, uin, 0, 0)
	// Recreate the exact two-kind schema used by released servers.
	var runDDL, selectedDDL string
	for name, dest := range map[string]*string{"contest_runs": &runDDL, "contest_selected_results": &selectedDDL} {
		if err := store.db.QueryRow(`SELECT sql FROM sqlite_master WHERE name=?`, name).Scan(dest); err != nil {
			t.Fatal(err)
		}
	}
	for _, q := range []string{`DROP TABLE contest_selected_results`, `DROP TABLE contest_runs`, strings.ReplaceAll(runDDL, ",'lowtier'", ""), strings.ReplaceAll(selectedDDL, ",'lowtier'", "")} {
		if _, err := store.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	r := contestFixture(1, uin, contests.Speedrun, now)
	if _, err := store.StartContest(ctx, r); err != nil {
		t.Fatal(err)
	}
	if _, err := store.FinishContest(ctx, r.ID, ContestFinish{Status: "cleared", ElapsedMS: 1000}, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := store.SelectContest(ctx, uin, r.ID, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	active := contestFixture(2, uin, contests.Damage, now)
	if _, err := store.StartContest(ctx, active); err != nil {
		t.Fatal(err)
	}
	for n := 0; n < 2; n++ {
		tx, err := store.db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err = normalizeContestsTx(ctx, tx); err != nil {
			tx.Rollback()
			t.Fatal(err)
		}
		if err = tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	if id, err := store.ContestSelection(ctx, uin, contests.Speedrun, now); err != nil || id != r.ID {
		t.Fatalf("lost selection %s %v", id, err)
	}
	if saved, err := store.ContestResult(ctx, r.ID); err != nil || !saved.Finished() {
		t.Fatalf("lost history %+v %v", saved, err)
	}
	if _, err := store.StartContest(ctx, lowTierFixture(3, uin, now)); !errors.Is(err, ErrContestActive) {
		t.Fatalf("active lock lost %v", err)
	}
	// Database-level uniqueness and FK targets must also survive table rename.
	if _, err := store.db.Exec(`INSERT INTO contest_runs SELECT ?,uin,kind,map_id,attempt_day,status,started_utc,result_json,metadata_json FROM contest_runs WHERE id=?`, fmt.Sprintf("%032x", 4), active.ID); err == nil {
		t.Fatal("unique active index lost")
	}
	rows, err := store.db.Query(`PRAGMA foreign_key_check`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	if rows.Next() {
		t.Fatal("foreign key broken by migration")
	}
	rows.Close()
	if _, err := store.FinishContest(ctx, active.ID, ContestFinish{Status: "quit"}, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.StartContest(ctx, lowTierFixture(3, uin, now)); err != nil {
		t.Fatal(err)
	}
}
