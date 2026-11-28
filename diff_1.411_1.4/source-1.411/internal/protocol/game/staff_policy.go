package game

// Staff bonuses apply after existing personal bonuses. Administrators retain
// precedence; captain replaces patrol. Streamer and patrol may be combined.
func StaffExperienceBonusPercent(identity uint32) uint32 {
	if identity&uint32(IdentityNetAdmin) != 0 {
		return 100
	}
	if identity&uint32(IdentityAntiCheatCaptain) != 0 {
		// The captain is one total x1.8 role multiplier, not an addend on top
		// of the compatibility patrol bit or an independently assigned
		// streamer/diamond title.
		return 80
	}
	var bonus uint32
	if identity&uint32(IdentityStreamer) != 0 {
		bonus += 15
	}
	if identity&uint32(IdentityPatrol) != 0 {
		bonus += 20
	}
	return bonus
}

// The diamond contributes 30 percentage points, not an extra x1.3 on top
// of a staff multiplier: streamer 45%, patrol 50%, both titles 65%.
// A non-administrator captain totals exactly 80 points, so the diamond bit
// that IdentityWithStaffPerks adds for compatibility cannot raise it again.
func PersonalIdentityExperienceBonusPercent(identity uint32) uint32 {
	bonus := StaffExperienceBonusPercent(identity)
	if identity&uint32(IdentityNetAdmin) == 0 && identity&uint32(IdentityAntiCheatCaptain) != 0 {
		return bonus
	}
	if identity&uint32(IdentityPurpleDiamond) != 0 {
		bonus += 30
	}
	return bonus
}

// A salary does not multiply pickups. Captain's salary replaces patrol's.
func StaffDailySalary(identity uint32) uint32 {
	if identity&uint32(IdentityAntiCheatCaptain) != 0 {
		return 50000
	}
	var amount uint32
	if identity&uint32(IdentityStreamer) != 0 {
		amount += 25000
	}
	if identity&uint32(IdentityPatrol) != 0 {
		amount += 20000
	}
	return amount
}

// Double existing quotas once at the policy boundary; zero remains unlimited.
func DoubledDailyExperienceLimit(limit uint32) uint32 {
	return uint32(min(uint64(limit)*2, uint64(^uint32(0))))
}
