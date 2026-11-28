package probe

import (
	"math"
	"time"

	"qqtang/internal/protocol/game"
)

var adventureExperienceLocation = time.FixedZone("Asia/Shanghai", 8*60*60)

// Add the GM value once to the calendar baseline, before independent personal
// and gameplay bonuses. Zero is the normal weekday 1x / weekend 2x policy.
func adventureExperienceHundredths(at time.Time, extra int64) uint64 {
	base := int64(100)
	switch at.In(adventureExperienceLocation).Weekday() {
	case time.Saturday, time.Sunday:
		base = 200
	}
	return uint64(max(int64(0), base+extra))
}

func (server *Server) applyAdventureAccountRewardMultipliers(profile game.PlayerProfile, value uint32, at time.Time) uint32 {
	var extra int64
	if server != nil && server.config.GMSettings != nil {
		extra = server.config.GMSettings.Snapshot().AdventureExperienceExtraHundredths()
	}
	numerator, denominator := adventureExperienceHundredths(at, extra), uint64(100)
	if profileOwnsActiveItemAt(profile, vipCardItemID, at) {
		// VIP and the calendar each add one original base; a weekend VIP
		// receives 300%, not a compounded 400%. The GM extra stays unchanged.
		numerator += 100
	}
	if profile.Identity&uint32(game.IdentityPurpleDiamond) != 0 && game.StaffExperienceBonusPercent(profile.Identity) == 0 {
		numerator *= 13
		denominator *= 10
	}
	return uint32(min(uint64(math.MaxUint32), uint64(value)*numerator/denominator))
}
