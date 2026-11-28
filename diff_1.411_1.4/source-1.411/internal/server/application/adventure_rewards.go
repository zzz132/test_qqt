package application

import (
	"context"
	"fmt"
	"reflect"

	"qqtang/internal/game/adventurereward"
	"qqtang/internal/game/match"
	"qqtang/internal/game/securityaudit"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

type adventureRewardRepository interface {
	PendingAdventureRewards(context.Context, string, uint32) ([]persistence.AdventureReward, error)
	InitializeAdventureRewards(context.Context, string, []persistence.AdventureReward) error
}

type adventureDeferredKey struct{ gameID, uin uint32 }

// WithAdventureRewardBalances publishes the current durable balances under the
// same account lock as purchases and settlement. A departed winner may already
// have spent money in another room; publishing its old receipt would undo that
// newer wallet in the current connection. The callback must only merge cached
// balances and must not call account services, transport or session locking.
func (service *PlayerService) WithAdventureRewardBalances(ctx context.Context, uin uint32, publish func(game.GameInfo)) error {
	if service == nil || service.repository == nil || uin == 0 || publish == nil {
		return fmt.Errorf("adventure balance projection requires a service, account and callback")
	}
	unlock := service.lockPlayer(uin)
	defer unlock()
	profile, err := service.repository.Load(ctx, uin)
	if err != nil {
		return err
	}
	publish(profile.GameInfo)
	return nil
}

func (service *PlayerService) rememberDeferredAdventureRequest(request AdventureSettlementRequest) error {
	reward := *request.Settlement.Reward
	key := adventureDeferredKey{gameID: reward.GameID, uin: request.UIN}
	if previous, ok := service.adventureDeferred.Load(key); ok {
		original := previous.(AdventureSettlementRequest).Settlement.Reward.RouteID
		if original != reward.RouteID {
			return &persistence.AdventureRewardRouteMismatchError{GameID: reward.GameID, UIN: request.UIN, Previous: original, Incoming: reward.RouteID}
		}
	}
	if reward.RankingBaseCourage != nil {
		base := *reward.RankingBaseCourage
		reward.RankingBaseCourage = &base
	}
	if reward.MoneyAward != nil {
		award := *reward.MoneyAward
		award.DirectRequested = award.Requested
		reward.MoneyAward = &award
	}
	reward.MoneyCredit = nil
	request.Settlement.Reward = &reward
	items := make(map[uint32]uint32, len(request.Settlement.CollectedItems))
	for id, quantity := range request.Settlement.CollectedItems {
		items[id] = quantity
	}
	request.Settlement.CollectedItems = items
	service.adventureDeferred.Store(key, request)
	return nil
}

// A temporary database failure must not discard the departing account's
// original bonus/IP/item snapshot or replace its unknown escrow with zero.
func (service *PlayerService) retryDeferredAdventureRequests(ctx context.Context, gameID uint32) error {
	var requests []AdventureSettlementRequest
	service.adventureDeferred.Range(func(key, value any) bool {
		if key.(adventureDeferredKey).gameID == gameID {
			requests = append(requests, value.(AdventureSettlementRequest))
		}
		return true
	})
	if len(requests) == 0 {
		return nil
	}
	_, err := service.ApplyAdventureSettlements(ctx, requests)
	if err != nil {
		return fmt.Errorf("retry captured adventure departure rewards: %w", err)
	}
	return nil
}

// AdventureRewardLedgerState reports the durable escrow state of one game's
// adventure rewards so a terminal recovery can distinguish "the final ledger
// was paid" from "an earlier departure receipt exists".
func (service *PlayerService) AdventureRewardLedgerState(ctx context.Context, gameID uint32) (total, finalized, voided int, err error) {
	if service == nil || gameID == 0 {
		return 0, 0, 0, fmt.Errorf("adventure reward ledger state requires a game ID")
	}
	repository, ok := service.repository.(interface {
		AdventureRewardLedgerState(context.Context, string, uint32) (int, int, int, error)
	})
	if !ok {
		return 0, 0, 0, fmt.Errorf("repository does not support adventure reward ledger state")
	}
	return repository.AdventureRewardLedgerState(ctx, service.rewardRunNonce, gameID)
}

// AdventureRewardRecipientStates classifies the durable ledger rows of exactly
// the frozen room-settlement recipients. A finalized row is written by the
// same SQL batch as that account's profile, unlike an earlier departure-stage
// reward event.
func (service *PlayerService) AdventureRewardRecipientStates(ctx context.Context, gameID uint32, uins []uint32) (map[uint32]byte, error) {
	if service == nil || gameID == 0 || len(uins) == 0 {
		return nil, fmt.Errorf("adventure recipient states require a game and accounts")
	}
	repository, ok := service.repository.(interface {
		AdventureRewardRecipientStates(context.Context, string, uint32, []uint32) (map[uint32]byte, error)
	})
	if !ok {
		return nil, fmt.Errorf("repository does not support adventure recipient states")
	}
	return repository.AdventureRewardRecipientStates(ctx, service.rewardRunNonce, gameID, uins)
}

// RoomSettlementBatch reads the same-transaction room-wide credential. It is
// the only proof that a specific owner+recipient batch committed; a per-stage
// receipt (which a departure can also write) is never substituted for it.
func (service *PlayerService) RoomSettlementBatch(ctx context.Context, gameID uint32) (persistence.RoomSettlementBatch, bool, error) {
	if service == nil || gameID == 0 {
		return persistence.RoomSettlementBatch{}, false, fmt.Errorf("room settlement batch requires a game ID")
	}
	repository, ok := service.repository.(interface {
		RoomSettlementBatch(context.Context, string, uint32) (persistence.RoomSettlementBatch, bool, error)
	})
	if !ok {
		return persistence.RoomSettlementBatch{}, false, fmt.Errorf("repository does not support room settlement credentials")
	}
	return repository.RoomSettlementBatch(ctx, service.rewardRunNonce, gameID)
}

// VoidUnpaidAdventureRewards closes the unpaid escrow of a permanently denied
// room game and drops any in-memory deferred request for the same game. It
// never touches finalized rows or already committed rewards.
func (service *PlayerService) VoidUnpaidAdventureRewards(ctx context.Context, gameID uint32) error {
	if service == nil || gameID == 0 {
		return fmt.Errorf("voided adventure rewards require a game ID")
	}
	repository, ok := service.repository.(interface {
		VoidUnpaidAdventureRewards(context.Context, string, uint32) (int64, error)
	})
	if !ok {
		return fmt.Errorf("repository does not support voiding unpaid adventure rewards")
	}
	if _, err := repository.VoidUnpaidAdventureRewards(ctx, service.rewardRunNonce, gameID); err != nil {
		return err
	}
	service.adventureDeferred.Range(func(key, _ any) bool {
		if key.(adventureDeferredKey).gameID == gameID {
			service.adventureDeferred.Delete(key)
		}
		return true
	})
	return nil
}

// RegisterAdventureParticipants captures the original party and the peer IP
// observed by the TCP server. Departures do not erase these rows.
func (service *PlayerService) RegisterAdventureParticipants(ctx context.Context, entries []persistence.AdventureReward) error {
	repository, ok := service.repository.(adventureRewardRepository)
	if !ok {
		return fmt.Errorf("repository does not support adventure reward accounting")
	}
	return repository.InitializeAdventureRewards(ctx, service.rewardRunNonce, entries)
}

func (service *PlayerService) expandAdventureFinalSettlement(ctx context.Context, requests []AdventureSettlementRequest) ([]AdventureSettlementRequest, error) {
	var final *persistence.AdventureReward
	var finalRouteID uint32
	var finalContributions map[uint32]adventurereward.ContributionSnapshot
	seen := make(map[uint32]bool, len(requests))
	for _, request := range requests {
		seen[request.UIN] = true
		if reward := request.Settlement.Reward; reward != nil && reward.Final {
			if final != nil && (final.GameID != reward.GameID || final.WholeElapsedMS != reward.WholeElapsedMS || final.ShortestStageMS != reward.ShortestStageMS || final.ClearTimeViolated != reward.ClearTimeViolated ||
				final.ItemUseRuleVersion != reward.ItemUseRuleVersion || final.ItemUseCount != reward.ItemUseCount || final.ItemUsePercent != reward.ItemUsePercent ||
				!reflect.DeepEqual(final.MinimumVictoryEvidence, reward.MinimumVictoryEvidence)) {
				return nil, fmt.Errorf("adventure settlement mixes match clocks")
			}
			if reward.RouteID != 0 {
				if finalRouteID != 0 && finalRouteID != reward.RouteID {
					return nil, fmt.Errorf("adventure settlement mixes original routes")
				}
				finalRouteID = reward.RouteID
			}
			final = reward
			if len(finalContributions) == 0 && len(request.Settlement.Contributions) != 0 {
				finalContributions = request.Settlement.Contributions
			}
		}
	}
	if final == nil {
		return requests, nil
	}
	if err := service.retryDeferredAdventureRequests(ctx, final.GameID); err != nil {
		return nil, err
	}
	repository, ok := service.repository.(adventureRewardRepository)
	if !ok {
		return nil, fmt.Errorf("repository does not support adventure reward accounting")
	}
	pending, err := repository.PendingAdventureRewards(ctx, service.rewardRunNonce, final.GameID)
	if err != nil {
		return nil, err
	}
	for _, reward := range pending {
		if seen[reward.UIN] {
			continue
		}
		if !reward.Ready {
			return nil, fmt.Errorf("adventure game %d account %d has no committed departure reward; retain pending record for retry or administrative review", reward.GameID, reward.UIN)
		}
		if reward.RouteID != 0 && finalRouteID != 0 && reward.RouteID != finalRouteID {
			return nil, fmt.Errorf("adventure settlement mixes original routes")
		}
		if reward.RouteID != 0 {
			finalRouteID = reward.RouteID
		}
		// A legacy route0 remains unknown. The final account's known route is
		// not evidence about this escrow; settle it normally without the x2.
		reward.Final, reward.Ready = true, true
		reward.WholeElapsedMS, reward.ShortestStageMS = final.WholeElapsedMS, final.ShortestStageMS
		reward.ClearTimeViolated = final.ClearTimeViolated
		// The departed account is settled with the party's final item-use
		// snapshot, never with whatever was known when it left.
		reward.ItemUseRuleVersion, reward.ItemUseCount, reward.ItemUsePercent = final.ItemUseRuleVersion, final.ItemUseCount, final.ItemUsePercent
		// End-of-journey damage evidence is per account, so it is never copied
		// from the connected finisher. Only a sealed snapshot for this UIN is
		// applied; otherwise the row keeps its legacy zero snapshot.
		if snapshot, ok := finalContributions[reward.UIN]; ok {
			reward.ContributionRuleVersion, reward.ContributionPercent = snapshot.Version, snapshot.Percent
		}
		reward.MinimumVictoryEvidence = append([]securityaudit.MinimumVictoryEvidence(nil), final.MinimumVictoryEvidence...)
		result := game.GameResultLoss
		if reward.Won {
			result = game.GameResultWin
		}
		requests = append(requests, AdventureSettlementRequest{UIN: reward.UIN, Settlement: AdventureSettlement{
			Result: result, AdventurePoints: reward.BaseCourage, Reward: &reward,
		}})
	}
	return requests, nil
}

// AdventureSettlementCarry is the server-frozen whole-party evidence of one
// concluded journey. ItemUseCount is the party's final active-item total, so a
// player who left earlier is settled with that total instead of the count
// observed at departure.
type AdventureSettlementCarry struct {
	ElapsedMS, ShortestStageMS uint32
	ClearTimeViolated          bool
	MinimumVictoryEvidence     []securityaudit.MinimumVictoryEvidence
	ItemUseCount               uint32
	// Contributions freezes the sealed end evidence of every still-pending
	// account before its departure escrow is finalized. Missing entries keep
	// the row's legacy zero snapshot instead of assuming zero damage.
	Contributions map[uint32]adventurereward.ContributionSnapshot
}

// FinalizeDeferredAdventureRewards finishes a party even when its final
// connection has gone away. It loads balances afresh under the same account
// locks as ordinary profile/GM updates, never an old scene snapshot. Callers
// without a captured battle keep the legacy item-use meaning.
func (service *PlayerService) FinalizeDeferredAdventureRewards(ctx context.Context, gameID, elapsedMS, shortestMS uint32, clearTimeViolated ...bool) (map[uint32]SettlementResult, error) {
	return service.finalizeDeferredAdventureRewardsWithMinimum(ctx, gameID, elapsedMS, shortestMS, clearTimeViolated, nil)
}

// FinalizeDeferredAdventureRewardsWithMinimum preserves server-owned stage
// evidence when every live connection has already left the original party.
func (service *PlayerService) FinalizeDeferredAdventureRewardsWithMinimum(ctx context.Context, gameID, elapsedMS, shortestMS uint32, clearTimeViolated bool, proofs []securityaudit.MinimumVictoryEvidence) (map[uint32]SettlementResult, error) {
	return service.finalizeDeferredAdventureRewardsWithMinimum(ctx, gameID, elapsedMS, shortestMS, []bool{clearTimeViolated}, proofs)
}

// FinalizeCapturedAdventureRewards finishes the pre-frozen escrow with the
// captured battle's final whole-party active-item count. Every pending account,
// including one that left before the last item was used, receives the same
// snapshot, and the snapshot is written by the same settlement transaction as
// the award.
func (service *PlayerService) FinalizeCapturedAdventureRewards(ctx context.Context, gameID uint32, carry AdventureSettlementCarry) (map[uint32]SettlementResult, error) {
	return service.finalizeDeferredAdventureRewards(ctx, gameID, carry, true)
}

func (service *PlayerService) finalizeDeferredAdventureRewardsWithMinimum(ctx context.Context, gameID, elapsedMS, shortestMS uint32, clearTimeViolated []bool, proofs []securityaudit.MinimumVictoryEvidence) (map[uint32]SettlementResult, error) {
	carry := AdventureSettlementCarry{ElapsedMS: elapsedMS, ShortestStageMS: shortestMS, MinimumVictoryEvidence: proofs}
	if len(clearTimeViolated) > 0 {
		carry.ClearTimeViolated = clearTimeViolated[0]
	}
	return service.finalizeDeferredAdventureRewards(ctx, gameID, carry, false)
}

func (service *PlayerService) finalizeDeferredAdventureRewards(ctx context.Context, gameID uint32, carry AdventureSettlementCarry, itemSnapshot bool) (map[uint32]SettlementResult, error) {
	if err := service.retryDeferredAdventureRequests(ctx, gameID); err != nil {
		return nil, err
	}
	repository, ok := service.repository.(adventureRewardRepository)
	if !ok {
		return nil, fmt.Errorf("repository does not support adventure reward accounting")
	}
	pending, err := repository.PendingAdventureRewards(ctx, service.rewardRunNonce, gameID)
	if err != nil || len(pending) == 0 {
		return nil, err
	}
	// The retained live battle provides frozen proofs. A has not been computed.
	// This is never called to resume an old boot; its rows remain admin-only.
	for _, proof := range carry.MinimumVictoryEvidence {
		if err := service.RecordMinimumVictoryStage(ctx, pending[0].UIN, proof); err != nil {
			return nil, err
		}
	}
	requests := make([]AdventureSettlementRequest, 0, len(pending))
	for _, reward := range pending {
		if !reward.Ready {
			return nil, fmt.Errorf("adventure game %d account %d has no committed departure reward; retain pending record for retry or administrative review", gameID, reward.UIN)
		}
		reward.Final, reward.Ready = true, true
		reward.WholeElapsedMS, reward.ShortestStageMS = carry.ElapsedMS, carry.ShortestStageMS
		reward.MinimumVictoryEvidence = append([]securityaudit.MinimumVictoryEvidence(nil), carry.MinimumVictoryEvidence...)
		reward.ClearTimeViolated = carry.ClearTimeViolated
		if itemSnapshot {
			reward.ItemUseRuleVersion = adventurereward.ItemUseRuleVersion
			reward.ItemUseCount = carry.ItemUseCount
			reward.ItemUsePercent = adventurereward.ItemUseExperiencePercent(carry.ItemUseCount)
		}
		if snapshot, ok := carry.Contributions[reward.UIN]; ok {
			reward.ContributionRuleVersion, reward.ContributionPercent = snapshot.Version, snapshot.Percent
		}
		result := game.GameResultLoss
		if reward.Won {
			result = game.GameResultWin
		}
		requests = append(requests, AdventureSettlementRequest{UIN: reward.UIN, Settlement: AdventureSettlement{Result: result, AdventurePoints: reward.BaseCourage, Reward: &reward}})
	}
	return service.ApplyAdventureSettlements(ctx, requests)
}

// compatibilityMode suppresses automatic behavior penalties at the final
// application sink, including reconstructed departed-player and retry requests.
// The actual server clocks and ordinary time-based award scaling are retained.
func prepareAdventureReward(uin uint32, settlement *AdventureSettlement, compatibilityMode ...bool) error {
	if settlement.Reward == nil {
		return nil
	}
	if settlement.Result != game.GameResultLoss && settlement.Result != game.GameResultWin {
		return fmt.Errorf("unsupported adventure settlement result %d", settlement.Result)
	}
	reward := *settlement.Reward
	if err := persistence.ValidateAdventureTeamMoneyAward(reward.MoneyAward); err != nil {
		return err
	}
	if reward.MoneyAward != nil {
		award := *reward.MoneyAward
		award.DirectRequested = award.Requested
		reward.MoneyAward = &award
	}
	reward.MoneyCredit = nil
	if reward.GameID == 0 || (reward.UIN != 0 && reward.UIN != uin) {
		return fmt.Errorf("adventure reward account or match mismatch")
	}
	if err := securityaudit.ValidateMinimumVictoryEvidence(reward.GameID, reward.MinimumVictoryEvidence); err != nil {
		return err
	}
	reward.MinimumVictoryEvidence = append([]securityaudit.MinimumVictoryEvidence(nil), reward.MinimumVictoryEvidence...)
	reward.UIN, reward.Ready = uin, true
	if reward.AwardMultiplier == 0 {
		reward.AwardMultiplier = 1
	}
	if !adventurereward.ValidMultiplier(reward.AwardMultiplier) {
		return fmt.Errorf("invalid adventure award multiplier %g", reward.AwardMultiplier)
	}
	reward.BaseCourage, reward.Won = settlement.AdventurePoints, settlement.Result == game.GameResultWin
	reward.ExperienceMultiplier, reward.CourageMultiplier = 0, 0
	reward.AwardedExperience, reward.DeductedExperience, reward.DeductedCourage = 0, 0, 0
	reward.NormalFinalExperience, reward.RequestedDeduction = 0, 0
	reward.BalanceBefore, reward.BalanceAfter = 0, 0
	if reward.Final {
		// The whole-party active-item multiplier is a final-settlement fact. A
		// legacy (version 0) row keeps the original award; the current rule must
		// carry its exact count and derived percent.
		if !adventurereward.ItemUseSnapshotValid(reward.ItemUseRuleVersion, reward.ItemUseCount, reward.ItemUsePercent) {
			return fmt.Errorf("invalid adventure item-use snapshot version=%d uses=%d percent=%d",
				reward.ItemUseRuleVersion, reward.ItemUseCount, reward.ItemUsePercent)
		}
		if !adventurereward.ContributionSnapshotValid(reward.ContributionRuleVersion, reward.ContributionPercent) {
			return fmt.Errorf("invalid adventure contribution snapshot version=%d percent=%d",
				reward.ContributionRuleVersion, reward.ContributionPercent)
		}
		if reward.WholeElapsedMS == 0 {
			return fmt.Errorf("final adventure reward requires a server elapsed time")
		}
		if reward.Won && (len(compatibilityMode) == 0 || !compatibilityMode[0]) {
			reward.ExperienceMultiplier = match.AdventureExperiencePenaltyMultiplier(reward.WholeElapsedMS)
			reward.CourageMultiplier = match.AdventureCouragePenaltyMultiplier(reward.ShortestStageMS)
			if reward.ClearTimeViolated {
				// Replace the old ban, and any overlapping legacy time tiers,
				// with one negative ten-times ordinary match award.
				reward.ExperienceMultiplier, reward.CourageMultiplier = 10, 0
			}
		}
		if reward.Won && len(reward.MinimumVictoryEvidence) > 0 {
			// Explicit new evidence activates only this rule. Do not restore
			// old short-run tiers or HP/behavior bans in compatibility mode.
			reward.ExperienceMultiplier, reward.CourageMultiplier = 10, 0
		}
	} else {
		// A departure escrow is not a settlement: the party keeps using props
		// after the player left, so only the final write carries the snapshot.
		reward.ItemUseRuleVersion, reward.ItemUseCount, reward.ItemUsePercent = 0, 0, 0
		reward.ContributionRuleVersion, reward.ContributionPercent = 0, 0
	}
	settlement.Reward = &reward
	return nil
}

func subtractAdventurePenalty(balance int64, base, multiplier uint32) int64 {
	// The product may exceed INT64_MAX. Compare in uint64 before conversion.
	balance = max(game.MinAdventureExperience, min(balance, game.MaxAdventureExperience))
	amount := uint64(base) * uint64(multiplier)
	if amount >= uint64(balance-game.MinAdventureExperience) {
		return game.MinAdventureExperience
	}
	return balance - int64(amount)
}

func adventureBaseRankingChange(info game.GameInfo, settlement AdventureSettlement) persistence.BaseRankingChange {
	base := settlement.AdventurePoints
	if reward := settlement.Reward; reward != nil {
		if !reward.Final {
			return persistence.BaseRankingChange{}
		}
		if reward.RankingBaseCourage != nil {
			base = *reward.RankingBaseCourage
		}
		penalty := reward.ExperienceMultiplier
		if reward.CourageMultiplier > penalty {
			penalty = reward.CourageMultiplier
		}
		if penalty != 0 {
			if reward.ClearTimeViolated {
				base = adventurereward.AwardWithTime(base, 1, match.AdventureExperienceTimePercent(reward.WholeElapsedMS))
			}
			after := subtractAdventurePenalty(info.ExtPoint, base, penalty)
			return persistence.BaseRankingChange{Courage: int64(after) - int64(info.ExtPoint)}
		}
		// Short-run reductions remain in effect; longer-run experience
		// bonuses do not inflate the base leaderboard.
		percent := match.AdventureExperienceTimePercent(reward.WholeElapsedMS)
		if percent > 100 {
			percent = 100
		}
		base = uint32(uint64(base) * uint64(percent) / 100)
	}
	_, progression := game.ApplyAdventureExperience(info, base)
	return persistence.BaseRankingChange{Courage: int64(progression.AppliedPoints)}
}

func projectAdventureReward(info game.GameInfo, reward *persistence.AdventureReward) (game.GameInfo, game.ProgressionChange) {
	if !reward.Final {
		return game.ApplyAdventureExperience(info, 0)
	}
	minimumPenalty := reward.Won && len(reward.MinimumVictoryEvidence) > 0
	// The original client's adventure level and courage use the same ExtPoint
	// balance. Point/Degree belong to competitive play and must never change
	// here. Apply a time award once, or the strongest penalty once.
	multiplier := reward.ExperienceMultiplier
	if reward.CourageMultiplier > multiplier {
		multiplier = reward.CourageMultiplier
	}
	if multiplier == 0 {
		return game.ApplyAdventureExperience(info, normalAdventureAward(reward, info.ExtPoint))
	}
	previous := info.ExtPoint
	base := reward.BaseCourage
	if reward.ClearTimeViolated {
		// Legacy clear-time penalty keeps its original base: the journey
		// route-time bonus and the active-item snapshot never enter it.
		base = adventurereward.AwardWithTime(base, reward.AwardMultiplier, match.AdventureExperienceTimePercent(reward.WholeElapsedMS))
	}
	if minimumPenalty {
		// A is exactly the XP the normal path would commit at the freshly
		// loaded balance: same route/time factors, same low-level bonus, same
		// lifetime cap and same final item-use and contribution multipliers. This
		// preview never writes a positive award before the deduction.
		base = normalAdventureCredited(reward, info.ExtPoint)
		reward.NormalFinalExperience = base
		reward.RequestedDeduction = uint64(base) * 10
		reward.BalanceBefore = previous
	}
	info.ExtPoint = subtractAdventurePenalty(info.ExtPoint, base, multiplier)
	if minimumPenalty {
		reward.BalanceAfter = info.ExtPoint
	}
	previousRank, currentRank := game.AdventureRankForPoints(previous), game.AdventureRankForPoints(info.ExtPoint)
	return info, game.ProgressionChange{PreviousPoints: previous, CurrentPoints: info.ExtPoint,
		PreviousLevel: uint16(previousRank.Level), CurrentLevel: uint16(currentRank.Level)}
}

// normalAdventureAward is the ordinary positive-credit path. Order: map/party/
// VIP multiplier and whole-route time percent rounded once, then the existing
// low-balance bonus, then the whole-party active-item multiplier, and finally
// the per-account contribution tier. The lifetime cap stays in
// ApplyAdventureExperience, exactly as before. The contribution tier is the
// last positive multiplier so the panel and the durable balance can share its
// exact percentage and truncation.
func normalAdventureAward(reward *persistence.AdventureReward, balance int64) uint32 {
	multiplier := reward.AwardMultiplier
	if multiplier == 0 {
		multiplier = 1
	}
	percent := match.AdventureExperienceTimePercent(reward.WholeElapsedMS) * adventurereward.JourneyTimePercent(reward.RouteID, reward.WholeElapsedMS) / 100
	award := adventurereward.AwardWithTime(reward.BaseCourage, multiplier, percent)
	award = adventureItemUseAward(reward, AdventureProgressionReward(balance, award))
	return adventureContributionAward(reward, award)
}

// normalAdventureCredited reports the actual ExtPoint growth the normal path
// would commit at this balance, including the existing lifetime cap.
func normalAdventureCredited(reward *persistence.AdventureReward, balance int64) uint32 {
	previous := max(game.MinAdventureExperience, min(balance, game.MaxAdventureExperience))
	preview, _ := game.ApplyAdventureExperience(game.GameInfo{ExtPoint: previous}, normalAdventureAward(reward, balance))
	return uint32(preview.ExtPoint - previous)
}

// adventureContributionAward applies the frozen per-account tier exactly once
// after every positive multiplier. A legacy zero snapshot (unknown evidence)
// and the neutral 100% leave the ordinary award unchanged.
func adventureContributionAward(reward *persistence.AdventureReward, award uint32) uint32 {
	if reward == nil || !adventurereward.ContributionSnapshotValid(reward.ContributionRuleVersion, reward.ContributionPercent) {
		return award
	}
	return adventurereward.ContributionExperienceAward(award, reward.ContributionPercent)
}

// adventureItemUseAward applies the whole-party active-item multiplier exactly
// once to the ordinary positive award. A legacy (version 0) or inconsistent
// snapshot never changes the award, so old rows and old settlements keep their
// original semantics and are never topped up retroactively.
func adventureItemUseAward(reward *persistence.AdventureReward, award uint32) uint32 {
	if reward == nil || reward.ItemUseRuleVersion != adventurereward.ItemUseRuleVersion {
		return award
	}
	if !adventurereward.ItemUseSnapshotValid(reward.ItemUseRuleVersion, reward.ItemUseCount, reward.ItemUsePercent) {
		return award
	}
	return adventurereward.ItemUseExperienceAward(award, reward.ItemUsePercent)
}

// Unpersisted fixture/capture servers use the same adventure-only award math.
func adventureAwardWithoutLedger(base uint32, multiplier float64) uint32 {
	return adventurereward.Award(base, multiplier)
}
