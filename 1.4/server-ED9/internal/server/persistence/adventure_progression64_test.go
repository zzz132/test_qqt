package persistence

import (
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
)

func TestCourageCapDecoupledFromLevelFortyThresholdInSQLite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "players.sqlite")
	store, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	const uin uint32 = 1000003
	oldCap := game.FinalAdventureLevelPoints
	newCap := game.MaxAdventureExperience
	if oldCap != 47_195_712_785 || newCap != 10_000_000_000_000 || game.MinAdventureExperience != -47_195_712_785 {
		t.Fatalf("cap/threshold/floor constants = %d/%d/%d", newCap, oldCap, game.MinAdventureExperience)
	}
	// Both sides of the former cap and the new exact limit must round-trip
	// through a real SQLite file, including the last representable point and
	// the first rejected one.
	for index, points := range []int64{oldCap - 1, oldCap, oldCap + 1, newCap - 1, newCap, game.MinAdventureExperience} {
		profile := game.DefaultPlayerProfile()
		profile.GameInfo.ExtPoint = points
		if err := store.Save(t.Context(), uin+uint32(index), profile); err != nil {
			t.Fatalf("save %d: %v", points, err)
		}
	}
	for _, points := range []int64{newCap + 1, game.MinAdventureExperience - 1} {
		profile := game.DefaultPlayerProfile()
		profile.GameInfo.ExtPoint = points
		if err := store.Save(t.Context(), uin+20, profile); err == nil {
			t.Fatalf("out-of-range courage %d accepted", points)
		}
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	for index, points := range []int64{oldCap - 1, oldCap, oldCap + 1, newCap - 1, newCap, game.MinAdventureExperience} {
		loaded, err := store.Load(t.Context(), uin+uint32(index))
		if err != nil || loaded.GameInfo.ExtPoint != points {
			t.Fatalf("64-bit courage %d after restart = %d / %v", points, loaded.GameInfo.ExtPoint, err)
		}
		if level := game.AdventureRankForPoints(loaded.GameInfo.ExtPoint).Level; points >= oldCap && level != 40 {
			t.Fatalf("courage %d rank level = %d", points, level)
		}
	}
	// The old cap is now only a level threshold: it must no longer saturate
	// settlement-style positive application.
	loaded, err := store.Load(t.Context(), uin+2)
	if err != nil {
		t.Fatal(err)
	}
	updated, change := game.ApplyAdventureExperience(loaded.GameInfo, 100)
	if updated.ExtPoint != oldCap+101 || change.AppliedPoints != 100 || change.Capped {
		t.Fatalf("positive cap still clamps at the old threshold: %+v / %+v", updated, change)
	}
}

func TestCourageAboveDWORDSurvivesRestartSettlementAndBaseRanking(t *testing.T) {
	path := filepath.Join(t.TempDir(), "players.sqlite")
	store, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	const uin uint32 = 1000001
	profile := game.DefaultPlayerProfile()
	profile.GameInfo.ExtPoint = 4_500_097_925
	if err := store.Save(t.Context(), uin, profile); err != nil {
		t.Fatal(err)
	}
	profile.GameInfo, _ = game.ApplyAdventureExperience(profile.GameInfo, 800)
	if err := store.SaveProfilesWithPetGrowth(t.Context(), map[uint32]game.PlayerProfile{uin: profile}, nil,
		map[uint32]BaseRankingChange{uin: {Courage: 400}}); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	loaded, err := store.Load(t.Context(), uin)
	if err != nil || loaded.GameInfo.ExtPoint != 4_500_098_725 {
		t.Fatalf("64-bit courage after restart = %d / %v", loaded.GameInfo.ExtPoint, err)
	}
	// Hourly boards exclude the current unfinished second bucket. Query just
	// after that bucket so the regression does not depend on elapsed wall time.
	ranks, err := store.PlayerRankings(t.Context(), time.Now().Add(time.Second), 100)
	if err != nil || len(ranks.Adventure) != 1 || ranks.Adventure[0].AdventurePoints != loaded.GameInfo.ExtPoint || ranks.Adventure[0].AdventureLevel != 35 {
		t.Fatalf("64-bit adventure ranking = %+v / %v", ranks.Adventure, err)
	}
	found := false
	for _, hour := range ranks.Hourly {
		for _, row := range hour.Courage {
			if row.UIN == uin {
				found = true
				if row.Change != 400 || row.AdventurePoints != loaded.GameInfo.ExtPoint {
					t.Fatalf("hourly ranking counted boosted or encoded courage: %+v", row)
				}
			}
		}
	}
	if !found {
		t.Fatal("64-bit settlement missing from hourly base ranking")
	}
	loaded.GameInfo.ExtPoint = game.MaxAdventureExperience
	if err := store.Save(t.Context(), uin, loaded); err != nil {
		t.Fatal(err)
	}
	loaded, err = store.Load(t.Context(), uin)
	if err != nil || loaded.GameInfo.ExtPoint != game.MaxAdventureExperience {
		t.Fatal("40-level courage cap did not persist")
	}
}
