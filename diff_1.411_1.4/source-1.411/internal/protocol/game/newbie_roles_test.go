package game

import (
	"testing"
	"time"
)

func TestNewbieStrictThresholdsAndHighestTier(t *testing.T) {
	cases := []struct {
		points uint32
		role   NewbieRole
	}{
		{0, NewbieRoleNone}, {50, NewbieRoleNone}, {51, NewbieRoleSquadLeader},
		{100, NewbieRoleSquadLeader}, {101, NewbieRoleCaptain},
		{150, NewbieRoleCaptain}, {151, NewbieRoleMajor},
		{200, NewbieRoleMajor}, {201, NewbieRoleMarshal},
		{^uint32(0), NewbieRoleMarshal},
	}
	for _, tc := range cases {
		if got := NewbieRoleForPoints(tc.points); got != tc.role {
			t.Fatalf("points %d -> role %d, want %d", tc.points, got, tc.role)
		}
	}
}

func TestNewbieRolePolicySalariesAndBonuses(t *testing.T) {
	cases := []struct {
		role    NewbieRole
		salary  uint32
		percent uint32
		colour  uint32
	}{
		{NewbieRoleNone, 0, 0, 0},
		{NewbieRoleSquadLeader, 1000, 5, uint32(IdentityNewbieGreen)},
		{NewbieRoleCaptain, 2000, 10, uint32(IdentityNewbieGreen)},
		{NewbieRoleMajor, 3000, 15, uint32(IdentityNewbieBlue)},
		{NewbieRoleMarshal, 5000, 20, uint32(IdentityNewbieBlue)},
		{NewbieRoleGuardian, 10000, 40, uint32(IdentityNewbiePurple)},
	}
	for _, tc := range cases {
		if got := tc.role.DailySalary(); got != tc.salary {
			t.Fatalf("%s salary = %d, want %d", tc.role.Label(), got, tc.salary)
		}
		if got := tc.role.AdventureExperienceBonusPercent(); got != tc.percent {
			t.Fatalf("%s percent = %d, want %d", tc.role.Label(), got, tc.percent)
		}
		if got := NewbieColorIdentity(tc.role); got != tc.colour {
			t.Fatalf("%s colour = %#x, want %#x", tc.role.Label(), got, tc.colour)
		}
	}
	if NewbieRoleGuardian.DailySalary() != 10000 || NewbieRoleGuardian.AdventureExperienceBonusPercent() != 40 {
		t.Fatal("guardian must replace, not stack with, the ordinary tier")
	}
}

func TestNewbieExperienceStrictTwentyHundredMillionBoundary(t *testing.T) {
	cases := []struct {
		experience int64
		newbie     bool
		veteran    bool
	}{
		{-1, true, false},
		{0, true, false},
		{NewbieVeteranExperience - 1, true, false},
		{NewbieVeteranExperience, false, false},
		{NewbieVeteranExperience + 1, false, true},
		{MaxAdventureExperience, false, true},
	}
	for _, tc := range cases {
		if got := NewbieIsNewbie(tc.experience); got != tc.newbie {
			t.Fatalf("newbie(%d) = %t, want %t", tc.experience, got, tc.newbie)
		}
		if got := NewbieIsVeteran(tc.experience); got != tc.veteran {
			t.Fatalf("veteran(%d) = %t, want %t", tc.experience, got, tc.veteran)
		}
	}
}

func TestNewbieWeekStartIsBeijingMonday(t *testing.T) {
	// Monday 2026-11-02 00:00 Beijing.
	monday := time.Date(2026, 11, 2, 0, 0, 0, 0, newbieCalendar)
	for _, at := range []time.Time{
		monday,
		monday.Add(23*time.Hour + 59*time.Minute + 59*time.Second),
		monday.AddDate(0, 0, 6).Add(23*time.Hour + 59*time.Minute),
	} {
		if got := NewbieWeekStart(at); !got.Equal(monday) {
			t.Fatalf("week start for %s = %s, want %s", at, got, monday)
		}
	}
	next := monday.AddDate(0, 0, 7)
	if got := NewbieWeekStart(next); !got.Equal(next) {
		t.Fatalf("next Monday = %s, want %s", got, next)
	}
	// The same instant in UTC must still classify on the Beijing calendar.
	utcSunday := time.Date(2026, 11, 1, 16, 0, 0, 0, time.UTC) // Monday 00:00 Beijing
	if got := NewbieWeekKey(utcSunday); got != "2026-11-02" {
		t.Fatalf("UTC instant week key = %s, want 2026-11-02", got)
	}
	if _, err := ParseNewbieWeekKey("2026-11-03"); err == nil {
		t.Fatal("non-Monday week key accepted")
	}
}

func TestNewbieGuardianTieBreakUsesPreciseTimeThenSequenceThenUIN(t *testing.T) {
	if !NewbieGuardianTieBreakLess(100, 101, 9, 2, 9, 2) {
		t.Fatal("earlier nanosecond must win")
	}
	if !NewbieGuardianTieBreakLess(100, 100, 2, 9, 9, 2) {
		t.Fatal("same nanosecond must use persistence sequence, not UIN")
	}
	if !NewbieGuardianTieBreakLess(100, 100, 2, 2, 2, 9) {
		t.Fatal("same timestamp and sequence must use lowest UIN")
	}
	if NewbieGuardianTieBreakLess(101, 100, 2, 9, 2, 9) {
		t.Fatal("later nanosecond must lose")
	}
}

func TestNewbieIdentityBitsDoNotPolluteStaffPolicy(t *testing.T) {
	identity := uint32(IdentityPatrol) | NewbieColorIdentity(NewbieRoleGuardian)
	if StaffExperienceBonusPercent(identity) != 20 {
		t.Fatal("newbie colour changed staff bonus")
	}
	if got := StripNewbieIdentityBits(identity); got != uint32(IdentityPatrol) {
		t.Fatalf("stripped identity = %#x", got)
	}
	if NewbieColorIdentity(NewbieRoleGuardian) == uint32(IdentityPurpleDiamond) {
		t.Fatal("guardian must not reuse the native diamond bit")
	}
}

func TestNewbieCumulativeExperienceFieldMapping(t *testing.T) {
	// Competitive Point is capped below the 20e threshold, so it cannot be the
	// field the user's cumulative-experience boundary refers to.
	if MaxPlayerExperience >= NewbieVeteranExperience {
		t.Fatalf("competitive Point max %d unexpectedly reaches 2e9", MaxPlayerExperience)
	}
	// Adventure ExtPoint is the only existing account balance whose range can
	// represent both sides of the 2e9 boundary.
	if MaxAdventureExperience <= NewbieVeteranExperience {
		t.Fatalf("adventure ExtPoint max %d does not reach 2e9", MaxAdventureExperience)
	}
	info := GameInfo{Point: 10, ExtPoint: 20}
	info, _ = ApplyAdventureExperience(info, 100)
	if info.Point != 10 || info.ExtPoint != 120 {
		t.Fatalf("adventure credit changed the wrong field: %+v", info)
	}
	info, _ = ApplyCompetitiveExperience(info, 100)
	if info.Point != 110 || info.ExtPoint != 120 {
		t.Fatalf("competitive credit changed the wrong field: %+v", info)
	}
}
