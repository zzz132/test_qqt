package probe

import (
	"fmt"
	"time"

	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
)

type adventureDeathDispatchResult struct {
	afterAccepted        func()
	response             []byte
	result               string
	followUp             []byte
	followUpResult       string
	startFollowUp        []byte
	startFollowUpResult  string
	startFollowUpDelay   time.Duration
	completeAfterSend    bool
	settlement           *adventureSettlementCommit
	roomSettlement       *adventureRoomSettlementCommit
	finalVictorySchedule *adventureFinalVictorySchedule
}

// validateAdventureDeathSession keeps lifecycle and NPC progress updates behind
// the same current-connection and account/room membership boundary as NEXT_MAP
// and GAME_OVER. This does not validate damage or change native arbitration.
func (server *Server) validateAdventureDeathSession(session *connectionSession) error {
	if err := server.validateMatchInputConnection(session); err != nil {
		return &qqt4MatchInputRejection{kind: qqt4AdventureDeathInput, cause: err}
	}
	if err := server.validateMatchInputMembership(session); err != nil {
		return &qqt4MatchInputRejection{kind: qqt4AdventureDeathInput, cause: err}
	}
	return nil
}

func (server *Server) handleAdventureDeath(session *connectionSession, data []byte) (adventureDeathDispatchResult, error) {
	var result adventureDeathDispatchResult
	if err := server.validateAdventureDeathSession(session); err != nil {
		return result, err
	}
	response, event, err := game.BuildLocalGameEventRelay(data)
	if err != nil {
		return result, err
	}
	result.response = response
	result.followUp, event, err = game.BuildLocalGameEventNotification(data, session.RoomID, server.nextGameDataSequence())
	if err != nil {
		return adventureDeathDispatchResult{}, err
	}
	death, err := game.ParsePlayerDeathEvent(event)
	if err != nil {
		return adventureDeathDispatchResult{}, err
	}
	battle, err := server.adventureBattle(session.CurrentGameID)
	if err != nil {
		return adventureDeathDispatchResult{}, err
	}

	// Adventure NPCs use the same NOTIFY_PLAYER_DIE schema with object IDs
	// outside the room roster. The body has no proven killer ID, so NPC courage
	// is awarded cooperatively to the stage participant set.
	if !battle.HasParticipant(death.PlayerID) {
		if battle.WasParticipant(death.PlayerID) {
			result.result = fmt.Sprintf("qqt_game_event_ack_settled_adventure_player_death_%d", death.PlayerID)
			result.followUp = nil
			return result, nil
		}
		return server.handleAdventureNPCDeath(session, data, death, battle, result)
	}
	return server.handleAdventurePlayerDeath(session, data, death, battle, result)
}

// handleAdventurePlayerKilled consumes the arbitrator-confirmed 0x0FA9
// result before a subsequent doorway can snapshot the victim as alive.
// Its caller has already parsed the event, authenticated the envelope and
// required the current match arbitrator. Requests to kill do not enter here.
// Native scene delivery remains on Type-2; only authoritative elimination
// and the existing terminal settlement are shared with 0x0FA7.
func (server *Server) handleAdventurePlayerKilled(session *connectionSession, data []byte, killed game.PlayerKilledEvent, result adventureDeathDispatchResult) (adventureDeathDispatchResult, error) {
	if err := server.validateAdventureDeathSession(session); err != nil {
		return adventureDeathDispatchResult{}, err
	}
	battle, err := server.adventureBattle(session.CurrentGameID)
	if err != nil {
		return adventureDeathDispatchResult{}, err
	}
	if !battle.HasParticipant(killed.DestinationPlayerID) {
		// Settled players may still have an in-flight reliable audit. Native
		// NPC targets retain their existing 0x0FA7 progress accounting.
		return result, nil
	}
	death := game.PlayerDeathEvent{
		PlayerID: killed.DestinationPlayerID, ClientTime: killed.ClientTime,
		PosX: killed.PosX, PosY: killed.PosY, ItemCount: byte(len(killed.Items)), Items: killed.Items,
	}
	return server.handleAdventurePlayerDeath(session, data, death, battle, result)
}

