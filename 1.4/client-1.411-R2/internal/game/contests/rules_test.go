package contests

import (
	"testing"
	"time"
)

func resultFor(uin uint32, kind Kind, value uint64) Result {
	r := Result{ID: "0123456789abcdef0123456789abcdef", UIN: uin, Kind: kind, MapID: DamageMapID, StartedAt: time.Unix(1, 0), FinishedAt: time.Unix(301, 0), Status: "cleared", InformationComplete: true, VideoComplete: true}
	if kind == Damage {
		r.ElapsedMS = 300000
		r.Damage = value
	} else {
		r.ElapsedMS = uint32(value)
	}
	return r
}

func TestRankPreservesFailedRecordsAndRequiresFirstPlaceVideo(t *testing.T) {
	failed := resultFor(1, Speedrun, 10)
	failed.Status = "failed"
	slower := resultFor(2, Speedrun, 200)
	faster := resultFor(3, Speedrun, 100)
	rows := Rank(Speedrun, []Result{failed, slower, faster})
	if len(rows) != 2 || rows[0].Result.UIN != 3 || rows[1].Rank != 2 {
		t.Fatalf("speed ranks %+v", rows)
	}
	missing := resultFor(1, Damage, 1000)
	missing.VideoComplete = false
	recorded := resultFor(2, Damage, 900)
	other := resultFor(3, Damage, 800)
	other.VideoComplete = false
	rows = Rank(Damage, []Result{other, missing, recorded})
	if len(rows) != 3 || !rows[0].PendingFirstPlace || rows[0].Rank != 0 || rows[1].Rank != 1 || rows[2].Rank != 2 {
		t.Fatalf("damage ranks %+v", rows)
	}
	if CouragePercent(Damage, rows[0].Rank) != 0 {
		t.Fatal("unrecorded leader received a bonus")
	}
	faster.VideoComplete = false
	rows = Rank(Speedrun, []Result{faster, slower})
	if len(rows) != 2 || !rows[0].PendingFirstPlace || rows[1].Rank != 1 {
		t.Fatalf("unrecorded speedrun retained first place: %+v", rows)
	}
}

func TestCourageAwardBoundaries(t *testing.T) {
	for _, tc := range []struct {
		kind Kind
		rank int
		want uint32
	}{
		{Speedrun, 0, 0}, {Speedrun, 1, 30}, {Speedrun, 3, 30}, {Speedrun, 4, 25}, {Speedrun, 6, 25}, {Speedrun, 7, 20}, {Speedrun, 10, 20}, {Speedrun, 11, 0},
		{Damage, 1, 30}, {Damage, 10, 30}, {Damage, 11, 25}, {Damage, 20, 25}, {Damage, 21, 20}, {Damage, 30, 20}, {Damage, 31, 15}, {Damage, 40, 15}, {Damage, 41, 10}, {Damage, 50, 10}, {Damage, 51, 0},
	} {
		if got := CouragePercent(tc.kind, tc.rank); got != tc.want {
			t.Fatalf("%s rank %d=%d want %d", tc.kind, tc.rank, got, tc.want)
		}
	}
}

func TestRankTiesRemainStableAndExcludeLateDamage(t *testing.T) {
	one, two := resultFor(1, Damage, 300), resultFor(2, Damage, 300)
	late := resultFor(3, Damage, 900)
	late.ElapsedMS = 300001
	incomplete := resultFor(4, Damage, 1000)
	incomplete.InformationComplete = false
	rows := Rank(Damage, []Result{two, late, incomplete, one})
	if len(rows) != 2 || rows[0].Result.UIN != 1 || rows[1].Result.UIN != 2 {
		t.Fatalf("unstable/invalid leaderboard %+v", rows)
	}
}
