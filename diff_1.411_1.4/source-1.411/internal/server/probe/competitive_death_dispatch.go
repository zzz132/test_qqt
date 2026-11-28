package probe

import (
	"fmt"
	"time"

	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
)

const (
	competitiveNativeConclusionDelay = 750 * time.Millisecond
	// Keep the native Boss victory countdown. A validated client GAME_OVER
	// settles immediately; this bounded fallback never adds another loot window.
	competitiveBossVictoryConclusionDelay = 10 * time.Second
)

type competitiveDeathDispatchResult struct {
	afterAccepted       func()
	response            []byte
	result              string
	followUp            []byte
	followUpResult      string
	startFollowUp       []byte
	startFollowUpResult string
	startFollowUpDelay  time.Duration
	completeAfterSend   bool
	roomSettlement      *competitiveRoomSettlementCommit
}

func (server *Server) handleCompetitiveDeath(session *connectionSession, data []byte) (competitiveDeathDispatchResult, error) {
	var result competitiveDeathDispatchResult
	response, event, err := game.BuildLocalGameEventRelay(data)
	if err != nil {
		return result, err
	}
	result.response = response
	death, err := game.ParsePlayerDeathEvent(event)
	if err != nil {
		return competitiveDeathDispatchResult{}, err
	}
	battle, err := server.competitiveBattle(session.CurrentGameID)
	if err != nil {
		return competitiveDeathDispatchResult{}, err
	}
	freshRelay := battle.RecordNativeRelay(event.Schema, event.Body)
	if battle.UsesTankBaseObjective() && !freshRelay {
		// The authenticated fast copy already applied this lifecycle event.
		// A late reliable duplicate must not kill an avatar after it respawned.
		result.result = fmt.Sprintf("qqt_game_event_ack_tank_duplicate_death_%d", death.PlayerID)
		return result, nil
	}
	if battle.UsesTimedPlayerAudit() && battle.HasParticipant(death.PlayerID) {
		_, applied, auditErr := battle.RecordTimedPlayerDeath(death.PlayerID, event.Body)
		if auditErr != nil {
			return competitiveDeathDispatchResult{}, auditErr
		}
		result.result = fmt.Sprintf("qqt_game_event_ack_competitive_player_death_%d", death.PlayerID)
		if !applied {
			result.result = fmt.Sprintf("qqt_game_event_ack_timed_duplicate_death_%d", death.PlayerID)
		}
		return result, nil
	}
	var resolution match.CompetitiveResolution
	bossVictory := false
	acceptedBossDeath := false
	var jiePrinceLoot []game.GameItem
	if battle.HasParticipant(death.PlayerID) {
		if battle.UsesNativeDurability() {
			if !server.config.EnableGameplayCompatibilityMode && !battle.AuthorizesNativeDurabilityDeathReporter(session.Profile.PlayerID, death.PlayerID) {
				return competitiveDeathDispatchResult{}, fmt.Errorf("native-durability death source player %d cannot report player %d", session.Profile.PlayerID, death.PlayerID)
			}
			var authoritative bool
			resolution, authoritative, err = battle.RecordNativeDurabilityDeath(death.PlayerID, death.ClientTime, death.PosX, death.PosY)
			if err != nil {
				return competitiveDeathDispatchResult{}, err
			}
			result.result = fmt.Sprintf("qqt_game_event_ack_native_durability_death_%d_authoritative_%t", death.PlayerID, authoritative)
			if !authoritative {
				return result, nil
			}
		} else {
			itemIDs := make([]uint32, 0, len(death.Items))
			for _, item := range death.Items {
				itemIDs = append(itemIDs, item.ItemID)
			}
			if err = battle.RecordTreasureScatter(death.PlayerID, itemIDs); err != nil {
				return competitiveDeathDispatchResult{}, err
			}
			var graceDeath, allDead bool
			graceDeath, allDead, err = battle.RecordBossVictoryGraceDeath(death.PlayerID)
			if err != nil {
				return competitiveDeathDispatchResult{}, err
			}
			if graceDeath {
				result.result = fmt.Sprintf("qqt_game_event_ack_competitive_boss_victory_grace_death_%d_all_dead_%t", death.PlayerID, allDead)
				return result, nil
			}
			resolution, err = battle.RecordDeath(death.PlayerID)
			result.result = fmt.Sprintf("qqt_game_event_ack_competitive_player_death_%d", death.PlayerID)
			result.followUpResult = fmt.Sprintf("qqt_game_event_notify_competitive_player_death_%d", death.PlayerID)
		}
	} else if battle.HasBossEntity(death.PlayerID) {
		if !battle.IsArbitrator(session.Profile.PlayerID) {
			return competitiveDeathDispatchResult{}, fmt.Errorf("Boss death source player %d is not the match arbitrator", session.Profile.PlayerID)
		}
		itemIDs := make([]uint32, 0, len(death.Items))
		for _, item := range death.Items {
			itemIDs = append(itemIDs, item.ItemID)
		}
		if battle.BossID() == match.GoldenPrinceID {
			arena, cellErr := server.goldenPrinceMapData(battle.MapID())
			if cellErr != nil {
				return competitiveDeathDispatchResult{}, cellErr
			}
			ordered := shuffledCompetitiveCells(arena.AirborneCells, session.CurrentGameID^death.ClientTime)
			drops := make([]game.GameItem, 0, len(ordered))
			for _, cell := range ordered {
				drops = append(drops, game.GameItem{Row: cell.Row, Col: cell.Col})
			}
			resolution, jiePrinceLoot, err = battle.RecordGoldenPrinceVictory(session.Profile.PlayerID, death.PlayerID, death.ClientTime, drops)
		} else if battle.BossID() == "jie_prince" {
			arena, cellErr := server.jiePrinceMapData(battle.MapID())
			if cellErr != nil {
				return competitiveDeathDispatchResult{}, cellErr
			}
			ordered := shuffledCompetitiveCells(arena.AirborneCells, session.CurrentGameID^death.ClientTime)
			drops := make([]game.GameItem, 0, len(ordered))
			for _, cell := range ordered {
				drops = append(drops, game.GameItem{Row: cell.Row, Col: cell.Col})
			}
			resolution, jiePrinceLoot, err = battle.RecordJiePrinceVictory(session.Profile.PlayerID, death.PlayerID, death.ClientTime, drops)
		} else {
			resolution, err = battle.RecordCompetitiveBossDeathEvent(death.PlayerID, death.ClientTime, itemIDs)
		}
		bossVictory = resolution.NewlyConcluded
		acceptedBossDeath = err == nil
		result.result = fmt.Sprintf("qqt_game_event_ack_competitive_boss_death_%d", death.PlayerID)
		result.followUpResult = fmt.Sprintf("qqt_game_event_notify_competitive_boss_death_%d", death.PlayerID)
	} else if battle.HasNativeNPCEntity(death.PlayerID) {
		if !server.config.EnableGameplayCompatibilityMode && !battle.IsArbitrator(session.Profile.PlayerID) {
			return competitiveDeathDispatchResult{}, fmt.Errorf("native NPC death source player %d is not the match arbitrator", session.Profile.PlayerID)
		}
		var fresh bool
		fresh, err = battle.RecordNativeNPCDeath(death.PlayerID)
		result.result = fmt.Sprintf("qqt_game_event_ack_native_npc_death_%d_fresh_%t", death.PlayerID, fresh)
	} else {
		return competitiveDeathDispatchResult{}, fmt.Errorf("competitive death object %d is neither a room participant nor registered native entity", death.PlayerID)
	}
	if err != nil {
		return competitiveDeathDispatchResult{}, err
	}
	if acceptedBossDeath {
		result.afterAccepted = server.prepareTeamStepBossDeath(session, death)
		if bossVictory {
			previous := result.afterAccepted
			roomID, gameID := session.RoomID, session.CurrentGameID
			result.afterAccepted = func() {
				if previous != nil {
					previous()
				}
				if len(jiePrinceLoot) != 0 {
					notice := game.NPCUseSkillEvent{ObjectID: death.PlayerID, Time: death.ClientTime, SkillID: game.JiePrinceVictoryLoot}
					if battle.BossID() == match.GoldenPrinceID {
						notice.SkillID = game.GoldenPrinceVictory
					}
					for _, item := range jiePrinceLoot {
						notice.Items = append(notice.Items, game.NPCSkillItem{SceneID: item.ItemID, Row: item.Row, Col: item.Col})
					}
					if notice.SkillID == game.JiePrinceVictoryLoot {
						notice.SkillID = game.JiePrinceRewardBase
						notice.Items = battle.OfferJiePrinceRewards(0, death.ClientTime, notice.Items)
						if len(notice.Items) != 0 {
							server.sendJiePrinceNotice(roomID, gameID, notice)
						}
					} else {
						server.sendJiePrinceNotice(roomID, gameID, notice)
						server.sendPrinceEquipmentCandidates(roomID, gameID, death.ClientTime, battle, jiePrinceLoot)
					}
				}
				server.runAfter(100*time.Millisecond, func() {
					server.dropBossActivity(roomID, gameID, death)
				})
			}
		}
	}
	// 0x0FA7 is already present in QQTPPP's native Type-2 multicast. The
	// reliable copy is consumed for authoritative durability/death accounting;
	// another TCP peer notification would apply the same death scene twice.
	if !resolution.NewlyConcluded {
		return result, nil
	}
	gameOver := competitiveGameOverData(death.ClientTime, resolution)
	displayGameOver := server.competitiveDisplay(gameOver, battle, session.RoomID)
	result.startFollowUp, err = game.BuildLocalGameOverNotifyFromDeath(data, session.RoomID, server.nextGameDataSequence(), displayGameOver)
	if err != nil {
		return competitiveDeathDispatchResult{}, err
	}
	result.startFollowUpResult = fmt.Sprintf("qqt_competitive_game_over_winner_team_%d", resolution.WinnerTeamID)
	result.startFollowUpDelay = competitiveNativeConclusionDelay
	if bossVictory {
		result.startFollowUpDelay = competitiveBossVictoryConclusionDelay
	}
	result.completeAfterSend = true
	result.roomSettlement = &competitiveRoomSettlementCommit{GameOver: gameOver, Battle: battle, BossVictory: bossVictory}
	return result, nil
}

