package probe

import (
	"context"
	"fmt"
	"time"

	"qqtang/internal/game/adventurereward"
	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/application"
	"qqtang/internal/server/persistence"
)

// adventureDisplayAward is the display-only input shared with the durable
// settlement projection. It exists so the result table and the committed
// ExtPoint use the same frozen clocks, route and active-item snapshot.
type adventureDisplayAward struct {
	multiplier        float64
	elapsedMS         uint32
	shortestStageMS   uint32
	clearTimeViolated bool
	penaltiesEnabled  bool
	routeID           uint32
	itemUse           adventureItemUseSnapshot
	contributions     map[uint16]match.AdventureContributionTier
}

// Keep ordinary statistics available for the server's reward calculation.
// The old client sums unsigned score fields into local courage, so a penalized
// display must contain zero growth rather than a wrapped negative number.
func adventureRewardDisplay(data game.GameOverData, battle *match.AdventureBattle) game.GameOverData {
	if battle == nil {
		// Preserve callers without a battle clock: no inferred reduction.
		return adventureRewardDisplayWithClock(data, 1, 40000, 0)
	}
	policy := battle.CourageRewardPolicy()
	return adventureRewardDisplayWithPolicy(data, adventureDisplayAward{
		multiplier: policy.Multiplier(), elapsedMS: battle.ElapsedMilliseconds(),
		shortestStageMS: battle.ShortestCompletedStageMilliseconds(), clearTimeViolated: battle.ClearTimeViolated(),
		penaltiesEnabled: true, routeID: policy.RouteID, itemUse: adventureItemUseSnapshotFor(battle),
		contributions: battle.AdventureContributionSnapshots(),
	})
}

// Use the same frozen whole-run clock and multiplication order as the durable
// reward projection. Raw statistics and account/GM bonuses are already in data;
// only the wire copy receives map and time multipliers. Account balance caps
// remain authoritative in the subsequent balance refresh and reward notice.
func adventureRewardDisplayWithClock(data game.GameOverData, multiplier float64, elapsedMS, shortestStageMS uint32, clearTimeViolated ...bool) game.GameOverData {
	violated := len(clearTimeViolated) > 0 && clearTimeViolated[0]
	return adventureRewardDisplayWithPolicy(data, adventureDisplayAward{
		multiplier: multiplier, elapsedMS: elapsedMS, shortestStageMS: shortestStageMS,
		clearTimeViolated: violated, penaltiesEnabled: true,
	})
}

func (server *Server) adventureRewardDisplay(data game.GameOverData, battle *match.AdventureBattle) game.GameOverData {
	if battle == nil {
		return adventureRewardDisplayWithPolicy(data, adventureDisplayAward{multiplier: 1, elapsedMS: 40000,
			penaltiesEnabled: server.config.adventureExperiencePenaltiesEnabled()})
	}
	policy := battle.CourageRewardPolicy()
	display := adventureRewardDisplayWithPolicy(data, adventureDisplayAward{
		multiplier: policy.Multiplier(), elapsedMS: battle.ElapsedMilliseconds(),
		shortestStageMS: battle.ShortestCompletedStageMilliseconds(), clearTimeViolated: battle.ClearTimeViolated(),
		penaltiesEnabled: server.config.adventureExperiencePenaltiesEnabled(), routeID: policy.RouteID,
		itemUse:       adventureItemUseSnapshotFor(battle),
		contributions: battle.AdventureContributionSnapshots(),
	})
	if server.config.EnableMinimumVictoryPenalty && len(battle.MinimumVictoryEvidence()) > 0 {
		for i := range display.Results {
			if display.Results[i].Result == game.GameResultWin {
				for f := range display.Results[i].Fields {
					display.Results[i].Fields[f].Score = 0
				}
			}
		}
	}
	return display
}

