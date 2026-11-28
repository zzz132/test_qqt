package probe

import (
	"fmt"
	"sort"
	"time"

	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

type adventureNextMapResult struct {
	difficulty               *adventureDifficultyStage
	teamSteps                *teamStepStage
	response                 []byte
	result                   string
	followUp                 []byte
	followUpResult           string
	startFollowUp            []byte
	startFollowUpResult      string
	startFollowUpDelay       time.Duration
	completeAfterSend        bool
	settlement               *adventureSettlementCommit
	roomSettlement           *adventureRoomSettlementCommit
	followUpPeerPlayers      map[uint16]struct{}
	startFollowUpPeerPlayers map[uint16]struct{}
	afterResponse            func()
}

func (server *Server) handleAdventureNextMap(session *connectionSession, data []byte) (result adventureNextMapResult, err error) {
	result.startFollowUpResult = "qqt_second_followup"
	defer func() {
		if err != nil {
			result = adventureNextMapResult{}
			err = &qqt4MatchInputRejection{kind: qqt4NextMapInput, cause: err}
		}
	}()
	inspection, err := game.InspectLocalPacket(data)
	if err != nil {
		return result, err
	}
	event, err := game.ParseGameEventPayload(inspection.Payload)
	if err != nil {
		return result, err
	}
	if err = server.validateMatchInputMembership(session); err != nil {
		return result, err
	}
	if server.world != nil {
		var category roomstate.Category
		category, err = server.activeSessionMatchCategory(session)
		if err != nil {
			return result, err
		}
		if category != roomstate.CategoryAdventure {
			return result, fmt.Errorf("next-map requires an active adventure room")
		}
		currentBattle, battleErr := server.adventureBattle(session.CurrentGameID)
		if battleErr != nil {
			return result, battleErr
		}
		if session.CurrentStageGameID != currentBattle.WireStageGameID() {
			return result, fmt.Errorf("next-map cached stage differs from the server's published wire stage")
		}
	}
	nextRequest, err := server.openAuthenticatedNextMap(session, inspection, event)
	if err != nil {
		return result, err
	}
	currentMap, currentExists := server.mapCatalog.Map(session.CurrentMapID)
	nextMap, hasNext := server.mapCatalog.Next(session.CurrentMapID)
	validSequence := currentExists && (nextRequest.ContinueID == uint32(currentMap.SequenceID) || nextRequest.ContinueID == game.NoRemoteContinueFileIDWire)
	validTarget := adventureNextMapTargetMatches(nextRequest.NextMapID, session.CurrentMapID, nextMap.ID, hasNext)
	if err == nil && (!currentExists || nextRequest.PlayerID != session.Profile.PlayerID || !validSequence || !validTarget) {
		err = fmt.Errorf("invalid next-map request player=%d continue=%d next_map=%d current_map=%d", nextRequest.PlayerID, nextRequest.ContinueID, nextRequest.NextMapID, session.CurrentMapID)
	}
	var transition match.AdventureStageTransition
	var battle *match.AdventureBattle
	if err == nil {
		battle, err = server.adventureBattle(session.CurrentGameID)
		if err == nil {
			transition, err = battle.PrepareNextStage(nextRequest.PlayerID)
		}
		if err == nil {
			// A premature/invalid doorway is not a completed stage. Preserve
			// the ordinary completion gate before evaluating clear-time rules.
			battle.FreezeCompletedStageClock()
			err = server.enforceAdventureGuardTime(session, battle)
		}
	}
	if err != nil {
		return result, err
	}
	result.response, err = game.BuildLocalGameNextMapSuccessForRequest(data, nextRequest)
	if err != nil {
		return result, err
	}
	if !hasNext {
		battle.FreezeFinalDoorwayClock()
		// Reaching the final doorway is a cooperative team victory. A teammate
		// who died during this final stage is still part of the result and wins;
		// only players settled out during an earlier transition are absent from
		// the current battle.
		participants := adventureFinalStageParticipants(transition)
		results := make([]game.GameResultData, 0, len(participants))
		for _, participant := range participants {
			statistics, statisticsErr := battle.PlayerStatistics(participant.PlayerID)
			if statisticsErr != nil {
				return result, statisticsErr
			}
			results = append(results, game.GameResultData{
				PlayerID: participant.PlayerID, Result: game.GameResultWin,
				Fields: (game.AdventureResultStatistics{
					KillCount: statistics.KillCount, KillScore: statistics.KillScore,
					RescueCount: statistics.RescueCount, RescueScore: statistics.RescueScore,
					RewardCount: statistics.RewardCount, RewardScore: statistics.RewardScore,
				}).GameResultFields(),
			})
		}
		gameOver := game.GameOverData{Time: nextRequest.ClientTime, Results: results, GameMode: game.SettlementGameModeAdventure}
		applyAdventureOutcomeCourageMultiplier(&gameOver)
		if after, deferred := server.deferAdventureDamageCompletion(session, battle, gameOver); deferred {
			result.result = "qqt_adventure_final_doorway_damage_footer_pending"
			result.afterResponse = after
			return result, nil
		}
		members := server.liveRoomMatchSessionsWithLockedSession(session.RoomID, session.CurrentGameID, session)
		if len(members) == 0 {
			members = []*connectionSession{session}
		}
		server.applyAdventurePetCourageBonus(&gameOver, members, battle)
		result.followUp, err = game.BuildLocalGameOverNotifyFromEvent(data, session.RoomID, server.nextGameDataSequence(), server.adventureRewardDisplay(gameOver, battle))
		if err != nil {
			return result, err
		}
		result.result = "qqt_adventure_final_doorway_success"
		result.followUpResult = "qqt_adventure_game_over_all_survivors_win"
		result.completeAfterSend = true
		settlement, settlementErr := adventureSettlementForPlayer(gameOver, session.Profile.PlayerID)
		if settlementErr == nil {
			settlementErr = attachAdventureCollectedItems(battle, session.Profile.PlayerID, &settlement)
		}
		if settlementErr != nil {
			return result, settlementErr
		}
		result.settlement = &settlement
		result.roomSettlement = &adventureRoomSettlementCommit{GameOver: gameOver, Battle: battle}
		return result, nil
	}

	server.sendAdventureDamageSeal(session.RoomID, battle, true)
	// The native client snapshots the previous wire GameID while applying
	// NOTIFY_GAME_NEXTMAP and ignores peer 0x0FBD packages until the incoming
	// stage carries a different identity. Do not reuse the stable match ID.
	nextStageGameID := server.worldState().AllocateGameID()
	nextData, err := server.newAdventureGameData(session, nextStageGameID, nextMap, transition.ArbitratorPlayerID, transition.Survivors)
	if err != nil {
		return result, err
	}
	// A new stage receives a fresh full limit from the frozen battle rule.
	nextData.GameTime = uint32(battle.TimeLimit() / time.Second)
	result.followUp, err = game.BuildLocalGameNextMapNotifyForRequest(data, session.RoomID, server.nextGameDataSequence(), nextData, nextRequest)
	if err != nil {
		return result, err
	}
	nextRule, hasNextRule := server.adventureStageRuleForSession(session, nextMap.ID)
	if hasNextRule {
		result.startFollowUp, err = game.BuildLocalCreatePVENPCBossNotify(data, session.RoomID, server.nextGameDataSequence(), adventurePVEBossData(nextRule, nextData.ItemSeed))
		if err != nil {
			return result, err
		}
		result.startFollowUpResult = fmt.Sprintf("qqt_adventure_create_pve_npc_boss_map_%d_groups_%d", nextMap.ID, len(nextRule.NPCDropGroups))
		result.startFollowUpDelay = 50 * time.Millisecond
	}
	battle.FreezeCompletedStageClock()
	eliminationPlan, err := server.prepareAdventureStageEliminations(data, session.RoomID, session.CurrentGameID, nextRequest.ClientTime, transition.ArbitratorPlayerID, battle, transition.SettledOut)
	if err != nil {
		return result, err
	}
	server.sealNativePublishedStage(session.CurrentGameID, session.RoomID, battle.WireStageGameID(), "stage_advanced")
	if err = battle.AdvanceStageWithRule(nextMap.ID, nextData.ItemSeed, nextRule.ExpectedNPCDeaths, transition.ArbitratorPlayerID, transition.Survivors); err != nil {
		return result, err
	}
	if err = server.freezeAdventureGuard(session, battle, nextData); err != nil {
		return result, err
	}
	result.followUpResult = fmt.Sprintf("qqt_adventure_next_map_%d", nextMap.ID)
	result.followUpPeerPlayers = adventureParticipantIDs(transition.Survivors)
	result.startFollowUpPeerPlayers = result.followUpPeerPlayers
	server.projectRoomAdventureStageFromLockedSession(session, session.RoomID, session.CurrentGameID, nextStageGameID, nextMap.ID, result.followUpPeerPlayers)
	// The recorder binds NEXT_MAP to the published wire stage. Snapshotting
	// before publication pairs the new map/seed with the previous stage ID.
	server.advanceContest(session.CurrentGameID, nextMap.ID, nextData)
	server.freezeAdventureDamageStage(session, battle, nextRule)
	result.response = append(server.adventureDamagePrefixForGame(session, data, session.CurrentGameID), result.response...)
	result.response = append(server.blastWavePrefix(session.CurrentGameID, session, data), result.response...)
	result.response = append(server.matchPetsPrefix(session.CurrentGameID, data), result.response...)
	result.response = append(server.adventurePetEggPrefix(session.CurrentGameID, data), result.response...)
	result.difficulty = difficultyStage(session, nextData, battle)
	if prefix := result.difficulty.prefix(session, data); len(prefix) > 0 {
		result.response = append(prefix, result.response...)
	}
	result.teamSteps = server.prepareTeamStepStage(session, nextData, teamStepBossTypes(nextRule))
	if prefix := teamStepPrefix(result.teamSteps, session, data); len(prefix) > 0 {
		result.response = append(prefix, result.response...)
	}
	server.beginNativePreparedStage(server.prepareNativeDataStage(session.RoomID, session.CurrentGameID, nextData, nativeAdventureRoster(transition.Survivors)), result.response, result.followUp, result.startFollowUp)
	stage, deadline := battle.StageClock()
	timeout := adventureTimeoutSchedule{
		RoomID: session.RoomID, GameID: session.CurrentGameID, Battle: battle, Stage: stage, Deadline: deadline,
	}
	result.afterResponse = func() {
		server.scheduleAdventureTimeout(timeout)
		if len(eliminationPlan.players) != 0 {
			applyErr := runRoomActor(server, eliminationPlan.roomID, "adventure-stage-elimination", func() error {
				return server.applyAdventureStageEliminations(eliminationPlan)
			})
			if applyErr != nil {
				server.log(logEvent{
					Level: "error", Event: "adventure_stage_elimination_failed", ConnectionID: session.connectionID,
					AccountID: fmt.Sprint(session.UIN), RoomID: fmt.Sprint(eliminationPlan.roomID),
					Result: fmt.Sprintf("game_%d_players_%d", eliminationPlan.gameID, len(eliminationPlan.players)), ErrorContext: applyErr.Error(),
				})
			}
		}
	}
	return result, nil
}

func adventureFinalStageParticipants(transition match.AdventureStageTransition) []match.AdventureParticipant {
	participants := make([]match.AdventureParticipant, 0, len(transition.Survivors)+len(transition.SettledOut))
	participants = append(participants, transition.Survivors...)
	for _, settled := range transition.SettledOut {
		participants = append(participants, settled.Participant)
	}
	sort.Slice(participants, func(i, j int) bool { return participants[i].PlayerID < participants[j].PlayerID })
	return participants
}
