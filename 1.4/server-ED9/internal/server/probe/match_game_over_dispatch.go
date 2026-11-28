package probe

import (
	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

// matchGameOverDispatchResult is the application outcome of a legacy
// NOTIFY_GAME_OVER event. Packet delivery remains in tcp_sequence.go; this
// type only describes what must be sent and committed after validation.
type matchGameOverDispatchResult struct {
	response                     []byte
	result                       string
	followUp                     []byte
	followUpResult               string
	completeAdventureAfterSend   bool
	completeCompetitiveAfterSend bool
	adventureSettlement          *adventureSettlementCommit
	adventureRoomSettlement      *adventureRoomSettlementCommit
	competitiveRoomSettlement    *competitiveRoomSettlementCommit
	handledWithoutResponse       bool
	afterResponse                func()
}

func (server *Server) handleMatchGameOver(session *connectionSession, data []byte, event game.GameEvent) (output matchGameOverDispatchResult, err error) {
	defer func() {
		if err != nil {
			output = matchGameOverDispatchResult{}
			err = &qqt4MatchInputRejection{kind: qqt4GameOverInput, cause: err}
		}
	}()
	if err := server.validateGameOverInput(session, data, event); err != nil {
		return output, err
	}
	gameOver, err := game.ParseGameOverData(event.Body)
	if err != nil {
		return output, err
	}
	if session.CurrentGameID == 0 {
		// The client can emit its own 0x0FBB after consuming the death
		// fan-out while the server's authoritative fallback is already in
		// flight. The completed game has no remaining recipients.
		output.result = "qqt_game_event_late_client_game_over_ignored"
		output.handledWithoutResponse = true
		return output, nil
	}
	if err = server.validateMatchInputMembership(session); err != nil {
		return output, err
	}

	rewritten := false
	category, err := server.activeSessionMatchCategory(session)
	if err != nil {
		return output, err
	}
	if category == roomstate.CategoryCompetitive {
		battle, battleErr := server.competitiveBattle(session.CurrentGameID)
		if battleErr != nil {
			return output, battleErr
		}
		if err = validateCompetitiveGameOverParticipant(session, battle); err != nil {
			return output, err
		}
		if err = server.validateCompetitiveGameOverSource(session, battle); err != nil {
			return output, err
		}
		// A native Boss timeout may upload an all-loss table just before the
		// server timer fires. Leave deadline settlement to the server clock;
		// otherwise that early upload can commit a loss ahead of the draw.
		deadline := uint32(game.DefaultCompetitiveGameTimeMS)
		if server.mapCatalog != nil {
			if selected, ok := server.mapCatalog.CompetitiveMap(session.CurrentMapID); ok {
				if duration := selected.RoundDurationMS(battle.Objective() == match.CompetitiveObjectiveBoss); duration != 0 {
					deadline = duration
				}
			}
		}
		if battle.IsCooperative() && !battle.IsConcluded() && deadline != 0 && gameOver.Time >= deadline {
			output.result = "qqt_boss_client_timeout_deferred_to_server_clock"
			output.handledWithoutResponse = true
			return output, nil
		}
		if err = validateCompetitiveGameOver(gameOver, battle); err != nil {
			return output, err
		}
		// A validated normal GAME_OVER closes pickups now. Preserve the
		// server-decided outcome and all rewards recorded before this boundary.
		if _, collecting := battle.BossVictoryGraceSignal(); collecting {
			battle.CompleteBossVictoryGrace()
		}
		resolution, concluded := battle.ConcludedResolution()
		if concluded {
			// A server terminal result is authoritative for every rule, including
			// native rules that otherwise use the arbitrator's result table.
			// The builder applies statistics and outcome base points once.
			gameOver = competitiveGameOverData(battle.ElapsedMilliseconds(), resolution)
		} else if !battle.RequiresArbitratorConclusion() || battle.Objective() == match.CompetitiveObjectiveWrestle {
			// Ordinary elimination and timed wrestle scoring belong to the server.
			// Wrestle must wait for the server deadline and its first-kill tie
			// breaker even if the native arbitrator uploads an earlier result.
			// A participant may upload the native result before the reliable death
			// report arrives, but that upload cannot create a terminal state or
			// replace an outcome already chosen by death/departure/timeout.
			output.response, _, err = game.BuildLocalGameEventRelay(data)
			if err != nil {
				return output, err
			}
			output.result = "qqt_competitive_client_game_over_deferred_to_server"
			return output, nil
		} else {
			changed, normalizeErr := normalizeCompetitiveTeamOutcome(&gameOver, battle)
			if normalizeErr != nil {
				return output, normalizeErr
			}
			rewritten = changed
			rewritten = normalizeCompetitiveNoWinnerDraw(&gameOver, battle) || rewritten
			if err = applyCompetitiveBattleStatistics(&gameOver, battle); err != nil {
				return output, err
			}
			addCompetitiveOutcomeBasePoints(&gameOver)
		}
		rewritten = true
		output.competitiveRoomSettlement = &competitiveRoomSettlementCommit{GameOver: gameOver, Battle: battle}
		output.completeCompetitiveAfterSend = true
	} else {
		// Captured legacy clients can construct GAME_OVER with the default
		// mode byte 0 even in a confirmed adventure match. The active
		// server-side category is authoritative.
		gameOver.GameMode = game.SettlementGameModeAdventure
		rewritten = true
		battle, battleErr := server.adventureBattle(session.CurrentGameID)
		if battleErr != nil {
			return output, battleErr
		}
		// Only an already-authorized final-stage win can be finalized by the
		// current arbitrator's normal GAME_OVER. The uploaded table cannot win
		// an uncleared stage or reopen pickups during settlement retries.
		if battle.IsArbitrator(session.Profile.PlayerID) && battle.ReplaySnapshot().FinalVictoryPending {
			// The same window still serves other final drops after route coins
			// move into the wallet. An early GAME_OVER must not discard them.
			if p, ok := battle.MoneyPolicy(); ok && p.N > 0 && battle.FinalLootWindowOpen(adventureFinalConclusionDelay) {
				output.result = "qqt_adventure_client_game_over_waiting_for_final_loot"
				output.handledWithoutResponse = true
				return output, nil
			}
			if _, err = battle.FinalizePendingVictory(); err != nil {
				return output, err
			}
		}
		final, ended := battle.AuthoritativeFinalResults()
		if !ended {
			output.result = "qqt_adventure_client_game_over_deferred_to_server"
			output.handledWithoutResponse = true
			return output, nil
		}
		// Uploaded scores/time/outcomes cannot choose a reward or evade a
		// short-game charge. Rebuild the result from server-owned statistics.
		gameOver, err = adventureFinalGameOverData(battle, match.AdventureFinalResolution{Players: final}, gameOver.Time)
		if err != nil {
			return output, err
		}
		if after, deferred := server.deferAdventureDamageCompletion(session, battle, gameOver); deferred {
			output.response, _, err = game.BuildLocalGameEventRelay(data)
			output.result = "qqt_adventure_client_game_over_damage_footer_pending"
			output.afterResponse = after
			return output, err
		}
		members := server.liveRoomMatchSessionsWithLockedSession(session.RoomID, session.CurrentGameID, session)
		if len(members) == 0 {
			members = []*connectionSession{session}
		}
		server.applyAdventurePetCourageBonus(&gameOver, members, battle)
		rewritten = true
		settlement, settlementErr := adventureSettlementForPlayer(gameOver, session.Profile.PlayerID)
		if settlementErr != nil {
			return output, settlementErr
		}
		if err = attachAdventureCollectedItems(battle, session.Profile.PlayerID, &settlement); err != nil {
			return output, err
		}
		output.adventureSettlement = &settlement
		output.adventureRoomSettlement = &adventureRoomSettlementCommit{GameOver: gameOver, Battle: battle}
	}

	displayGameOver := gameOver
	if output.competitiveRoomSettlement != nil {
		displayGameOver = server.competitiveDisplay(gameOver, output.competitiveRoomSettlement.Battle, session.RoomID)
	} else if output.adventureRoomSettlement != nil {
		displayGameOver = server.adventureRewardDisplay(gameOver, output.adventureRoomSettlement.Battle)
	}
	if rewritten {
		output.response, event, err = game.BuildLocalGameOverRelay(data, displayGameOver)
	} else {
		output.response, event, err = game.BuildLocalGameEventRelay(data)
	}
	if err != nil {
		return output, err
	}
	if rewritten {
		output.followUp, event, err = game.BuildLocalGameOverNotification(data, session.RoomID, server.nextGameDataSequence(), displayGameOver)
	} else {
		output.followUp, event, err = game.BuildLocalGameEventNotification(data, session.RoomID, server.nextGameDataSequence())
	}
	if err != nil {
		return output, err
	}
	output.result = "qqt_game_event_ack_client_game_over"
	output.followUpResult = "qqt_game_event_notify_client_game_over"
	output.completeAdventureAfterSend = output.competitiveRoomSettlement == nil
	return output, nil
}