func adventureRewardDisplayWithPolicy(data game.GameOverData, policy adventureDisplayAward) game.GameOverData {
	if data.GameMode != game.SettlementGameModeAdventure {
		return data
	}
	multiplier, elapsedMS, shortestStageMS := policy.multiplier, policy.elapsedMS, policy.shortestStageMS
	display := data
	display.Results = append([]game.GameResultData(nil), data.Results...)
	stagePenalized := policy.penaltiesEnabled && match.AdventureCouragePenaltyMultiplier(shortestStageMS) != 0
	shortWinPenalized := policy.penaltiesEnabled && match.AdventureExperiencePenaltyMultiplier(elapsedMS) != 0
	guardPenalized := policy.penaltiesEnabled && policy.clearTimeViolated
	if multiplier == 0 {
		multiplier = 1
	}
	for i := range display.Results {
		display.Results[i].Point = 0 // XP comes from the authoritative balance push.
		display.Results[i].Fields = append([]game.GameResultField(nil), data.Results[i].Fields...)
		if (guardPenalized || stagePenalized || shortWinPenalized) && display.Results[i].Result == game.GameResultWin {
			for f := range display.Results[i].Fields {
				display.Results[i].Fields[f].Score = 0
			}
		} else {
			// Round the total once, then distribute its remainder across rows.
			// Saturating the map product before applying 30% would undercount.
			percent := match.AdventureExperienceTimePercent(elapsedMS)
			if policy.routeID != 0 {
				percent = percent * adventurereward.JourneyTimePercent(policy.routeID, elapsedMS) / 100
			}
			award := adventurereward.AwardWithTime(display.Results[i].TotalFieldScore(), multiplier, percent)
			if balance, ok := data.AdventureBalanceBefore[display.Results[i].PlayerID]; ok {
				award = application.AdventureProgressionReward(balance, award)
			}
			// The result table must show the same ordinary credit as the ledger,
			// including the whole-party active-item multiplier and the frozen
			// per-account contribution tier. The tier is the last positive
			// multiplier, matching the durable projection and its truncation.
			award = policy.itemUse.apply(award)
			if snapshot, ok := policy.contributions[display.Results[i].PlayerID]; ok {
				award = adventurereward.ContributionExperienceAward(award, snapshot.Percent)
			}
			scaleGameResultFieldsToTotal(&display.Results[i], award)
		}
	}
	return display
}

// Called after the final atomic profile commit and after GAME_OVER delivery.
// The caller owns session state (or its mutex); packetTemplate/writeTCP use
// independent transport locks. Pending rewards never claim to be credited.
func (server *Server) writeAdventureRewardNotifications(session *connectionSession, reward *persistence.AdventureReward, roomID uint16, gameID uint32) {
	if session == nil || reward == nil || !reward.Final || reward.UIN == 0 {
		return
	}
	template := session.packetTemplate()
	if len(template) == 0 || session.connection == nil {
		return
	}
	server.writeAdventureCoinSummary(session, roomID, gameID)
	if server.playerService != nil {
		if err := server.playerService.ReadProfileSnapshot(context.Background(), reward.UIN, func(latest game.PlayerProfile) error {
			// Retain the account lock through bounded queue acceptance. A shop
			// purchase must not enqueue a newer wallet before this older one.
			// This publisher never enters another session or account service.
			server.enqueueAdventureRewardNotifications(session, reward, roomID, gameID, template, latest)
			return nil
		}); err == nil {
			return
		} else {
			server.log(logEvent{Level: "warn", Event: "adventure_reward_notification_reload_failed", AccountID: fmt.Sprint(reward.UIN), ErrorContext: err.Error()})
		}
	}
	// Preserve the existing degraded notification on a failed authority read.
	// No durable profile or pending cache is changed by this fallback.
	profile := clonePlayerProfile(session.Profile)
	if pending := session.pendingProfile.Load(); pending != nil {
		// Shop changes may already be committed but still queued for this
		// connection. Keep their metadata without undoing the committed reward.
		profile = clonePlayerProfile(*pending)
		profile.GameInfo.Point, profile.GameInfo.ExtPoint, profile.GameInfo.Degree = session.Profile.GameInfo.Point, session.Profile.GameInfo.ExtPoint, session.Profile.GameInfo.Degree
	}
	server.enqueueAdventureRewardNotifications(session, reward, roomID, gameID, template, profile)
}

func (server *Server) enqueueAdventureRewardNotifications(session *connectionSession, reward *persistence.AdventureReward, roomID uint16, gameID uint32, template []byte, profile game.PlayerProfile) {
	refresh, err := game.BuildLocalPointsRefreshNotification(template, game.PointsRefreshNotification{
		UIN: reward.UIN, Time: uint32(time.Now().Unix()), GameInfo: profile.GameInfo,
		Identity: profile.Identity, Honor: profile.Honor, Patterns: profile.PatternPoints,
	})
	if err == nil {
		server.enqueueTCP(session.connection, session.connectionID, session.localAddress, session.remoteAddress, refresh, "qqt_adventure_reward_balances")
	} else {
		server.log(logEvent{Level: "warn", Event: "adventure_reward_balance_build_failed", AccountID: fmt.Sprint(reward.UIN), ErrorContext: err.Error()})
	}
	server.sendAdventureProgressToSession(session, reward.UIN, profile.GameInfo.ExtPoint, false)
	// Time penalties stay silent; a separate team coin credit can still be due.
	var message string
	if reward.ExperienceMultiplier == 0 && reward.CourageMultiplier == 0 {
		message = adventureRewardMessage(*reward, profile.GameInfo)
	}
	if credit := reward.MoneyCredit; credit != nil && reward.MoneyAward != nil {
		message += fmt.Sprintf("本次探险获得糖币 +%d（今日 %d/%d）。", credit.Awarded, credit.DailyTotal, reward.MoneyAward.DailyLimit)
	}
	if message == "" {
		return
	}
	var packet []byte
	if roomID != 0 {
		packet, err = game.BuildLocalRoomChatNotification(template, game.RoomChatNotification{
			SourcePlayerID: game.RoomChatSystemSourcePlayerID, DestinationPlayerID: session.Profile.PlayerID, Content: message,
		})
	} else {
		packet, err = game.BuildLocalAcrossSectionChatNotification(template, game.AcrossSectionChatNotification{
			SourceUIN: reward.UIN, Nickname: "系统", Content: message,
		})
	}
	if err == nil {
		server.enqueueTCP(session.connection, session.connectionID, session.localAddress, session.remoteAddress, packet, "qqt_adventure_reward_notice")
	} else {
		server.log(logEvent{Level: "warn", Event: "adventure_reward_notice_build_failed", AccountID: fmt.Sprint(reward.UIN), RoomID: fmt.Sprint(roomID), Result: fmt.Sprint(gameID), ErrorContext: err.Error()})
	}
}

