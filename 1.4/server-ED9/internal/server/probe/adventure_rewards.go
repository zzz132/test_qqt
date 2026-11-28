package probe

import (
	"context"
	"fmt"

	"qqtang/internal/game/adventurereward"
	"qqtang/internal/game/match"
	"qqtang/internal/game/moneyreward"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/application"
	"qqtang/internal/server/persistence"
)

func (server *Server) registerAdventureParticipants(gameID uint32, participants []match.AdventureParticipant) error {
	if server.playerStore == nil {
		return nil
	}
	// Player IDs are reused between rooms. Bind registration to the original
	// authenticated accounts so another room or an observer cannot enter this
	// journey's deferred ledger and prevent its final settlement.
	peers := make(map[uint32]string, len(participants))
	server.liveMu.RLock()
	for _, session := range server.liveSessions {
		if uin := session.liveUIN.Load(); uin != 0 {
			peers[uin] = session.remoteAddress
		}
	}
	server.liveMu.RUnlock()
	seen := make(map[uint32]bool, len(participants))
	var rewards []persistence.AdventureReward
	for _, participant := range participants {
		if participant.UIN == 0 || !game.IsHumanPlayerID(participant.PlayerID) || seen[participant.UIN] {
			continue
		}
		seen[participant.UIN] = true
		rewards = append(rewards, persistence.AdventureReward{UIN: participant.UIN, GameID: gameID, RemoteIP: peers[participant.UIN]})
	}
	players, err := server.players()
	if err != nil {
		return err
	}
	return players.RegisterAdventureParticipants(context.Background(), rewards)
}

// Called while the scene's session mutex is held. Its IP comes from the TCP
// peer, never the player-supplied UDP endpoint or an untrusted request field.
// A room-wide batch passes one frozen item-use snapshot so every member row of
// the same transaction records the identical party total.
func (server *Server) adventureRewardForSession(session *connectionSession, settlement adventureSettlementCommit, final bool, snapshot ...adventureItemUseSnapshot) (*persistence.AdventureReward, error) {
	if server.playerStore == nil {
		return nil, nil
	}
	battle, err := server.adventureBattle(session.CurrentGameID)
	if err != nil {
		return nil, err
	}
	var base uint32
	if settlement.RankingBaseCourage != nil {
		base = *settlement.RankingBaseCourage
	} else {
		base, err = adventureBaseRankingCourage(battle, session.Profile.PlayerID, settlement.Result)
		if err != nil {
			return nil, err
		}
	}
	itemIDs, petID, petTypeID, err := server.carriedPetEffectItemIDs(session)
	if err != nil {
		return nil, err
	}
	if petID != 0 {
		percent, _ := server.petRewardBonusesForType(petTypeID, itemIDs, "勇气")
		base = adventureBaseCourageAfterPetReduction(base, percent)
	}
	reward := persistence.AdventureReward{UIN: session.UIN, GameID: session.CurrentGameID, RemoteIP: session.remoteAddress,
		RouteID:           battle.CourageRewardPolicy().RouteID,
		AwardMultiplier:   battle.CourageRewardPolicy().Multiplier(),
		ClearTimeViolated: battle.ClearTimeViolated(),
		BaseCourage:       settlement.AdventurePoints, RankingBaseCourage: &base, Won: settlement.Result == game.GameResultWin, Ready: true, Final: final,
		WholeElapsedMS: battle.ElapsedMilliseconds(), ShortestStageMS: battle.ShortestCompletedStageMilliseconds()}
	if policy, clearedAt := battle.FinalCoinAward(session.Profile.PlayerID, session.UIN); !clearedAt.IsZero() &&
		server.contest(session.CurrentGameID) == nil && server.contestPlanForRoom(session.RoomID) == nil {
		reward.MoneyAward = &persistence.MoneyAward{Bucket: "adventure", Day: moneyreward.Day(clearedAt),
			DailyLimit: policy.DailyLimit, Requested: policy.DirectAmount()}
	}
	if final {
		// Freeze the sealed end-of-journey tier for this account. Unknown
		// evidence stays a zero snapshot and keeps the original award.
		if damage, total, known := battle.AdventureContribution(session.Profile.PlayerID, session.UIN); known {
			snapshot := adventurereward.ContributionSnapshotFor(damage, total)
			reward.ContributionRuleVersion, reward.ContributionPercent = snapshot.Version, snapshot.Percent
		}
		// One journey-wide snapshot for every final row of this battle. A
		// departed teammate's escrow is rewritten from the same final total by
		// the settlement expansion, never from the count seen at departure.
		if len(snapshot) != 0 {
			snapshot[0].applyTo(&reward)
		} else {
			adventureItemUseSnapshotFor(battle).applyTo(&reward)
		}
	}
	if server.config.EnableMinimumVictoryPenalty {
		reward.MinimumVictoryEvidence = battle.MinimumVictoryEvidence()
	}
	return &reward, nil
}

// adventureItemUseSnapshot is the frozen whole-party active-item multiplier of
// one concluded journey. Version zero keeps the legacy award.
type adventureItemUseSnapshot struct {
	version, count, percent uint32
}

func adventureItemUseSnapshotFor(battle *match.AdventureBattle) adventureItemUseSnapshot {
	count := battle.ItemUseCount()
	return adventureItemUseSnapshot{version: adventurereward.ItemUseRuleVersion, count: count, percent: adventurereward.ItemUseExperiencePercent(count)}
}

