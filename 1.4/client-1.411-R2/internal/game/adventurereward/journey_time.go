package adventurereward

// JourneyTimeThresholdMS is a fixed route-ID policy, independent of daily
// selection, difficulty, score and client-supplied clocks. Zero is ineligible.
func JourneyTimeThresholdMS(routeID uint32) uint32 {
	var minutes uint32
	switch routeID {
	case 1, 2:
		minutes = 8
	case 3:
		minutes = 5
	case 4, 13:
		minutes = 12
	case 5, 6, 7:
		minutes = 6
	case 12:
		minutes = 3
	}
	return minutes * 60_000
}

// JourneyTimeSpeedrunThresholdMS is the user-confirmed whole-route speedrun
// line. A journey strictly shorter than it earns one +40% step; exact equality
// earns nothing. Its values never overlap JourneyTimeThresholdMS, so a single
// award can only take the fast or the slow step, never both.
func JourneyTimeSpeedrunThresholdMS(routeID uint32) uint32 {
	switch routeID {
	case 1:
		return 330_000
	case 2:
		return 240_000
	case 3, 7:
		return 150_000
	case 4:
		return 420_000
	case 5, 6:
		return 180_000
	case 13:
		return 360_000
	case 12:
		return 50_000
	}
	return 0
}

// JourneyTimePercent gives one step from the whole-journey clock: +40% only
// while strictly below the speedrun line, the existing doubling only while
// strictly above the retained timeout line, and 100% inside/at either bound.
// Callers provide the server battle's frozen elapsed milliseconds; zero or an
// unknown route never infers a start time and never earns a bonus. This does
// not restore the retired 10/25/50/80-minute award ladder.
func JourneyTimePercent(routeID, elapsedMS uint32) uint32 {
	if threshold := JourneyTimeSpeedrunThresholdMS(routeID); threshold != 0 && elapsedMS > 0 && elapsedMS < threshold {
		return 140
	}
	if threshold := JourneyTimeThresholdMS(routeID); threshold != 0 && elapsedMS > threshold {
		return 200
	}
	return 100
}
