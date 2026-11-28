package adventurereward

import (
	"fmt"
	"reflect"
	"testing"
)

func TestRouteSpeedrunNineThresholdsStrictFastStepAndOldTimeoutRetained(t *testing.T) {
	for _, tc := range []struct {
		id, first, last, fast, minutes uint32
	}{
		{1, 1601, 1606, 330_000, 8}, {2, 1607, 1611, 240_000, 8},
		{3, 1612, 1615, 150_000, 5}, {4, 1616, 1622, 420_000, 12},
		{5, 1623, 1627, 180_000, 6}, {6, 1628, 1632, 180_000, 6},
		{7, 1633, 1636, 150_000, 6}, {12, 1649, 1650, 50_000, 3},
		{13, 1800, 1804, 360_000, 12},
	} {
		t.Run(fmt.Sprint(tc.id), func(t *testing.T) {
			slow := tc.minutes * 60_000
			if got := JourneyTimeSpeedrunThresholdMS(tc.id); got != tc.fast {
				t.Fatalf("route%d speedrun=%d want%d", tc.id, got, tc.fast)
			}
			if got := JourneyTimeThresholdMS(tc.id); got != slow {
				t.Fatalf("route%d old timeout=%d want%d", tc.id, got, slow)
			}
			if tc.fast >= slow {
				t.Fatalf("route%d fast/slow bands overlap: %d/%d", tc.id, tc.fast, slow)
			}
			for mapID := tc.first; mapID <= tc.last; mapID++ {
				if p := ForMap(mapID, 0, "2026-11-18"); p.RouteID != tc.id {
					t.Fatalf("map%d resolved to route%d want%d", mapID, p.RouteID, tc.id)
				}
			}
			for _, bound := range []struct{ elapsed, want uint32 }{
				{0, 100}, {1, 140}, {tc.fast - 1, 140}, {tc.fast, 100}, {tc.fast + 1, 100},
				{slow - 1, 100}, {slow, 100}, {slow + 1, 200}, {slow * 2, 200}, {^uint32(0), 200},
			} {
				if got := JourneyTimePercent(tc.id, bound.elapsed); got != bound.want {
					t.Fatalf("route%d elapsed%d percent%d want%d", tc.id, bound.elapsed, got, bound.want)
				}
			}
			if got := AwardWithTime(100, 1, JourneyTimePercent(tc.id, 1)); got != 140 {
				t.Fatalf("route%d fast step award=%d want140", tc.id, got)
			}
			if got := AwardWithTime(100, 1, JourneyTimePercent(tc.id, slow+1)); got != 200 {
				t.Fatalf("route%d retained slow award=%d want200", tc.id, got)
			}
		})
	}
	for _, id := range []uint32{0, 8, 9, 10, 11, 14, 15, ^uint32(0)} {
		if JourneyTimeSpeedrunThresholdMS(id) != 0 || JourneyTimePercent(id, 1) != 100 || JourneyTimePercent(id, ^uint32(0)) != 100 {
			t.Fatalf("unknown route%d gained a time step", id)
		}
	}
}

func TestRouteJourneyNineRealIDsAndStrictSingleDoubling(t *testing.T) {
	for _, tc := range []struct{ id, first, last, minutes uint32 }{
		{1, 1601, 1606, 8}, {2, 1607, 1611, 8}, {3, 1612, 1615, 5},
		{4, 1616, 1622, 12}, {5, 1623, 1627, 6}, {6, 1628, 1632, 6},
		{7, 1633, 1636, 6}, {12, 1649, 1650, 3}, {13, 1800, 1804, 12},
	} {
		t.Run(fmt.Sprint(tc.id), func(t *testing.T) {
			threshold := tc.minutes * 60_000
			if got := JourneyTimeThresholdMS(tc.id); got != threshold {
				t.Fatalf("route%d threshold=%d want%d", tc.id, got, threshold)
			}
			for mapID := tc.first; mapID <= tc.last; mapID++ {
				if p := ForMap(mapID, 0, "2026-10-24"); p.RouteID != tc.id {
					t.Fatalf("actual map%d route=%+v wantID%d", mapID, p, tc.id)
				}
			}
			for _, elapsed := range []uint32{0, threshold - 1, threshold, threshold + 1, 600_000, 1_500_000, 3_000_000, 4_800_000, ^uint32(0)} {
				want := uint32(100)
				if elapsed > threshold {
					want = 200
				}
				if got := JourneyTimePercent(tc.id, elapsed); got != want {
					t.Fatalf("route%d elapsed%d percent%d want%d", tc.id, elapsed, got, want)
				}
			}
		})
	}
}

func TestRouteJourneyForestRestorationAndDailyPoolUnchanged(t *testing.T) {
	var ids []uint32
	for _, r := range DailyRoutes() {
		ids = append(ids, r.ID)
	}
	if !reflect.DeepEqual(ids, []uint32{12, 6, 3, 2, 4, 13}) {
		t.Fatal("time policy changed the daily pool", ids)
	}
	for mapID := uint32(1800); mapID <= 1804; mapID++ {
		ordinary, daily := ForMap(mapID, 0, "2026-10-24"), ForMap(mapID, 13, "2026-10-24")
		if ordinary.Multiplier() != 1.5 || daily.Multiplier() != 3 {
			t.Fatal("lost forest+50% or daily group changed", ordinary, daily)
		}
		if got := AwardWithTime(100, ordinary.Multiplier(), JourneyTimePercent(13, 720_000)); got != 150 {
			t.Fatal("exact12min", got)
		}
		if got := AwardWithTime(100, ordinary.Multiplier(), JourneyTimePercent(13, 720_001)); got != 300 {
			t.Fatal("strictlyover12min", got)
		}
	}
	for _, mapID := range []uint32{1601, 1623, 1633} {
		p := ForMap(mapID, ForMap(mapID, 0, "day").RouteID, "day")
		if p.DailyMultiplier != 1 || p.Multiplier() != 1 {
			t.Fatal("timed-only route entered today's bonus", p)
		}
	}
	for _, id := range []uint32{0, 8, 9, 10, 11, 14, ^uint32(0)} {
		if JourneyTimeThresholdMS(id) != 0 || JourneyTimePercent(id, ^uint32(0)) != 100 {
			t.Fatal("unknown/unlisted route gained a bonus", id)
		}
	}
	for _, mapID := range []uint32{0, 11, 1599, 1637, 1640, 1643, 1646, 1651, 1799, 1805, 1900} {
		if p := ForMap(mapID, 13, "day"); p.RouteID != 0 || p.Multiplier() != 1 {
			t.Fatal("unknown/unlisted map gained a policy", mapID, p)
		}
	}
}
