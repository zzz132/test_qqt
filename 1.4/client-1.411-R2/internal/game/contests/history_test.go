package contests

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"
)

func historicalFixture(id int, uin uint32, kind Kind, value uint64) Result {
	r := resultFor(uin, kind, value)
	r.ID = fmt.Sprintf("%032x", id)
	r.ArchiveSHA256 = strings.Repeat("a", 64)
	return r
}

func TestContestHistoricalSortKeepsUnsignedDamageAndNanosecondTies(t *testing.T) {
	maximum := historicalFixture(1, 2, Damage, ^uint64(0))
	high := historicalFixture(2, 1, Damage, uint64(1)<<63)
	low := historicalFixture(3, 3, Damage, 9)
	rows := []Result{low, high, maximum}
	sort.Slice(rows, func(i, j int) bool {
		a, _ := HistoricalScoreKey(rows[i])
		b, _ := HistoricalScoreKey(rows[j])
		return a < b
	})
	if rows[0].Damage != ^uint64(0) || rows[1].Damage != uint64(1)<<63 {
		t.Fatalf("uint64 historical order: %+v", rows)
	}
	earlier := historicalFixture(5, 90, Speedrun, 1000)
	later := historicalFixture(4, 1, Speedrun, 1000)
	earlier.FinishedAt = time.Date(2026, 10, 10, 3, 0, 0, 0, time.UTC)
	later.FinishedAt = earlier.FinishedAt.Add(time.Nanosecond).In(time.FixedZone("UTC+8", 8*3600))
	a, _ := HistoricalScoreKey(earlier)
	b, _ := HistoricalScoreKey(later)
	if a >= b {
		t.Fatalf("whole-second/fractional ordering reversed: %q >= %q", a, b)
	}
	later.FinishedAt = earlier.FinishedAt
	b, _ = HistoricalScoreKey(later)
	if b >= a {
		t.Fatal("equal finish times did not use account ID")
	}
	later.UIN = earlier.UIN
	b, _ = HistoricalScoreKey(later)
	if b >= a {
		t.Fatal("equal account/time did not use run ID")
	}
}

func TestContestHistoricalLowHPUsesLockedWholeTierAndPreservesUnknownVersion(t *testing.T) {
	one := byte(1)
	r := historicalFixture(1, 1, LowTier, 10000)
	r.CombatTier, r.CombatHP = &one, 1000
	if _, ok := HistoricalScoreKey(r); !ok || HistoricalState(r) != "ranked" || r.RuleVersion != "" {
		t.Fatal("valid old record with unknown rules version was discarded or rewritten")
	}
	lower := r
	lower.CombatHP, lower.ElapsedMS = 500, 90000
	a, _ := HistoricalScoreKey(lower)
	b, _ := HistoricalScoreKey(r)
	if a >= b {
		t.Fatal("elapsed time beat lower locked HP")
	}
	sameHP := lower
	sameHP.ElapsedMS = 100
	a, _ = HistoricalScoreKey(sameHP)
	b, _ = HistoricalScoreKey(lower)
	if a >= b {
		t.Fatal("same locked HP did not compare elapsed milliseconds")
	}
	for _, status := range []string{"failed", "quit", "running", "interrupted"} {
		bad := r
		bad.Status = status
		if _, ok := HistoricalScoreKey(bad); ok {
			t.Fatalf("%s became a low-HP clear", status)
		}
	}
	r.CombatTier = nil
	if _, ok := HistoricalScoreKey(r); ok || HistoricalState(r) != "unknown_combat" {
		t.Fatal("missing legacy locked tier was guessed")
	}
}

func TestContestHistoricalInformationAndDamageAdmission(t *testing.T) {
	r := historicalFixture(1, 1, Speedrun, 1000)
	r.InformationComplete = false
	if _, ok := HistoricalScoreKey(r); !ok || HistoricalState(r) != "incomplete" {
		t.Fatal("incomplete candidate must remain distinguishable from a formal score")
	}
	r = historicalFixture(2, 1, Damage, 42)
	r.Status, r.ElapsedMS = "failed", 1234
	if _, ok := HistoricalScoreKey(r); !ok {
		t.Fatal("legal early-death damage settlement was changed")
	}
	r.ElapsedMS = 300001
	if _, ok := HistoricalScoreKey(r); ok || HistoricalState(r) != "invalid_clock" {
		t.Fatal("post-five-minute damage was admitted")
	}
	r.ElapsedMS, r.Damage = 300000, 0
	if _, ok := HistoricalScoreKey(r); ok || HistoricalState(r) != "no_damage" {
		t.Fatal("zero damage became a record")
	}
}

func TestContestHistoricalReplayContextAndActualCoverage(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := OpenReplayContext(ctx, t.TempDir(), fmt.Sprintf("%032x", 1), strings.Repeat("a", 64)); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled verification: %v", err)
	}
	for _, tc := range []struct {
		frames []uint32
		ms     uint32
		want   bool
	}{
		{[]uint32{0, 1000}, 1000, true},
		{[]uint32{0}, 1000, false},
		{[]uint32{0, 6000}, 6000, false},
		{[]uint32{6000, 7000}, 7000, false},
		{[]uint32{0, 1000}, 4000, false},
	} {
		replay := &Replay{}
		for _, ms := range tc.frames {
			replay.frames = append(replay.frames, archivedFrame{elapsed: ms})
		}
		if got := replay.CompleteVideo(tc.ms); got != tc.want {
			t.Fatalf("coverage %v at %d: got %v want %v", tc.frames, tc.ms, got, tc.want)
		}
	}
}
