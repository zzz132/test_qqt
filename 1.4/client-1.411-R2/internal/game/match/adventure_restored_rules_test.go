package match

import "testing"

func TestRestoredAdventureNoJourneyTimeGainRetainsShortRunRules(t *testing.T) {
	for _, ms := range []uint32{40_000, 599_999, 600_000, 600_001, 1_500_000, 3_000_000, 4_800_000, ^uint32(0)} {
		if got := AdventureExperienceTimePercent(ms); got != 100 {
			t.Errorf("%dms ordinary XP=%d%% want100%%", ms, got)
		}
	}
	if AdventureExperienceTimePercent(39_999) != 30 || AdventureExperiencePenaltyMultiplier(29_999) != 10 || AdventureCouragePenaltyMultiplier(5_000) != 100 {
		t.Fatal("removing long-run gains changed the retained short-run rules")
	}
}