func competitiveGameOverData(clientTime uint32, resolution match.CompetitiveResolution) game.GameOverData {
	results := make([]game.GameResultData, 0, len(resolution.Results))
	for _, player := range resolution.Results {
		outcome := game.GameResultLoss
		if player.Draw {
			outcome = game.GameResultDraw
		} else if player.Won {
			outcome = game.GameResultWin
		}
		results = append(results, game.GameResultData{
			PlayerID: player.Participant.PlayerID, Result: outcome,
		})
		applyCompetitivePlayerStatistics(&results[len(results)-1], match.CompetitivePlayerStatistics{
			KillCount: player.KillCount, RescueCount: player.RescueCount,
		})
	}
	data := game.GameOverData{Time: clientTime, Results: results, GameMode: game.SettlementGameModeCompetitive}
	addCompetitiveOutcomeBasePoints(&data)
	return data
}

func (server *Server) competitiveKillConclusion(session *connectionSession, trigger []byte, clientTime uint32, battle *match.CompetitiveBattle, resolution match.CompetitiveResolution) ([]byte, string, *competitiveRoomSettlementCommit, error) {
	if !resolution.NewlyConcluded {
		return nil, "", nil, nil
	}
	gameOver := competitiveGameOverData(clientTime, resolution)
	displayGameOver := server.competitiveDisplay(gameOver, battle, session.RoomID)
	packet, err := game.BuildLocalGameOverNotifyFromEvent(trigger, session.RoomID, server.nextGameDataSequence(), displayGameOver)
	if err != nil {
		return nil, "", nil, err
	}
	return packet, fmt.Sprintf("qqt_competitive_game_over_winner_team_%d", resolution.WinnerTeamID), &competitiveRoomSettlementCommit{
		GameOver: gameOver,
		Battle:   battle,
	}, nil
}