func (server *Server) handleAdventureNPCDeath(session *connectionSession, data []byte, death game.PlayerDeathEvent, battle *match.AdventureBattle, result adventureDeathDispatchResult) (adventureDeathDispatchResult, error) {
	if run := server.contest(session.CurrentGameID); run != nil && run.kind == "damage" {
		return result, fmt.Errorf("伤害挑战BOSS不会死亡")
	}
	freshDeath, finishDeath := server.reserveContestNPCDeath(session, battle, data, death)
	if !freshDeath {
		result.result = "qqt_contest_npc_death_duplicate_not_counted"
		result.followUp = nil
		return result, nil
	}
	result.result = fmt.Sprintf("qqt_game_event_ack_npc_death_%d", death.PlayerID)
	result.followUpResult = fmt.Sprintf("qqt_game_event_notify_npc_death_%d", death.PlayerID)
	// Local mod: NPC deaths advance stage progress and the settlement kill
	// counter even for entity types that have no combat rule; those award
	// zero courage instead of rejecting the whole death report, which keeps
	// the doorway/next-map kill-count checks working. Known NPC types award
	// their real combat-profile courage so settlements reflect actual play.
	courage := uint32(0)
	if stage, exists := server.adventureStageRuleForSession(session, session.CurrentMapID); exists {
		if group, exists := stage.NPCDropGroup(death.PlayerID); exists {
			courage = group.Courage()
		}
	}
	progress, err := battle.RecordNPCDeathFromSource(courage, session.Profile.PlayerID, session.UIN)
	finishDeath(err == nil && progress.Recorded)
	if err != nil {
		return adventureDeathDispatchResult{}, err
	}
	if progress.Recorded {
		server.contestJournal(session.CurrentGameID, "npc_death", death)
		result.afterAccepted = server.prepareTeamStepBossDeath(session, death)
	}
	if progress.Credited {
		result.result = fmt.Sprintf("%s_credited_player_%d_courage_%d", result.result, progress.CreditedPlayerID, courage)
	} else if progress.Recorded {
		result.result = fmt.Sprintf("%s_shared_courage_%d", result.result, courage)
	}
	if !progress.NewlyCompleted {
		return result, nil
	}
	if binding, ok := battle.RequestAdventureDamageSeal(true); ok {
		roomID := session.RoomID
		result.afterAccepted = appendPostResponse(result.afterAccepted, func() {
			server.sendAdventureDamageSealBinding(roomID, battle, binding)
		})
	}
	if err := server.enforceAdventureGuardTime(session, battle); err != nil {
		return adventureDeathDispatchResult{}, err
	}
	if _, hasNextMap := server.mapCatalog.Next(session.CurrentMapID); hasNextMap {
		result.result = fmt.Sprintf("%s_stage_cleared_%d_of_%d_waiting_for_doorway", result.result, progress.DeathOrdinal, progress.ExpectedDeaths)
		return result, nil
	}
	pending, err := battle.BeginFinalStageVictory()
	if err != nil {
		return adventureDeathDispatchResult{}, err
	}
	if pending.NewlyConcluded {
		result.result = fmt.Sprintf("%s_final_stage_cleared_%d_of_%d_normal_completion_%s", result.result, progress.DeathOrdinal, progress.ExpectedDeaths, adventureFinalConclusionDelay)
		result.finalVictorySchedule = &adventureFinalVictorySchedule{
			gameID: session.CurrentGameID, roomID: session.RoomID,
			clientTime: death.ClientTime, battle: battle,
			x: death.PosX, y: death.PosY, deathItems: death.Items,
		}
	}
	return result, nil
}

