package probe

import (
	"context"
	"fmt"
	"time"

	"qqtang/internal/protocol/game"
)

// dailyPointGain applies the diminishing-rate policy to one point award:
// 0..FullRatePoints is granted in full, the portion beyond it (still below
// DailyCap) is scaled by AboveRatePercent, and awards at or above DailyCap
// grant nothing. A zero DailyCap disables the cap entirely.
func dailyPointGain(earned, requested uint32, rules DailyPointRules) uint32 {
	if requested == 0 {
		return 0
	}
	if rules.DailyCap == 0 {
		return requested
	}
	if earned >= rules.DailyCap {
		return 0
	}
	fullRoom := uint32(0)
	if rules.FullRatePoints > earned {
		fullRoom = rules.FullRatePoints - earned
	}
	full := requested
	if full > fullRoom {
		full = fullRoom
	}
	rest := requested - full
	scaled := uint64(full) + uint64(rest)*uint64(rules.AboveRatePercent)/100
	remaining := uint64(rules.DailyCap - earned)
	if scaled > remaining {
		scaled = remaining
	}
	if scaled > uint64(^uint32(0)) {
		return ^uint32(0)
	}
	return uint32(scaled)
}

// applyDailyPointRules converts one pre-bonus base award into the effective
// base grant: the flat divisor, the short-round anti-farm gate, and the daily cap
// with its diminishing rate. The GM multiplier already applies to normal
// base points; short rounds return zero before accounting. Normal-length scene
// pickups are added afterward and do not consume the daily allowance; short
// rounds exclude them through competitiveSceneExperience. The net-admin
// final reward bonus is also applied after this base-allowance calculation.
// Normal-round item, pet, account and marriage bonuses use the allowed base
// afterward and do not consume this counter. Existing daily totals are kept.
func (server *Server) applyDailyPointRules(session *connectionSession, points uint32, elapsedMilliseconds uint32) uint32 {
	return server.applyDailyPointRulesAtMultiplier(session, points, elapsedMilliseconds, server.currentExperienceMultiplier())
}

func (server *Server) applyDailyPointRulesAtMultiplier(session *connectionSession, points uint32, elapsedMilliseconds uint32, multiplier float64) uint32 {
	return server.dailyPointRulesAtMultiplier(session, points, elapsedMilliseconds, multiplier, 0, true)
}

func (server *Server) dailyPointRulesAtMultiplier(session *connectionSession, points uint32, elapsedMilliseconds uint32, multiplier float64, pointCap uint32, commit bool) uint32 {
	return server.dailyPointRulesWithShortRound(session, points, multiplier, pointCap, commit, competitiveExperienceTooShort(elapsedMilliseconds))
}

func (server *Server) dailyPointRulesWithShortRound(session *connectionSession, points uint32, multiplier float64, pointCap uint32, commit, short bool) uint32 {
	granted, _ := server.dailyPointRulesWithShortRoundReceipt(session, points, multiplier, pointCap, commit, short)
	return granted
}

func (server *Server) dailyPointRulesWithShortRoundReceipt(session *connectionSession, points uint32, _ float64, pointCap uint32, commit, short bool) (uint32, bool) {
	if points == 0 || short {
		return 0, false
	}
	rules := server.config.DailyPointRules
	if server.config.GMSettings != nil {
		rules.DailyCap = server.config.GMSettings.Snapshot().CompetitiveDailyPointCap
	}
	rules.DailyCap = game.DoubledDailyExperienceLimit(rules.DailyCap)
	if rules.PointDivisor > 1 {
		points /= rules.PointDivisor
	}
	if pointCap > 0 && points > pointCap {
		points = pointCap
	}
	if points == 0 || rules.DailyCap == 0 || server.playerStore == nil || session == nil || session.UIN == 0 {
		return points, false
	}
	day := time.Now().Format("2006-01-02")
	earned, err := server.playerStore.DailyPointsEarned(context.Background(), session.UIN, day)
	if err != nil {
		server.log(logEvent{
			Level: "warn", Event: "daily_point_award_failed", ConnectionID: session.connectionID,
			AccountID: fmt.Sprint(session.UIN), ErrorContext: err.Error(),
		})
		return points, false
	}
	granted := dailyPointGain(earned, points, rules)
	if commit && granted > 0 {
		if err := server.playerStore.AddDailyPoints(context.Background(), session.UIN, day, granted); err != nil {
			server.log(logEvent{
				Level: "warn", Event: "daily_point_award_failed", ConnectionID: session.connectionID,
				AccountID: fmt.Sprint(session.UIN), ErrorContext: err.Error(),
			})
			return points, false
		}
	}
	if commit {
		server.log(logEvent{
			Level: "info", Event: "daily_point_award", ConnectionID: session.connectionID,
			AccountID: fmt.Sprint(session.UIN),
			Result:    fmt.Sprintf("day_%s_requested_%d_granted_%d_earned_before_%d_earned_after_%d_daily_cap_%d", day, points, granted, earned, earned+granted, rules.DailyCap),
		})
	}
	return granted, dailyPointCapClipped(earned, points, rules)
}

// applyCompetitivePointRules applies the configured single-round cap before
// daily accounting so the allowance tracks the capped base award, before
// item/pet/account/marriage bonuses, scene pickups and the net-admin reward.
func (server *Server) applyCompetitivePointRules(session *connectionSession, points, elapsedMilliseconds, pointCap uint32) uint32 {
	return server.competitivePointRules(session, points, elapsedMilliseconds, pointCap, true)
}

func (server *Server) competitivePointRules(session *connectionSession, points, elapsedMilliseconds, pointCap uint32, commit bool) uint32 {
	return server.dailyPointRulesAtMultiplier(session, points, elapsedMilliseconds, server.currentExperienceMultiplier(), pointCap, commit)
}

func (server *Server) isShortCompetitiveSettlement(_ competitiveSettlementCommit, elapsed uint32) bool {
	return competitiveExperienceTooShort(elapsed)
}

func (server *Server) isShortCompetitiveRound(elapsedMilliseconds uint32) bool {
	return competitiveExperienceTooShort(elapsedMilliseconds)
}

// competitiveSceneExperience keeps normal-length scene pickups outside the
// base daily allowance, but short-round rewards cannot be appended after the
// anti-farm gate. A round ending before 30 seconds cannot turn its collected
// flames into XP; their observed pickup facts remain intact until settlement.
func (server *Server) competitiveSceneExperience(experience, elapsedMilliseconds uint32) uint32 {
	if competitiveExperienceTooShort(elapsedMilliseconds) {
		return 0
	}
	return experience
}

// competitiveRoundElapsed resolves one session's current round duration in
// milliseconds. Unknown battles report zero and cannot qualify for XP.
func (server *Server) competitiveRoundElapsed(session *connectionSession) uint32 {
	if session == nil || session.CurrentGameID == 0 {
		return 0
	}
	if frozen := session.departureRewardContext; frozen != nil {
		return frozen.elapsedMS
	}
	battle, err := server.competitiveBattle(session.CurrentGameID)
	if err != nil || battle == nil {
		return 0
	}
	return battle.ElapsedMilliseconds()
}

// Compare with the same diminishing rate but without a binding daily ceiling.
func dailyPointCapClipped(earned, requested uint32, rules DailyPointRules) bool {
	if rules.DailyCap == 0 || requested == 0 {
		return false
	}
	if earned >= rules.DailyCap {
		return true
	}
	uncapped := rules
	uncapped.DailyCap = ^uint32(0)
	return dailyPointGain(earned, requested, rules) < dailyPointGain(earned, requested, uncapped)
}