type competitiveDepartureTransition struct {
	ArbitratorPlayerID  uint16
	Battle              *match.CompetitiveBattle
	GameOver            *game.GameOverData
	DepartingSettlement *competitiveSettlementCommit
	rewardSession       *connectionSession
}

// handleCompetitiveDeparture updates only the battle model.  Room removal
// and NOTIFY_LEAVE_ROOM are projected by the caller before any departure-
// caused GAME_OVER or personal loss settlement is emitted.
func (server *Server) handleCompetitiveDeparture(session *connectionSession, connectionID string) competitiveDepartureTransition {
	if session != nil && server.completionOwnsParticipant(session.CurrentGameID, session.Profile.PlayerID) {
		return competitiveDepartureTransition{}
	}
	if session != nil && server.playerService != nil {
		server.playerService.CancelPetRound(session.UIN)
	}
	if session == nil || session.CurrentGameID == 0 || session.Profile.PlayerID == 0 {
		return competitiveDepartureTransition{}
	}
	battle, err := server.competitiveBattle(session.CurrentGameID)
	if err != nil {
		return competitiveDepartureTransition{}
	}
	transition := competitiveDepartureTransition{rewardSession: server.freezeCompetitiveDeparture(session, battle, connectionID)}
	// A GAME_OVER producer marks the battle concluded before its ordered TCP
	// sequence is delivered. A player leaving during that gap keeps the chosen
	// outcome and receives an individual settlement because room-wide delivery
	// will no longer include the departed session. In particular, Boss victory
	// remains a win throughout its ten-second presentation grace.
	if resolution, concluded := battle.ConcludedResolution(); concluded {
		if _, _, graceErr := battle.RecordBossVictoryGraceDeparture(session.Profile.PlayerID); graceErr != nil {
			server.log(logEvent{Level: "warn", Event: "competitive_boss_victory_grace_departure_rejected", ConnectionID: connectionID, ErrorContext: graceErr.Error()})
		}
		if current, stillConcluded := battle.ConcludedResolution(); stillConcluded {
			resolution = current
		}
		gameOver := competitiveGameOverData(battle.ElapsedMilliseconds(), resolution)
		settlement, settlementErr := competitiveSettlementForPlayer(gameOver, session.Profile.PlayerID)
		if settlementErr != nil {
			server.log(logEvent{Level: "error", Event: "competitive_concluded_departure_result_failed", ConnectionID: connectionID, ErrorContext: settlementErr.Error()})
			return competitiveDepartureTransition{}
		}
		if reward, ok := battle.SceneRewards()[session.Profile.PlayerID]; ok {
			settlement.SceneExperience = reward.Experience
			settlement.MoneyReward = reward.Money
		}
		server.applyCompetitiveEconomyRules(&settlement, battle)
		settlement.CollectedItems = battle.CollectedBossItemsForSettlement()[session.Profile.PlayerID]
		stampPatternAward(&settlement, battle)
		transition.DepartingSettlement = &settlement
		return transition
	}
	resolution, err := battle.RecordDeparture(session.Profile.PlayerID)
	if err != nil {
		server.log(logEvent{Level: "warn", Event: "competitive_departure_rejected", ConnectionID: connectionID, ErrorContext: err.Error()})
		return competitiveDepartureTransition{}
	}
	if runtime := server.competitiveAIRuntimeForGame(session.CurrentGameID); runtime != nil {
		server.recordCompetitiveAIHumanDepartureOnRoomActor(runtime, session.Profile.PlayerID)
	}
	transition.ArbitratorPlayerID = resolution.ArbitratorPlayerID
	if !resolution.NewlyConcluded {
		settlement := competitiveSettlementCommit{ForfeitRewards: true, Result: game.GameResultLoss, Points: competitiveLossBasePoints, CollectedItems: battle.CollectedBossItemsForSettlement()[session.Profile.PlayerID]}
		// Preserve accepted inventory pickups, but an active departure forfeits
		// the round's XP and currency even when it lasted longer than 30 seconds.
		if reward, ok := battle.SceneRewards()[session.Profile.PlayerID]; ok {
			settlement.SceneExperience = reward.Experience
			settlement.MoneyReward = reward.Money
		}
		server.applyCompetitiveEconomyRules(&settlement, battle)
		stampPatternAward(&settlement, battle)
		transition.DepartingSettlement = &settlement
		return transition
	}
	gameOver := competitiveGameOverData(battle.ElapsedMilliseconds(), resolution)
	settlement, err := competitiveSettlementForPlayer(gameOver, session.Profile.PlayerID)
	if err != nil {
		server.log(logEvent{Level: "error", Event: "competitive_departure_result_failed", ConnectionID: connectionID, ErrorContext: err.Error()})
		return transition
	}
	if reward, ok := battle.SceneRewards()[session.Profile.PlayerID]; ok {
		settlement.SceneExperience = reward.Experience
		settlement.MoneyReward = reward.Money
	}
	server.applyCompetitiveEconomyRules(&settlement, battle)
	// This player's departure caused the conclusion; it was not a completed
	// victory when they left. Never inherit the surviving team's rewards.
	settlement.ForfeitRewards = true
	settlement.CollectedItems = battle.CollectedBossItemsForSettlement()[session.Profile.PlayerID]
	stampPatternAward(&settlement, battle)
	transition.Battle = battle
	transition.GameOver = &gameOver
	transition.DepartingSettlement = &settlement
	return transition
}

