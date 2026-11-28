package probe

import (
	"math"
	"time"

	"qqtang/internal/protocol/game"
)

// Boss keeps its existing base allowance/caps. Account/calendar boosts apply
// afterward. The VIP card contributes +1 to the daily/global factor, rather
// than multiplying it; adventure courage retains its separate old policy.
func competitiveAccountExperience(profile game.PlayerProfile, value uint32, daily bool, gmMultiplier float64, at time.Time) uint32 {
	if value == 0 {
		return 0
	}
	base := uint64(math.Round(gmMultiplier * 100))
	if base == 0 {
		return 0
	}
	numerator := base
	if daily {
		// Today's mode has one two-times factor, without calendar stacking.
		numerator *= 2
	} else {
		switch competitiveExperienceCalendarTime(at).Weekday() {
		case time.Friday, time.Saturday, time.Sunday:
			numerator *= 2
		}
	}
	if profileOwnsActiveItemAt(profile, vipCardItemID, at) {
		numerator += 100
	}
	denominator := base
	if profile.Identity&uint32(game.IdentityPurpleDiamond) != 0 && game.StaffExperienceBonusPercent(profile.Identity) == 0 {
		numerator *= 13
		denominator *= 10
	}
	return uint32(min(uint64(math.MaxUint32), uint64(value)*numerator/denominator))
}
