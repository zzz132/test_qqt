package application

import (
	"context"
	"fmt"
	"sort"
	"time"

	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

type newbieAwardRepository interface {
	StageNewbiePointAwards(context.Context, []persistence.NewbiePointAward) error
	ApplyStagedNewbiePointAwards(context.Context, string, uint32) (int, error)
}

type newbieWeeklyRepository interface {
	EvaluateNewbieWeeks(context.Context, time.Time) (persistence.NewbieWeeklyResult, error)
	ClearSettledNewbieWeeks(context.Context, time.Time) (persistence.NewbieWeeklyResult, error)
	ApplyStagedNewbiePointAwards(context.Context, string, uint32) (int, error)
	ReconcileStaffPolicyAccount(context.Context, uint32, time.Time) (bool, error)
	NewbieRole(context.Context, uint32) (game.NewbieRole, uint32, string, uint64, error)
}

// newbieAwardTargets computes the only valid point award shape:
//   - the party committed a final win (not a loss/draw/escrow),
//   - the authoritative whole-match clock is strictly greater than 150 s,
//   - every veteran (> 2,000,000,000 pre-reward adventure experience) receives
//     one point for each actual newbie (< 2,000,000,000) in the same party.
//
// Exactly 2,000,000,000 is in neither interval. The pre-reward profile map is
// loaded by the settlement transaction before any reward is projected, so a
// level-up in this match cannot reclassify a participant.
func newbieAwardTargets(byUIN map[uint32]AdventureSettlement, profiles map[uint32]game.PlayerProfile, now time.Time) ([]persistence.NewbiePointAward, uint32, error) {
	var final *persistence.AdventureReward
	victory := false
	for _, settlement := range byUIN {
		reward := settlement.Reward
		if reward == nil || !reward.Final {
			continue
		}
		if final == nil {
			copy := *reward
			final = &copy
		} else if final.GameID != reward.GameID || final.WholeElapsedMS != reward.WholeElapsedMS {
			return nil, 0, fmt.Errorf("newbie award party mixes final settlement clocks")
		}
		// In a co-op adventure party the surviving winner carries the victory;
		// a departed member's escrow may correctly retain its own old outcome.
		victory = victory || reward.Won
	}
	if final == nil || !victory || final.WholeElapsedMS <= game.NewbieMinimumVictoryMilliseconds {
		return nil, 0, nil
	}
	var newbieCount uint32
	for _, profile := range profiles {
		if game.NewbieIsNewbie(profile.GameInfo.ExtPoint) {
			newbieCount++
		}
	}
	if newbieCount == 0 {
		return nil, 0, nil
	}
	week := game.NewbieWeekKey(now)
	awarded := now.Unix()
	awardedNS := now.UnixNano()
	awards := make([]persistence.NewbiePointAward, 0, len(profiles))
	for uin, profile := range profiles {
		if !game.NewbieIsVeteran(profile.GameInfo.ExtPoint) {
			continue
		}
		awards = append(awards, persistence.NewbiePointAward{
			GameID: final.GameID, UIN: uin, Points: newbieCount, NewbieCount: newbieCount,
			WeekStart: week, AwardedUnix: awarded, AwardedNS: awardedNS,
		})
	}
	sort.Slice(awards, func(i, j int) bool { return awards[i].UIN < awards[j].UIN })
	return awards, newbieCount, nil
}

func (service *PlayerService) stageNewbiePointAwards(ctx context.Context, awards []persistence.NewbiePointAward) error {
	if len(awards) == 0 {
		return nil
	}
	repo, ok := service.repository.(newbieAwardRepository)
	if !ok {
		return fmt.Errorf("repository does not support newbie point awards")
	}
	return repo.StageNewbiePointAwards(ctx, awards)
}

func (service *PlayerService) applyNewbiePointAwards(ctx context.Context, gameID uint32) error {
	if gameID == 0 {
		return nil
	}
	repo, ok := service.repository.(newbieAwardRepository)
	if !ok {
		return fmt.Errorf("repository does not support newbie point awards")
	}
	if _, err := repo.ApplyStagedNewbiePointAwards(ctx, service.rewardRunNonce, gameID); err != nil {
		return fmt.Errorf("apply newbie point awards for game %d: %w", gameID, err)
	}
	return nil
}

// ReconcileNewbieWeeks runs the Beijing-Monday appointment/clear cycle and
// projects the new role into every affected online/offline profile. It is
// intentionally callable at any minute: the persistence layer replays missed
// weeks once and never duplicates an appointment or salary day.
func (service *PlayerService) ReconcileNewbieWeeks(ctx context.Context, at time.Time) (persistence.NewbieWeeklyResult, error) {
	var result persistence.NewbieWeeklyResult
	repo, ok := service.repository.(newbieWeeklyRepository)
	if !ok {
		_, err := service.ReconcileStaffPolicies(ctx, at)
		return result, err
	}
	// Repair any crash between a committed adventure settlement and its point
	// ledger before a week is evaluated or cleared.
	if _, err := repo.ApplyStagedNewbiePointAwards(ctx, "", 0); err != nil {
		return result, err
	}
	evaluated, err := repo.EvaluateNewbieWeeks(ctx, at)
	if err != nil {
		return result, err
	}
	cleared, err := repo.ClearSettledNewbieWeeks(ctx, at)
	if err != nil {
		return result, err
	}
	result.EvaluatedWeeks = evaluated.EvaluatedWeeks
	result.ClearedWeeks = cleared.ClearedWeeks
	result.GuardianUIN = evaluated.GuardianUIN
	result.GuardianPoints = evaluated.GuardianPoints
	result.TieBreak = evaluated.TieBreak
	changed := make(map[uint32]struct{}, len(evaluated.ChangedUINs))
	for _, uin := range evaluated.ChangedUINs {
		changed[uin] = struct{}{}
	}
	// Demoted accounts are no longer returned by StaffPolicyAccounts, so
	// reconcile the full changed set explicitly before the regular sweep.
	for uin := range changed {
		unlock := service.lockPlayer(uin)
		_, err := repo.ReconcileStaffPolicyAccount(ctx, uin, at)
		unlock()
		if err != nil {
			return result, err
		}
	}
	staffChanged, err := service.ReconcileStaffPolicies(ctx, at)
	if err != nil {
		return result, err
	}
	for _, uin := range staffChanged {
		changed[uin] = struct{}{}
	}
	result.ChangedUINs = result.ChangedUINs[:0]
	for uin := range changed {
		result.ChangedUINs = append(result.ChangedUINs, uin)
	}
	sort.Slice(result.ChangedUINs, func(i, j int) bool { return result.ChangedUINs[i] < result.ChangedUINs[j] })
	return result, nil
}