func (server *Server) finishCompetitiveDeparture(session *connectionSession, connectionID string, roomID uint16, gameID uint32, transition competitiveDepartureTransition) {
	if session == nil {
		return
	}
	if transition.DepartingSettlement != nil {
		frozen := transition.rewardSession
		settlement := *transition.DepartingSettlement
		settlement.CodexAt = server.competitiveCodexSettlementTime(frozen, settlement.CodexAt)
		commit := func() error {
			return server.commitCompetitiveSettlement(frozen, settlement, connectionID)
		}
		if session.departureWork != nil && (transition.Battle == nil || transition.GameOver == nil) {
			server.queueDepartureReward(session.departureWork, frozen, commit)
		} else if err := commit(); err != nil {
			server.log(logEvent{Level: "error", Event: "competitive_departure_settlement_failed", ConnectionID: connectionID, ErrorContext: err.Error()})
		} else {
			session.replaceProfile(frozen.Profile)
		}
	}
	if transition.Battle == nil || transition.GameOver == nil {
		return
	}

	members := server.liveRoomMatchSessions(roomID, gameID)
	if len(members) == 0 {
		server.removeCompetitiveBattle(gameID)
		return
	}
	if err := server.completeRoomResultOnRoomActor(roomID, gameID, &competitiveRoomSettlementCommit{GameOver: *transition.GameOver, Battle: transition.Battle, RoomID: roomID}, nil, "qqt_competitive_game_over_departure_peer", true); err != nil {
		server.log(logEvent{Level: "error", Event: "competitive_departure_completion_failed", ConnectionID: connectionID, ErrorContext: err.Error()})
	}
}
