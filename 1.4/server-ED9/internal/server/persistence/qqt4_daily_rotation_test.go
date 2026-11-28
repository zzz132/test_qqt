package persistence

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"qqtang/internal/game/adventurereward"
)

func TestQQT4DailyRotationRandomStableConcurrentAndRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "synthetic.sqlite")
	store, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 10, 18, 4, 0, 0, 0, time.UTC)
	first, err := store.DailyRotationAt(t.Context(), now)
	if err != nil {
		t.Fatal(err)
	}
	if !validDailyCompetitiveMode(first.CompetitiveMode) {
		t.Fatal(first)
	}
	if _, ok := adventurereward.LookupRoute(first.AdventureRoute); !ok {
		t.Fatal(first)
	}
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, e := store.DailyRotationAt(context.Background(), now)
			if e != nil || got != first {
				t.Errorf("concurrent draw changed: %+v %v", got, e)
			}
		}()
	}
	wg.Wait()
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	got, err := store.DailyRotationAt(t.Context(), now)
	if err != nil || got != first {
		t.Fatal("restart rerolled", got, err)
	}
}

func TestQQT4DailyRotationTomorrowBothMidnightAndExpires(t *testing.T) {
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "synthetic.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	now := time.Date(2026, 10, 18, 15, 59, 59, 0, time.UTC)
	before, err := store.DailyRotationAt(t.Context(), now)
	if err != nil {
		t.Fatal(err)
	}
	mode, route := uint32(8), uint32(13)
	if err := store.SetTomorrowDailyRotation(t.Context(), now, "2026-10-19", &mode, &route); err != nil {
		t.Fatal(err)
	}
	after, err := store.DailyRotationAt(t.Context(), now)
	if err != nil {
		t.Fatal(err)
	}
	if after.CompetitiveMode != before.CompetitiveMode || after.AdventureRoute != before.AdventureRoute || after.TomorrowCompetitiveMode != 8 || after.TomorrowAdventureRoute != 13 {
		t.Fatal(after, before)
	}
	mode = 6
	if err := store.SetTomorrowDailyRotation(t.Context(), now, "2026-10-19", &mode, nil); err != nil {
		t.Fatal(err)
	}
	midnight := now.Add(time.Second)
	next, err := store.DailyRotationAt(t.Context(), midnight)
	if err != nil {
		t.Fatal(err)
	}
	if next.Day != "2026-10-19" || next.CompetitiveMode != 6 || next.AdventureRoute != 13 || next.TomorrowCompetitiveMode != 0 || next.TomorrowAdventureRoute != 0 {
		t.Fatal(next)
	}
	if err := store.SetTomorrowDailyRotation(t.Context(), midnight, "2026-10-19", &mode, &route); err == nil {
		t.Fatal("stale page changed today")
	}
	// Tomorrow's next draw is automatic; the old date's override cannot repeat.
	later, err := store.DailyRotationAt(t.Context(), midnight.AddDate(0, 0, 1))
	if err != nil || later.Day != "2026-10-20" || !validDailyCompetitiveMode(later.CompetitiveMode) {
		t.Fatal(later, err)
	}
}

func TestQQT4DailyRotationCancellationInvalidAndOmitted(t *testing.T) {
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "synthetic.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	now := time.Date(2026, 10, 18, 1, 0, 0, 0, time.UTC)
	mode, route, zero, bad := uint32(1), uint32(6), uint32(0), uint32(999)
	if err := store.SetTomorrowDailyRotation(t.Context(), now, "2026-10-19", &mode, &route); err != nil {
		t.Fatal(err)
	}
	if err := store.SetTomorrowDailyRotation(t.Context(), now, "2026-10-19", &zero, nil); err != nil {
		t.Fatal(err)
	}
	want, err := store.DailyRotationAt(t.Context(), now)
	if err != nil {
		t.Fatal(err)
	}
	if want.TomorrowCompetitiveMode != 0 || want.TomorrowAdventureRoute != 6 {
		t.Fatal(want)
	}
	for _, test := range []struct {
		day         string
		mode, route *uint32
	}{
		{"2026-10-18", &mode, &route}, {"2026-10-20", &mode, &route}, {"2026-02-30", &mode, &route},
		{"2026-10-19", &bad, &route}, {"2026-10-19", &mode, &bad}, {"2026-10-19", nil, nil},
	} {
		if e := store.SetTomorrowDailyRotation(t.Context(), now, test.day, test.mode, test.route); e == nil {
			t.Fatal("invalid accepted", test)
		}
	}
	got, err := store.DailyRotationAt(t.Context(), now)
	if err != nil || got != want {
		t.Fatal("invalid update was not atomic", got, err)
	}
}
