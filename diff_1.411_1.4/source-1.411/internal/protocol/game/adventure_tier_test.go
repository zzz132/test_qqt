package game

import "testing"

func TestAdventureTierUsesOnlyUnlockedCombatAttributes(t *testing.T) {
	actual1400 := AdventureRanks()[9].MinPoints + 23
	actual1700 := AdventureRanks()[10].MinPoints + 67
	lev9, lev10, lev0, lev40, invalid := byte(9), byte(10), byte(0), byte(40), byte(41)
	for _, test := range []struct {
		name     string
		points   int64
		override *byte
		want     int64
	}{
		{"1400 cannot select 1700", actual1400, &lev10, actual1400},
		{"1700 can select 1400", actual1700, &lev9, AdventureRanks()[9].MinPoints},
		{"same tier retains exact courage", actual1700, &lev10, actual1700},
		{"off restores real attributes", actual1700, nil, actual1700},
		{"level zero is selectable", actual1700, &lev0, 0},
		{"penalty removes previously unlocked tier", actual1400, &lev10, actual1400},
		{"extended balance can select legacy tier", MaxAdventureExperience, &lev9, AdventureRanks()[9].MinPoints},
		{"extended tier survives DWORD conversion", MaxAdventureExperience, &lev40, MaxAdventureExperience},
		{"invalid persisted override fails closed", actual1400, &invalid, actual1400},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := AdventureCombatPoints(test.points, test.override); got != test.want {
				t.Fatalf("combat lookup %d, want %d", got, test.want)
			}
			if got := AdventureCombatClientPoints(test.points, test.override); got != AdventureClientPoints(test.want) {
				t.Fatalf("native projection %d", got)
			}
		})
	}
	if stats := AdventureStatsForLevel(9); stats.HP != 1400 || stats.BombCount != 5 || stats.BombPower != 1100 || stats.Speed != 4 || stats.BombRecoverySeconds != 1 {
		t.Fatalf("1400 tier must replace the whole row: %+v", stats)
	}
}

func TestAdventureTierValidationAndEveryUnlockedCeiling(t *testing.T) {
	for actual := byte(0); actual <= MaxAdventureLevel; actual++ {
		points := AdventureRanks()[actual].MinPoints
		for selected := byte(0); selected <= MaxAdventureLevel; selected++ {
			got := AdventureRankForPoints(AdventureCombatPoints(points, &selected)).Level
			if got != min(actual, selected) {
				t.Fatalf("real/selected/effective = %d/%d/%d", actual, selected, got)
			}
		}
	}
	profile := DefaultPlayerProfile()
	bad := byte(41)
	profile.AdventureTierOverride = &bad
	if profile.Validate() == nil {
		t.Fatal("invalid editable JSON override accepted")
	}
}