func (server *Server) handleAdventurePlayerDeath(session *connectionSession, data []byte, death game.PlayerDeathEvent, battle *match.AdventureBattle, result adventureDeathDispatchResult) (adventureDeathDispatchResult, error) {
	wasAlive := false
	for _, player := range battle.ReplaySnapshot().Players {
		if player.Participant.PlayerID == death.PlayerID {
			wasAlive = player.Alive
			break
		}
	}
	result.result = fmt.Sprintf("qqt_game_event_ack_player_death_%d", death.PlayerID)
	result.followUpResult = fmt.Sprintf("qqt_game_event_notify_player_death_%d", death.PlayerID)
	resolution, err := battle.RecordDeath(death.PlayerID)
	if err != nil {
		return adventureDeathDispatchResult{}, err
	}
	if wasAlive {
		server.contestJournal(session.CurrentGameID, "player_death", death)
	}
	if resolution.FinalVictoryPending && resolution.AllPlayersDead {
		return server.finalizeAdventurePendingVictory(session, data, death.ClientTime, battle, result)
	}
	if !resolution.NewlyConcluded {
		return result, nil
	}

	results := make([]game.GameResultData, 0, len(resolution.Participants))
	for _, participant := range resolution.Participants {
		statistics, statisticsErr := battle.PlayerStatistics(participant.PlayerID)
		if statisticsErr != nil {
			return adventureDeathDispatchResult{}, statisticsErr
		}
		results = append(results, game.GameResultData{
			PlayerID: participant.PlayerID,
			Result:   game.GameResultLoss,
			Fields: (game.AdventureResultStatistics{
				KillCount: statistics.KillCount, KillScore: statistics.KillScore,
				RescueCount: statistics.RescueCount, RescueScore: statistics.RescueScore,
				RewardCount: statistics.RewardCount, RewardScore: statistics.RewardScore,
			}).GameResultFields(),
		})
	}
	gameOver := game.GameOverData{Time: death.ClientTime, Results: results, GameMode: game.SettlementGameModeAdventure}
	applyAdventureOutcomeCourageMultiplier(&gameOver)
	if after, deferred := server.deferAdventureDamageCompletion(session, battle, gameOver); deferred {
		result.afterAccepted = appendPostResponse(result.afterAccepted, after)
		result.result += "_damage_footer_pending"
		return result, nil
	}
	// 本函数在房间 actor 持锁下运行，结算前不能再取会话锁。
	members := server.liveRoomRoutingSessions(session.RoomID)
	if len(members) == 0 {
		members = []*connectionSession{session}
	}
	server.applyAdventurePetCourageBonus(&gameOver, members, battle)
	// Both confirmed native death schemas reach this shared terminal path.
	result.startFollowUp, err = game.BuildLocalGameOverNotifyFromEvent(data, session.RoomID, server.nextGameDataSequence(), server.adventureRewardDisplay(gameOver, battle))
	if err != nil {
		return adventureDeathDispatchResult{}, err
	}
	result.startFollowUpResult = "qqt_adventure_game_over_all_players_eliminated"
	result.startFollowUpDelay = 750 * time.Millisecond
	result.completeAfterSend = true
	return attachAdventureDeathSettlement(session, battle, gameOver, result)
}

func (server *Server) finalizeAdventurePendingVictory(session *connectionSession, data []byte, clientTime uint32, battle *match.AdventureBattle, result adventureDeathDispatchResult) (adventureDeathDispatchResult, error) {
	finalResolution, err := battle.FinalizePendingVictory()
	if err != nil || !finalResolution.NewlyConcluded {
		return result, err
	}
	gameOver, err := adventureFinalGameOverData(battle, finalResolution, clientTime)
	if err != nil {
		return adventureDeathDispatchResult{}, err
	}
	if after, deferred := server.deferAdventureDamageCompletion(session, battle, gameOver); deferred {
		result.afterAccepted = appendPostResponse(result.afterAccepted, after)
		result.result += "_damage_footer_pending"
		return result, nil
	}
	// 拾取宽限期内的全员阵亡同样在房间 actor 持锁下结算。
	members := server.liveRoomRoutingSessions(session.RoomID)
	if len(members) == 0 {
		members = []*connectionSession{session}
	}
	server.applyAdventurePetCourageBonus(&gameOver, members, battle)
	result.startFollowUp, err = game.BuildLocalGameOverNotifyFromEvent(data, session.RoomID, server.nextGameDataSequence(), server.adventureRewardDisplay(gameOver, battle))
	if err != nil {
		return adventureDeathDispatchResult{}, err
	}
	result.result += "_final_victory_all_players_dead"
	result.startFollowUpResult = "qqt_adventure_game_over_final_victory_all_players_dead"
	result.startFollowUpDelay = 50 * time.Millisecond
	result.completeAfterSend = true
	return attachAdventureDeathSettlement(session, battle, gameOver, result)
}

func attachAdventureDeathSettlement(session *connectionSession, battle *match.AdventureBattle, gameOver game.GameOverData, result adventureDeathDispatchResult) (adventureDeathDispatchResult, error) {
	settlement, err := adventureSettlementForPlayer(gameOver, session.Profile.PlayerID)
	if err != nil {
		return adventureDeathDispatchResult{}, err
	}
	if err = attachAdventureCollectedItems(battle, session.Profile.PlayerID, &settlement); err != nil {
		return adventureDeathDispatchResult{}, err
	}
	result.settlement = &settlement
	result.roomSettlement = &adventureRoomSettlementCommit{GameOver: gameOver, Battle: battle}
	return result, nil
}
