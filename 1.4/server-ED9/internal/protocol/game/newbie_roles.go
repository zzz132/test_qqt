package game

import (
	"fmt"
	"time"
)

// Newbie role policy confirmed by the user on 2026-10-31. The thresholds are
// strict: exactly 50/100/150/200 points is below the next tier, and exactly
// 2,000,000,000 adventure experience is neither a newbie nor a veteran.
const (
	NewbieVeteranExperience          int64  = 2_000_000_000
	NewbieMinimumVictoryMilliseconds uint32 = 150_000

	NewbieSquadLeaderPoints uint32 = 50
	NewbieCaptainPoints     uint32 = 100
	NewbieMajorPoints       uint32 = 150
	NewbieMarshalPoints     uint32 = 200
)

// NewbieRole is the server-managed weekly appointment. Stored as an integer in
// the profile for display and in player_newbie_roles for the durable policy.
type NewbieRole uint8

const (
	NewbieRoleNone NewbieRole = iota
	NewbieRoleSquadLeader
	NewbieRoleCaptain
	NewbieRoleMajor
	NewbieRoleMarshal
	NewbieRoleGuardian
)

func (role NewbieRole) Valid() bool { return role <= NewbieRoleGuardian }

// NewbieRoleForPoints applies only the highest strict threshold. Guardian is a
// separate weekly rank and deliberately never appears here.
func NewbieRoleForPoints(points uint32) NewbieRole {
	switch {
	case points > NewbieMarshalPoints:
		return NewbieRoleMarshal
	case points > NewbieMajorPoints:
		return NewbieRoleMajor
	case points > NewbieCaptainPoints:
		return NewbieRoleCaptain
	case points > NewbieSquadLeaderPoints:
		return NewbieRoleSquadLeader
	default:
		return NewbieRoleNone
	}
}

func (role NewbieRole) Label() string {
	switch role {
	case NewbieRoleSquadLeader:
		return "萌新小队长"
	case NewbieRoleCaptain:
		return "萌新中队长"
	case NewbieRoleMajor:
		return "萌新大队长"
	case NewbieRoleMarshal:
		return "萌新元帅"
	case NewbieRoleGuardian:
		return "萌新守护神"
	default:
		return "普通玩家"
	}
}

// DailySalary replaces, rather than adds to, the ordinary newbie tier. Staff
// salary is combined at the persistence boundary because a staff member may
// also hold a newbie role.
func (role NewbieRole) DailySalary() uint32 {
	switch role {
	case NewbieRoleSquadLeader:
		return 1_000
	case NewbieRoleCaptain:
		return 2_000
	case NewbieRoleMajor:
		return 3_000
	case NewbieRoleMarshal:
		return 5_000
	case NewbieRoleGuardian:
		return 10_000
	default:
		return 0
	}
}

// AdventureExperienceBonusPercent is applied only while the current adventure
// room has at least two actual newbie participants. Guardian replaces the
// ordinary tier percentage.
func (role NewbieRole) AdventureExperienceBonusPercent() uint32 {
	switch role {
	case NewbieRoleSquadLeader:
		return 5
	case NewbieRoleCaptain:
		return 10
	case NewbieRoleMajor:
		return 15
	case NewbieRoleMarshal:
		return 20
	case NewbieRoleGuardian:
		return 40
	default:
		return 0
	}
}

// Newbie colour bits are deliberately outside every native staff/QQ identity
// bit. The server never uses them for moderation; they are a display-only
// projection of the durable weekly role. The companion QQTSection colour
// patch renders green/blue/purple from these bits; the native purple-diamond
// bit is not reused, so a guardian cannot accidentally receive the diamond's
// experience multiplier or VIP privileges.
const (
	IdentityNewbieGreen  PlayerIdentity = 1 << 21
	IdentityNewbieBlue   PlayerIdentity = 1 << 22
	IdentityNewbiePurple PlayerIdentity = 1 << 23

	NewbieIdentityMask = uint32(IdentityNewbieGreen | IdentityNewbieBlue | IdentityNewbiePurple)
)

// NewbieColorIdentity returns the single display colour bit for a role.
func NewbieColorIdentity(role NewbieRole) uint32 {
	switch role {
	case NewbieRoleSquadLeader, NewbieRoleCaptain:
		return uint32(IdentityNewbieGreen)
	case NewbieRoleMajor, NewbieRoleMarshal:
		return uint32(IdentityNewbieBlue)
	case NewbieRoleGuardian:
		return uint32(IdentityNewbiePurple)
	default:
		return 0
	}
}

// NewbieDailySalary is the role-only daily entitlement. Staff salary is added
// separately by the shared daily salary reconciliation.
func NewbieDailySalary(role NewbieRole) uint32 { return role.DailySalary() }

// NewbieAdventureExperienceBonusPercent is the role-only adventure bonus.
func NewbieAdventureExperienceBonusPercent(role NewbieRole) uint32 {
	return role.AdventureExperienceBonusPercent()
}

// StripNewbieIdentityBits separates the display-only colour from the durable
// staff identity used for moderation and salary policy.
func StripNewbieIdentityBits(identity uint32) uint32 { return identity &^ NewbieIdentityMask }

// NewbieIsNewbie and NewbieIsVeteran keep the two strict intervals explicit.
func NewbieIsNewbie(experience int64) bool  { return experience < NewbieVeteranExperience }
func NewbieIsVeteran(experience int64) bool { return experience > NewbieVeteranExperience }

var newbieCalendar = time.FixedZone("Asia/Shanghai", 8*60*60)

// NewbieWeekStart returns Beijing Monday 00:00 for the week containing at.
func NewbieWeekStart(at time.Time) time.Time {
	local := at.In(newbieCalendar)
	day := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, newbieCalendar)
	offset := (int(day.Weekday()) + 6) % 7 // Monday=0, Sunday=6
	return day.AddDate(0, 0, -offset)
}

// NewbieWeekKey is the durable week key (the Monday date in Asia/Shanghai).
func NewbieWeekKey(at time.Time) string { return NewbieWeekStart(at).Format("2006-01-02") }

func ParseNewbieWeekKey(value string) (time.Time, error) {
	parsed, err := time.ParseInLocation("2006-01-02", value, newbieCalendar)
	if err != nil {
		return time.Time{}, fmt.Errorf("newbie week must be YYYY-MM-DD: %w", err)
	}
	if parsed.Weekday() != time.Monday {
		return time.Time{}, fmt.Errorf("newbie week %s is not a Monday", value)
	}
	return parsed, nil
}

// GuardianTieBreak documents the deterministic ordering: the earliest
// nanosecond timestamp at which a player first reached the final highest weekly
// score wins. If the timestamp is identical, the actual ledger persistence
// sequence breaks the tie. The numeric UIN is only the final fallback for a
// truly indistinguishable same-row event.
func NewbieGuardianTieBreakLess(firstNS, otherNS, firstSeq, otherSeq int64, firstUIN, otherUIN uint32) bool {
	if firstNS != otherNS {
		return firstNS < otherNS
	}
	if firstSeq != otherSeq {
		return firstSeq < otherSeq
	}
	return firstUIN < otherUIN
}
