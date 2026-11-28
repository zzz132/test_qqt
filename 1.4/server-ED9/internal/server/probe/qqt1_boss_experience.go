package probe

import (
	"context"
	"errors"
	"fmt"
	"time"

	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

// Today's Boss shares the featured final-XP budget with non-Boss play. Other
// Boss modes retain their legacy final-XP and base-point allowances. Each
// settlement receives a copy; previews never modify the battle's start policy.
type bossExperiencePolicy struct {
	Snapshot             match.CompetitiveExperiencePolicySnapshot
	Award                persistence.CompetitiveExperienceAward
	MarriageBonusPercent uint32
}

// A stale base allowance rolls back the entire room write. Rebuild only its
// XP projections from the same frozen policies, leaving money, pet growth,
// original outcome/statistics and the durable nonce unchanged.
func (server *Server) persistCompetitiveRoomSettlements(prepared []preparedCompetitiveRoomSettlement) error {
	for attempt := 0; attempt < 4; attempt++ {
		err := server.persistCompetitiveRoomSettlementsOnce(prepared)
		if !errors.Is(err, persistence.ErrCompetitiveBossBaseAllowanceChanged) {
			return err
		}
		for index := range prepared {
			item := &prepared[index]
			if item.settlement.BossExperience == nil {
				continue
			}
			policy := *item.settlement.BossExperience
			settlement := item.settlement
			settlement.MoneyReward = 0 // Do not reapply any currency bonus/cap.
			effects, _, refreshErr := server.bossExperienceRewardEffects(item.session, settlement, item.petRound.ElapsedMS)
			if refreshErr != nil {
				return refreshErr
			}
			short := competitiveExperienceTooShort(item.petRound.ElapsedMS)
			if !short {
				effects.FinalPoints = addMarriageExperienceBonus(effects.FinalPoints, policy.MarriageBonusPercent)
			}
			effects.FinalPoints = applyStaffSettlementRewardBonus(effects.RewardIdentity, effects.FinalPoints, short)
			effects.FinalPoints = saturatingAddUint32(effects.FinalPoints, effects.ScenePoints)
			if effects.BossExperienceAward != nil {
				policy.Award = *effects.BossExperienceAward
			}
			item.settlement.BossExperience, item.pointEffects = &policy, effects
		}
	}
	return fmt.Errorf("Boss XP allowance changed repeatedly; no partial room reward committed")
}

func bossExperienceSnapshot(snapshot match.CompetitiveExperiencePolicySnapshot, bossID string) match.CompetitiveExperiencePolicySnapshot {
	snapshot.Uncapped = false
	if snapshot.Featured {
		// The independent featured budget must not also debit the ordinary
		// Boss base allowance. Per-round Boss limits still apply below.
		snapshot.BossDailyBaseLimit = 0
	} else {
		snapshot.DailyLimit = snapshot.BossDailyExperienceLimit
	}
	snapshot.PointCap = 0
	if candidate, found := mapdata.LookupCompetitiveBossCandidate(bossID); found {
		snapshot.PointCap = snapshot.BossSmallPointCap
		if candidate.Entity.HP > 5 {
			snapshot.PointCap = snapshot.BossLargePointCap
		}
	}
	return snapshot
}

func (server *Server) stampBossExperience(settlement *competitiveSettlementCommit, battle *match.CompetitiveBattle) {
	settlement.BossRound = true
	resolution, concluded := battle.ConcludedResolution()
	settlement.BossVictory = concluded && resolution.WinnerTeamID != 0 && settlement.Result == game.GameResultWin
	snapshot, ok := battle.ExperiencePolicy()
	if !ok {
		// Keep offline/legacy callers without a start snapshot on their old
		// path. Production replaceCompetitiveBattle always pins before publish.
		settlement.PointCap = server.competitiveBossPointCap(battle.BossID())
		return
	}
	snapshot = bossExperienceSnapshot(snapshot, battle.BossID())
	settlement.DailyMode = snapshot.Featured
	settlement.PointCap = snapshot.PointCap
	bucket := persistence.CompetitiveExperienceBucketBoss
	if snapshot.Featured {
		bucket = persistence.CompetitiveExperienceBucketFeatured
	}
	settlement.BossExperience = &bossExperiencePolicy{Snapshot: snapshot,
		Award: persistence.CompetitiveExperienceAward{At: snapshot.At, Bucket: bucket, Limit: snapshot.DailyLimit}}
}

func (server *Server) bossExperienceRewardEffects(session *connectionSession, settlement competitiveSettlementCommit, elapsed uint32) (competitivePointEffects, petRewardEffects, error) {
	policy := settlement.BossExperience
	award := policy.Award
	snapshot := policy.Snapshot
	base := server.observableCompetitivePoints(session, scaleExperience(settlement.Points, float64(snapshot.BossMultiplierHundredths)/100))
	effects, money, profile, err := server.competitiveSessionRewardEffectsWithProfile(session, settlement.Result, base, settlement.MoneyReward, settlement.CodexAt)
	if err != nil {
		return competitivePointEffects{}, petRewardEffects{}, err
	}
	effects.BossExperienceAward = &award
	if snapshot.InitialHumans == 0 || competitiveExperienceTooShort(elapsed) {
		effects.BaseAllowance, effects.FinalPoints, effects.ScenePoints = 0, 0, 0
		award.BossBasePoints = 0
		effects.BossExperienceAward = &award
		return effects, money, nil
	}
	if snapshot.PointDivisor > 1 {
		base /= snapshot.PointDivisor
	}
	if settlement.PointCap > 0 && base > settlement.PointCap {
		base = settlement.PointCap
	}
	var earned uint32
	if server.playerStore != nil && session != nil && session.UIN != 0 && snapshot.BossDailyBaseLimit != 0 {
		earned, err = server.playerStore.DailyPointsEarned(context.Background(), session.UIN, snapshot.BeijingDay)
		if err != nil {
			return competitivePointEffects{}, petRewardEffects{}, fmt.Errorf("read frozen Boss allowance: %w", err)
		}
		rules := DailyPointRules{DailyCap: snapshot.BossDailyBaseLimit, FullRatePoints: snapshot.BossFullRatePoints, AboveRatePercent: snapshot.BossAboveRatePercent}
		effects.DailyPointsCapped = dailyPointCapClipped(earned, base, rules)
		base = dailyPointGain(earned, base, rules)
		// Claim only in the same transaction as the durable match event. A
		// preview, rollback, retry or duplicate must not consume base allowance.
		award.BossBaseEarned, award.BossBasePoints, award.BossBaseLimit = earned, base, snapshot.BossDailyBaseLimit
	}
	effects.BaseAllowance = base
	allowed := effects
	allowed.BasePoints = base
	allowed = finalizeCompetitivePointEffects(allowed)
	effects.FinalPoints = competitiveAccountExperience(profile, allowed.FinalPoints, snapshot.Featured, float64(snapshot.BossMultiplierHundredths)/100, snapshot.At)
	if snapshot.InitialHumans == 1 {
		effects.FinalPoints = soloCompetitiveExperience(effects.FinalPoints)
	}
	effects.ScenePoints = settlement.SceneExperience
	return effects, money, nil
}

// Calendar conversion is intentionally only for competitive XP. Adventure
// courage keeps accountCalendarRewardMultiplier and its existing VIP policy.
func competitiveExperienceCalendarTime(at time.Time) time.Time {
	return at.In(workbookExperienceLocation)
}
