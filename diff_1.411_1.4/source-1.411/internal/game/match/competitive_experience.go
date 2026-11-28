package match

import (
	"qqtang/internal/game/moneyreward"
	"time"
)

// CompetitiveExperiencePolicySnapshot pins the competitive XP policy for
// a battle, not merely its date. The server supplies the policy before publishing the
// newly created battle or sending GAME_BEGIN. Later displays, room
// commits and retries receive an immutable copy, even after GM settings change
// or Beijing midnight passes. A new battle receives a new policy.
type CompetitiveExperiencePolicySnapshot struct {
	Money               *moneyreward.Competitive
	At                  time.Time
	BeijingDay          string
	ModeID              uint32
	FeaturedModeID      uint32
	ExtraHundredths     int64
	InitialHumans       uint32
	GlobalNumerator     uint32 // Fixed denominator 200.
	DailyLimit          uint32
	Featured            bool
	Uncapped            bool // Legacy trusted exemption; current daily-mode policies are capped.
	PointCap            uint32
	PointDivisor        uint32
	MinimumRoundSeconds uint32
	ShortRoundPoints    uint32
	// Boss retains its legacy allowances, but their GM inputs are frozen too.
	BossMultiplierHundredths uint32
	BossSmallPointCap        uint32
	BossLargePointCap        uint32
	BossDailyExperienceLimit uint32
	BossDailyBaseLimit       uint32
	BossFullRatePoints       uint32
	BossAboveRatePercent     uint32
}

// PinExperiencePolicy runs build at most once under the battle lock. The
// callback receives immutable inputs and must not call back into this battle.
// XP has its own start timestamp. Do not change petCodexSettlementAt: pet
// codex and individual reward eligibility retain their original settlement day.
func (battle *CompetitiveBattle) PinExperiencePolicy(now time.Time, build func(time.Time, uint32, []CompetitiveParticipant) CompetitiveExperiencePolicySnapshot) CompetitiveExperiencePolicySnapshot {
	if battle == nil || build == nil {
		return CompetitiveExperiencePolicySnapshot{}
	}
	battle.mu.Lock()
	defer battle.mu.Unlock()
	if battle.experiencePolicy != nil {
		return cloneExperiencePolicy(*battle.experiencePolicy)
	}
	if now.IsZero() {
		now = battle.startedAt
	}
	at := now
	snapshot := build(at, battle.mapID, append([]CompetitiveParticipant(nil), battle.participants...))
	snapshot.At = at
	snapshot = cloneExperiencePolicy(snapshot)
	battle.experiencePolicy = &snapshot
	return cloneExperiencePolicy(snapshot)
}

// ExperiencePolicy returns only a previously pinned start policy. Settlement
// must never turn a missing start snapshot into a late read of live GM values.
func (battle *CompetitiveBattle) ExperiencePolicy() (CompetitiveExperiencePolicySnapshot, bool) {
	if battle == nil {
		return CompetitiveExperiencePolicySnapshot{}, false
	}
	battle.mu.Lock()
	defer battle.mu.Unlock()
	if battle.experiencePolicy == nil {
		return CompetitiveExperiencePolicySnapshot{}, false
	}
	return cloneExperiencePolicy(*battle.experiencePolicy), true
}

func cloneExperiencePolicy(s CompetitiveExperiencePolicySnapshot) CompetitiveExperiencePolicySnapshot {
	if s.Money != nil {
		v := *s.Money
		s.Money = &v
	}
	return s
}
