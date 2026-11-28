package game

import "testing"

func TestStaffPolicyAdditiveDiamondAndCombinedRoles(t *testing.T) {
	for _, tc := range []struct {
		name          string
		roles         PlayerIdentity
		extra, salary uint32
	}{
		{"diamond", 0, 30, 0},
		{"streamer", IdentityStreamer, 45, 25000},
		{"patrol", IdentityPatrol, 50, 20000},
		{"combined", IdentityStreamer | IdentityPatrol, 65, 45000},
		{"captain", IdentityAntiCheatCaptain, 80, 50000},
		{"administrator", IdentityNetAdmin, 130, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			identity := IdentityWithStaffPerks(uint32(tc.roles | IdentityPurpleDiamond))
			if got := PersonalIdentityExperienceBonusPercent(identity); got != tc.extra {
				t.Fatalf("bonus=%d want %d", got, tc.extra)
			}
			// The captain keeps exactly 100%+80% whether or not the
			// compatibility patrol bit is independently assigned.
			if tc.roles == IdentityAntiCheatCaptain && PersonalIdentityExperienceBonusPercent(identity|uint32(IdentityStreamer)) != tc.extra {
				t.Fatalf("captain stacked another title: %d", PersonalIdentityExperienceBonusPercent(identity|uint32(IdentityStreamer)))
			}
			if got := StaffDailySalary(identity); got != tc.salary {
				t.Fatalf("salary=%d want %d", got, tc.salary)
			}
			if tc.roles != 0 && !ValidManagedIdentity(identity) {
				t.Fatalf("managed identity rejected: %d", identity)
			}
			if tc.roles == IdentityAntiCheatCaptain && identity&uint32(IdentityPatrol) == 0 {
				t.Fatal("legacy patrol rights missing")
			}
		})
	}
	if DoubledDailyExperienceLimit(0) != 0 || DoubledDailyExperienceLimit(100000) != 200000 || DoubledDailyExperienceLimit(^uint32(0)) != ^uint32(0) {
		t.Fatal("daily quota overflow/unlimited policy")
	}
}
