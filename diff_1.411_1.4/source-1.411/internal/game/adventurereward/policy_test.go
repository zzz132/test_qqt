package adventurereward

import (
	"math"
	"testing"
	"time"
)

func TestPermanentAndDailyBonusesCoverEveryStage(t *testing.T) {
	for _, route := range DailyRoutes() {
		for mapID := route.FirstMap; mapID <= route.LastMap; mapID++ {
			ordinary := ForMap(mapID, 0, "2026-10-04")
			selected := ForMap(mapID, route.ID, "2026-10-04")
			if ordinary.Multiplier() != route.PermanentMultiplier || selected.Multiplier() != 2*route.PermanentMultiplier {
				t.Fatalf("map %d: ordinary=%+v selected=%+v", mapID, ordinary, selected)
			}
		}
	}
	for _, mapID := range []uint32{0, 11, 1601, 1606, 1623, 1627, 1633, 1648} {
		if got := ForMap(mapID, 6, "2026-10-04").Multiplier(); got != 1 {
			t.Fatalf("unaffected map %d multiplier %g", mapID, got)
		}
	}
	if got := Award(101, 6); got != 606 {
		t.Fatal(got)
	}
	if got := Award(0, 6); got != 0 {
		t.Fatal("zero courage became positive")
	}
	if got := Award(math.MaxUint32, 6); got != math.MaxUint32 {
		t.Fatal("award overflow", got)
	}
}

func TestGameDayRolloverUsesUTCPlusEight(t *testing.T) {
	now := time.Date(2026, 10, 4, 15, 59, 59, 0, time.UTC)
	day, reset := DayAt(now)
	if day != "2026-10-04" || reset.Sub(now) != time.Second {
		t.Fatal(day, reset)
	}
	nextDay, nextReset := DayAt(now.Add(time.Second))
	if nextDay != "2026-10-05" || nextReset.Sub(reset) != 24*time.Hour {
		t.Fatal(nextDay, nextReset)
	}
	japan := now.In(time.FixedZone("Japan", 9*60*60))
	if same, _ := DayAt(japan); same != day {
		t.Fatal("host timezone changed the game day")
	}
}

func TestLostForestDailyCourageIsIndependentOfMaterialDropMultiplier(t *testing.T) {
	route, ok := LookupRoute(13)
	if !ok || route.Name != "迷失森林" || route.FirstMap != 1800 || route.LastMap != 1804 || route.PermanentMultiplier != 1.5 {
		t.Fatalf("Lost Forest daily route missing: %+v", route)
	}
	for mapID := uint32(1800); mapID <= 1804; mapID++ {
		if ForMap(mapID, 13, "2026-10-05").Multiplier() != 3 || ForMap(mapID, 12, "2026-10-05").Multiplier() != 1.5 {
			t.Fatalf("map %d did not distinguish today's courage from permanent material drops", mapID)
		}
	}
}
