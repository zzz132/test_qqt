package adventurereward

import "math"

// ContributionRuleVersion identifies the damage-share tiers frozen at final
// settlement. Every known tier scales the ordinary positive
// adventure award once, after all positive experience multipliers (map,
// party, VIP/account, route time, low-balance bonus and the whole-party
// active-item multiplier), and before the durable balance is credited.
// Version zero is a legacy row or unknown evidence and keeps the original
// award; history is never re-issued.
const ContributionRuleVersion uint32 = 2

// ContributionSnapshot is one account's frozen tier for one journey. A zero
// Version means the evidence was unavailable; it never means zero damage.
type ContributionSnapshot struct {
	Version uint32
	Percent uint32
}

// ContributionSnapshotFor freezes measured evidence for a final settlement.
// Unknown or inconsistent evidence returns the zero snapshot so the original
// positive award survives unchanged.
func ContributionSnapshotFor(damage, total uint64) ContributionSnapshot {
	percent, known := ContributionPercent(damage, total)
	if !known {
		return ContributionSnapshot{}
	}
	return ContributionSnapshot{Version: ContributionRuleVersion, Percent: percent}
}

// ContributionSnapshotValid checks the tiers that could have been frozen by
// the recorded rule version, including pending settlements from older builds.
func ContributionSnapshotValid(version, percent uint32) bool {
	switch version {
	case 0:
		return percent == 0
	case 1:
		return percent == 5 || percent == 50 || percent == 100 || percent == 130
	case ContributionRuleVersion:
		return percent == 5 || percent == 130
	default:
		return false
	}
}

// ContributionExperienceAward applies one frozen tier to an already fully
// multiplied positive award. The product is computed in 64 bits and saturates
// instead of wrapping. A legacy/zero tier or the neutral 100% is unchanged.
func ContributionExperienceAward(award, percent uint32) uint32 {
	if award == 0 || percent == 0 || percent == 100 {
		return award
	}
	value := uint64(award) * uint64(percent) / 100
	if value > math.MaxUint32 {
		return math.MaxUint32
	}
	return uint32(value)
}

// ContributionPercent uses the monster HP loss credited to the participant
// in the sealed adventure ledger. A missing or inconsistent total has no tier.
func ContributionPercent(damage, total uint64) (percent uint32, known bool) {
	if total == 0 || damage > total {
		return 100, false
	}
	// damage > floor(total/200) is the exact strict 0.5% comparison even
	// when multiplying the damage by 200 would overflow uint64.
	if damage > total/200 {
		return 130, true
	}
	return 5, true
}