func (snapshot adventureItemUseSnapshot) applyTo(reward *persistence.AdventureReward) {
	if reward == nil {
		return
	}
	reward.ItemUseRuleVersion, reward.ItemUseCount, reward.ItemUsePercent = snapshot.version, snapshot.count, snapshot.percent
}

// apply scales an already doubled ordinary credit exactly once. A legacy or
// inconsistent snapshot leaves the award unchanged.
func (snapshot adventureItemUseSnapshot) apply(award uint32) uint32 {
	if snapshot.version != adventurereward.ItemUseRuleVersion ||
		!adventurereward.ItemUseSnapshotValid(snapshot.version, snapshot.count, snapshot.percent) {
		return award
	}
	return adventurereward.ItemUseExperienceAward(award, snapshot.percent)
}

// adventureItemUseSnapshotForGame freezes the snapshot once per room-wide
// settlement batch. A retired/missing battle keeps the legacy meaning.
func (server *Server) adventureItemUseSnapshotForGame(gameID uint32) adventureItemUseSnapshot {
	battle, err := server.adventureBattle(gameID)
	if err != nil || battle == nil {
		return adventureItemUseSnapshot{}
	}
	return adventureItemUseSnapshotFor(battle)
}

// adventureContributionsByUIN freezes the sealed end evidence used to finish
// departed escrow rows in the same live settlement batch. An absent battle or
// unavailable evidence returns nil, which keeps each pending row's legacy
// zero snapshot instead of inventing zero damage.
func (server *Server) adventureContributionsByUIN(gameID uint32) map[uint32]adventurereward.ContributionSnapshot {
	battle, err := server.adventureBattle(gameID)
	if err != nil || battle == nil {
		return nil
	}
	return battle.AdventureContributionsByUIN()
}

func (server *Server) deferAdventureDepartureReward(session *connectionSession, battle *match.AdventureBattle, connectionID string) error {
	if server.playerStore == nil {
		return nil
	}
	statistics, err := battle.PlayerStatistics(session.Profile.PlayerID)
	if err != nil {
		return err
	}
	gameOver := game.GameOverData{GameMode: game.SettlementGameModeAdventure, Results: []game.GameResultData{{
		PlayerID: session.Profile.PlayerID, Result: game.GameResultLoss,
		Fields: (game.AdventureResultStatistics{KillCount: statistics.KillCount, KillScore: statistics.KillScore,
			RescueCount: statistics.RescueCount, RescueScore: statistics.RescueScore,
			RewardCount: statistics.RewardCount, RewardScore: statistics.RewardScore}).GameResultFields(),
	}}}
	applyAdventureOutcomeCourageMultiplier(&gameOver)
	if battle.FinalVictoryWon(session.Profile.PlayerID) {
		gameOver.Results[0].Result = game.GameResultWin
		// Rebuild the outcome scale from the original statistics below.
		gameOver.Results[0].Fields = (game.AdventureResultStatistics{KillCount: statistics.KillCount, KillScore: statistics.KillScore,
			RescueCount: statistics.RescueCount, RescueScore: statistics.RescueScore,
			RewardCount: statistics.RewardCount, RewardScore: statistics.RewardScore}).GameResultFields()
		applyAdventureOutcomeCourageMultiplier(&gameOver)
	}
	server.applyAdventurePetCourageBonus(&gameOver, []*connectionSession{session}, battle)
	settlement, err := adventureSettlementForPlayer(gameOver, session.Profile.PlayerID)
	if err != nil {
		return err
	}
	settlement.Deferred = true
	if err = attachAdventureCollectedItems(battle, session.Profile.PlayerID, &settlement); err != nil {
		return err
	}
	return server.commitAdventureSettlement(session, settlement, connectionID)
}

func (server *Server) beginAdventureSettlement(uin, gameID uint32, roomID uint16) error {
	if state, active := server.worldState().Room(roomID); active {
		snapshot := state.Snapshot()
		if snapshot.Phase == roomstate.PhaseSettling && snapshot.ActiveGameID == gameID {
			return nil
		}
	}
	_, err := server.worldState().BeginSettlement(uin, gameID)
	return err
}

func (server *Server) finalizeDeferredAdventureRewards(gameID uint32, battle *match.AdventureBattle) error {
	if server.playerStore == nil || battle == nil {
		return nil
	}
	players, err := server.players()
	if err != nil {
		return err
	}
	var results map[uint32]application.SettlementResult
	carry := application.AdventureSettlementCarry{
		ElapsedMS: battle.ElapsedMilliseconds(), ShortestStageMS: battle.ShortestCompletedStageMilliseconds(),
		ClearTimeViolated: battle.ClearTimeViolated(), ItemUseCount: battle.ItemUseCount(),
		Contributions: battle.AdventureContributionsByUIN(),
	}
	if server.config.EnableMinimumVictoryPenalty {
		carry.MinimumVictoryEvidence = battle.MinimumVictoryEvidence()
	}
	// The captured battle supplies the party's final item-use total, so a
	// departed account is paid with the journey total rather than its exit
	// snapshot.
	results, err = players.FinalizeCapturedAdventureRewards(context.Background(), gameID, carry)
	if err != nil {
		return fmt.Errorf("finish original adventure party: %w", err)
	}
	server.syncAdventureRewardResults(results, nil)
	proof := make(map[uint32]roomCoinProof, len(results))
	for uin, result := range results {
		proof[uin] = roomCoinProof{nickname: result.Profile.Nickname, credit: result.MoneyCredit}
	}
	server.retryCommittedRoomCoinProof(gameID, proof)
	return nil
}
