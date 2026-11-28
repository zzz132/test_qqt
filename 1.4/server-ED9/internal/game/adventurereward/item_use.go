package adventurereward

import "math"

// ItemUseRuleVersion identifies the durable adventure experience rule added on
// 2026-11-17: the whole original party shares one count of successful active
// prepared-prop consumptions and the ordinary final award is scaled once by
// max(90%, 130% - 5% * uses). Version zero is the legacy row written before
// this rule and keeps its original, unscaled award; history is never re-issued.
const ItemUseRuleVersion uint32 = 1

const (
	// ItemUseBasePercent is the multiplier of a journey with no active item.
	ItemUseBasePercent uint32 = 130
	// ItemUseStepPercent is deducted for every actually consumed item.
	ItemUseStepPercent uint32 = 5
	// ItemUseFloorPercent is the supported minimum for any party size.
	ItemUseFloorPercent uint32 = 90
)

// ItemUseExperiencePercent is max(90, 130 - 5*uses). The count is the whole
// party's actual successful consumptions, so one formula covers 1..4 players;
// values from 8 upwards saturate instead of going negative or wrapping.
func ItemUseExperiencePercent(uses uint32) uint32 {
	steps := (ItemUseBasePercent - ItemUseFloorPercent) / ItemUseStepPercent
	if uses >= steps {
		return ItemUseFloorPercent
	}
	return ItemUseBasePercent - uses*ItemUseStepPercent
}

// ItemUseExperienceAward scales the ordinary positive award once. The product
// is computed in 64 bits and a value beyond uint32 saturates, matching the
// existing award helpers. Zero awards and the neutral 100% stay unchanged.
func ItemUseExperienceAward(award, percent uint32) uint32 {
	if award == 0 || percent == 0 || percent == 100 {
		return award
	}
	value := uint64(award) * uint64(percent) / 100
	if value > math.MaxUint32 {
		return math.MaxUint32
	}
	return uint32(value)
}

// ItemUseSnapshotValid accepts only the two durable meanings used by the
// ledger: the legacy row (no rule) and the current rule with its exactly
// derived percent. Anything else is a corrupted or invented snapshot.
func ItemUseSnapshotValid(version, uses, percent uint32) bool {
	switch version {
	case 0:
		return uses == 0 && percent == 0
	case ItemUseRuleVersion:
		return percent == ItemUseExperiencePercent(uses)
	default:
		return false
	}
}