// A departed participant may already have logged in again or entered another
// match. Resolve the current owning connection after commit, reload the latest
// balances rather than replaying an older result snapshot, and retain all new
// room/game/role routing. Work runs outside the original actor/session locks.
func (server *Server) syncAdventureRewardResults(results map[uint32]application.SettlementResult, skipUINs map[uint32]bool) {
	wanted := make(map[uint32]persistence.AdventureReward)
	for uin, result := range results {
		if !skipUINs[uin] && result.AdventureReward != nil && result.AdventureReward.Final {
			wanted[uin] = *result.AdventureReward
		}
	}
	if len(wanted) == 0 || server.playerService == nil {
		return
	}
	server.runAfter(0, func() {
		server.liveMu.RLock()
		candidates := make([]*connectionSession, 0, len(wanted))
		for _, candidate := range server.liveSessions {
			if candidate != nil {
				if _, ok := wanted[candidate.liveUIN.Load()]; ok {
					candidates = append(candidates, candidate)
				}
			}
		}
		server.liveMu.RUnlock()
		for _, candidate := range candidates {
			candidate.mu.Lock()
			reward, ok := wanted[candidate.liveUIN.Load()]
			if !ok || candidate.moderationKicked.Load() {
				candidate.mu.Unlock()
				continue
			}
			err := server.playerService.WithAdventureRewardBalances(context.Background(), reward.UIN, func(info game.GameInfo) {
				mergeAdventureRewardBalances(candidate, info, true)
			})
			if err == nil {
				server.writeAdventureRewardNotifications(candidate, &reward, candidate.RoomID, reward.GameID)
			} else {
				server.log(logEvent{Level: "warn", Event: "adventure_reward_balance_reload_failed", AccountID: fmt.Sprint(reward.UIN), ErrorContext: err.Error()})
			}
			candidate.mu.Unlock()
		}
	})
}

func applyAdventureRewardBalances(session *connectionSession, info game.GameInfo) {
	mergeAdventureRewardBalances(session, info, false)
}

// Wallet merging is restricted to the durable account-locked projection above.
// Existing callers holding only an XP receipt retain their no-wallet behavior.
func mergeAdventureRewardBalances(session *connectionSession, info game.GameInfo, withWallet bool) {
	if session == nil {
		return
	}
	// Also update an already queued shop snapshot without changing its inventory,
	// metadata or this connection's routing. Swap only the snapshot we inspected.
	for pending := session.pendingProfile.Load(); pending != nil; pending = session.pendingProfile.Load() {
		updated := clonePlayerProfile(*pending)
		updated.GameInfo.Point, updated.GameInfo.ExtPoint, updated.GameInfo.Degree = info.Point, info.ExtPoint, info.Degree
		if withWallet {
			updated.GameInfo.Money = info.Money
		}
		if session.pendingProfile.CompareAndSwap(pending, &updated) {
			break
		}
	}
	session.Profile.GameInfo.Point = info.Point
	session.Profile.GameInfo.ExtPoint = info.ExtPoint
	session.Profile.GameInfo.Degree = info.Degree
	if withWallet {
		session.Profile.GameInfo.Money = info.Money
	}
}

func adventureRewardMessage(reward persistence.AdventureReward, balances game.GameInfo) string {
	if reward.ExperienceMultiplier != 0 || reward.CourageMultiplier != 0 {
		return fmt.Sprintf("探险结算：探险经验（勇气）扣除%d，按最重档只扣一次，面板不显示扣分。现有探险经验（勇气）%d。",
			uint64(reward.DeductedExperience)+uint64(reward.DeductedCourage), balances.ExtPoint)
	}
	return fmt.Sprintf("探险结算：探险经验（勇气）增加%d。现有探险经验（勇气）%d。",
		reward.AwardedExperience, balances.ExtPoint)
}
