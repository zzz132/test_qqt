package probe

import (
	"crypto/rand"
	"errors"
	"fmt"
	"qqtang/internal/game/contests"
	"sort"
	"strconv"
	"strings"
	"time"

	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

type matchStartMessageResult struct {
	matchStart           *matchStartDelivery
	handled              bool
	beforeResponse       []byte
	beforeResponseResult string
	response             []byte
	result               string
	followUp             []byte
	followUpResult       string
	startFollowUp        []byte
	startFollowUpResult  string
	startFollowUpDelay   time.Duration
	postResponse         func()
	afterFollowUp        func()
	afterStartFollowUp   func([]byte)
}

type preparedRoomMatchStart struct {
	nativeBegin                *nativeDataPreparedStage
	difficulty                 *adventureDifficultyStage
	teamSteps                  *teamStepStage
	followUp                   []byte
	followUpResult             string
	startFollowUp              []byte
	startFollowUpResult        string
	startFollowUpDelay         time.Duration
	competitiveTimeout         *competitiveTimeoutSchedule
	adventureTimeout           *adventureTimeoutSchedule
	competitiveAirborne        *competitiveAirborneSchedule
	passiveFunctionProjections []game.PassiveFunctionProjection
	bossSummonRefreshes        []inventoryAbsoluteRefresh
	competitiveAI              *liveCompetitiveAIRuntime
	teamChanges                []game.ChangeTeamNotification
	commitEntry                func(*connectionSession) ([]inventoryAbsoluteRefresh, error)
}

type inventoryAbsoluteRefresh struct {
	UIN         uint32
	CommodityID uint32
	Item        game.ItemInfo
}

type startGameRejection struct {
	ResultID uint16
	Message  string
}

type singlePlayerCompetitiveMapError struct {
	mapID  uint32
	random bool
}

func (err *singlePlayerCompetitiveMapError) Error() string {
	return fmt.Sprintf("single-player competitive map %d does not satisfy any Boss candidate", err.mapID)
}

func classifyStartGameRejection(err error) startGameRejection {
	rejection := startGameRejection{
		ResultID: game.StartGameResultRejected,
		Message:  "当前房间暂时无法开始游戏。",
	}
	if err == nil {
		return rejection
	}
	context := err.Error()
	var nativeCountError *mapdata.NativeParticipantCountError
	var nativeTeamError *mapdata.NativeTeamLayoutError
	var bossCountError *competitiveBossParticipantCountError
	var bossMissingItems *competitiveBossMissingItemsError
	var singlePlayerMap *singlePlayerCompetitiveMapError
	switch {
	case errors.Is(err, errAdventureDifficultyClosed):
		rejection.Message = errAdventureDifficultyClosed.Error()
	case errors.As(err, &bossMissingItems):
		rejection.ResultID = game.StartGameResultItemRequired
		rejection.Message = bossMissingItems.Message
	case errors.Is(err, persistence.ErrContestAttemptsExhausted):
		rejection.Message = "今天三次速通挑战机会已用完。"
	case errors.Is(err, persistence.ErrContestActive):
		rejection.Message = "上次挑战正在结算保存，请稍后再试。"
	case errors.As(err, &bossCountError):
		rejection.Message = fmt.Sprintf("BOSS战最多允许%d名玩家，当前%d人；%d人及以上无法触发，请减少参战人数后重试。", competitiveBossMaxParticipants, bossCountError.Count, competitiveBossMaxParticipants+1)
	case errors.As(err, &nativeCountError):
		rejection.ResultID = game.StartGameResultTeamInvalid
		rejection.Message = fmt.Sprintf("该玩法需要偶数名玩家（至少两人）；当前%d人，不能开始。", nativeCountError.Count)
	case errors.As(err, &nativeTeamError):
		rejection.ResultID = game.StartGameResultTeamInvalid
		rejection.Message = "该玩法必须分为两队且人数相等，只允许1v1、2v2、3v3、4v4；标准和自由规则均适用。"
		spec, _ := mapdata.LookupCompetitiveRuleByNativeID(nativeTeamError.NativeRule)
		if nativeTeamError.AllowMultipleTeams {
			rejection.Message = "夺宝自由规则下至少需要两队，所有队伍人数必须相等；允许多队。"
		} else if spec.StandardBalancedTeams && !spec.BalancedTeams {
			rejection.Message = "该玩法标准规则下必须分为两队且人数相等，只允许1v1、2v2、3v3、4v4。"
		}
	case errors.Is(err, errLostForestFeatherRequired):
		rejection.ResultID = game.StartGameResultItemRequired
		rejection.Message = "进入迷失森林，仅房主需要1个精灵之羽；成功开局房主消耗1个，队友不消耗。"
	case strings.Contains(context, "random teams require an even"):
		rejection.ResultID = game.StartGameResultTeamInvalid
		rejection.Message = "随机队友需要偶数名玩家（至少两人），奇数不能开始。"
		if separator := strings.LastIndexByte(context, '='); separator >= 0 {
			if count, parseErr := strconv.Atoi(context[separator+1:]); parseErr == nil {
				rejection.Message = fmt.Sprintf("随机队友需要偶数名玩家（至少两人）；服务器当前统计到%d人。", count)
			}
		}
	case strings.Contains(context, "is not room") && strings.Contains(context, "owner"):
		rejection.Message = "只有房主可以开始游戏。"
	case strings.Contains(context, "requires at least two players"):
		rejection.ResultID = game.StartGameResultPlayersRequired
		rejection.Message = "玩家个数不足，不能开始游戏。"
	case strings.Contains(context, "random teams cannot use a Boss rule"):
		rejection.ResultID = game.StartGameResultTeamInvalid
		rejection.Message = "该BOSS规则会覆盖玩家队伍，请关闭随机队友或取消BOSS召唤。"
	case strings.Contains(context, "not ready") && strings.Contains(context, "player"):
		rejection.ResultID = game.StartGameResultPlayersNotReady
		rejection.Message = "必须所有玩家准备才可以开始游戏。"
	case strings.Contains(context, "requires at least two teams"):
		rejection.ResultID = game.StartGameResultTeamInvalid
		rejection.Message = "需要至少两个队伍才可以开始游戏。"
	case strings.Contains(context, "Bun room") && strings.Contains(context, "requires exactly two teams"):
		rejection.ResultID = game.StartGameResultTeamInvalid
		rejection.Message = "包子玩法需要恰好两队且人数相等，只允许1v1、2v2、3v3、4v4；标准和自由规则均适用。"
	case strings.Contains(context, "every player must use a separate team"):
		rejection.ResultID = game.StartGameResultTeamInvalid
		rejection.Message = "夺宝场中每位玩家必须使用不同队伍。"
	case strings.Contains(context, "unbalanced team"):
		rejection.ResultID = game.StartGameResultTeamInvalid
		rejection.Message = "标准场各队人数必须相同。"
	case strings.Contains(context, "single-player adventure room") && strings.Contains(context, "requires item"):
		rejection.ResultID = game.StartGameResultItemRequired
		rejection.Message = "单人探险需要激活单人探险卡。"
	case strings.Contains(context, "single-player competitive Boss") && strings.Contains(context, "requires item"):
		rejection.ResultID = game.StartGameResultItemRequired
		rejection.Message = "单人BOSS需要有效且未收藏的单人BOSS卡；召唤材料不能代替此卡。"
	case errors.As(err, &singlePlayerMap):
		rejection.ResultID = game.StartGameResultItemRequired
		if singlePlayerMap.random {
			rejection.Message = "本次随机到的地图无法开启单人对局，请重试或手动选图。"
		} else {
			rejection.Message = "当前地图或召唤道具不满足BOSS卡的开始条件。"
		}
	case strings.Contains(context, "above capacity"):
		rejection.Message = "参与人数超过房间容量。"
	case strings.Contains(context, "chat room") && strings.Contains(context, "cannot start"):
		rejection.Message = "聊天房间不能开始对局。"
	case strings.Contains(context, "is not ready to start"):
		rejection.Message = "当前房间状态不能开始新的对局。"
	}
	return rejection
}

func buildMatchStartRejection(request []byte, session *connectionSession, cause error) (matchStartMessageResult, error) {
	rejection := classifyStartGameRejection(cause)
	response, err := game.BuildLocalStartGameResult(request, rejection.ResultID)
	if err != nil {
		return matchStartMessageResult{}, err
	}
	if session == nil {
		return matchStartMessageResult{}, fmt.Errorf("start rejection has no session")
	}
	notification, err := game.BuildLocalRoomChatNotification(request, game.RoomChatNotification{
		SourcePlayerID:      game.RoomChatSystemSourcePlayerID,
		DestinationPlayerID: session.Profile.PlayerID,
		Content:             rejection.Message,
	})
	if err != nil {
		return matchStartMessageResult{}, err
	}
	return matchStartMessageResult{
		handled: true, response: response, result: "qqt_start_game_rejected",
		followUp: notification, followUpResult: "qqt_start_game_rejection_notice",
	}, nil
}

func (server *Server) buildRoomMatchStartRejection(request []byte, session *connectionSession, cause error) (matchStartMessageResult, error) {
	result, err := buildMatchStartRejection(request, session, cause)
	var missing *competitiveBossMissingItemsError
	if err != nil || !errors.As(cause, &missing) {
		return result, err
	}
	roomID, ownerUIN, message := session.RoomID, sessionWorldUIN(session), missing.Message
	result.afterFollowUp = func() {
		for _, peer := range server.uniqueLiveSessions() {
			if peer.liveRoomID.Load() != uint32(roomID) || peer.liveUIN.Load() == ownerUIN || peer.auxiliary {
				continue
			}
			line := game.RoomChatNotification{SourcePlayerID: game.RoomChatSystemSourcePlayerID,
				DestinationPlayerID: recipientPlayerID(peer), Content: message}
			server.sendChatNotifications([]*connectionSession{peer}, "qqt_boss_missing_items_room_notice", func(template []byte) ([]byte, error) {
				return game.BuildLocalRoomChatNotification(template, line)
			})
		}
	}
	return result, nil
}

// handleMatchStartMessage validates the long-lived room before creating a
// category-specific short-lived match. Ordinary competitive and adventure
// modes share transport framing but never share their battle state machine.
func (server *Server) handleMatchStartMessage(config ListenerConfig, session *connectionSession, id, local, remote string, data []byte) matchStartMessageResult {
	inspection, err := game.InspectLocalPacket(data)
	if err != nil || inspection.Command != game.StartGameCommand {
		return matchStartMessageResult{}
	}
	if !config.Response.QQTStartGameSuccess {
		return matchStartMessageResult{}
	}
	state, err := server.sessionRoom(session)
	if err == nil {
		err = server.validateSessionRoomStart(session, state)
	}
	if err != nil {
		server.log(logEvent{Level: "warn", Event: "room_start_rejected", ConnectionID: id, Result: "rejected", ErrorContext: err.Error()})
		rejected, buildErr := server.buildRoomMatchStartRejection(data, session, err)
		if buildErr != nil {
			server.log(logEvent{Level: "error", Event: "room_start_rejection_build_failed", ConnectionID: id, Result: "rejected", ErrorContext: buildErr.Error()})
			return matchStartMessageResult{handled: true, result: "qqt_start_game_rejected"}
		}
		return rejected
	}
	response, err := game.BuildLocalStartGameSuccess(data)
	if err != nil || len(response) == 0 {
		return matchStartMessageResult{}
	}
	result := matchStartMessageResult{handled: true, response: response, result: "qqt_start_game_success"}
	if !config.Response.gameBeginEnabled() {
		return result
	}
	prepared, err := server.prepareRoomMatchStart(session, data)
	if err != nil {
		server.log(logEvent{
			Level: "error", Event: "dynamic_followup_failed", ConnectionID: id, Result: "qqt_game_begin",
			ErrorContext: err.Error(), Network: "tcp", LocalAddress: local, RemoteAddress: remote,
		})
		rejected, buildErr := server.buildRoomMatchStartRejection(data, session, err)
		if buildErr != nil {
			server.log(logEvent{Level: "error", Event: "room_start_rejection_build_failed", ConnectionID: id, Result: "rejected", ErrorContext: buildErr.Error()})
			return matchStartMessageResult{handled: true, result: "qqt_start_game_rejected"}
		}
		return rejected
	}
	// Configure the native challenge before START_GAME/GAME_BEGIN can create
	// its scene or BOSS. Use the existing ordered writer; never send from the
	// session-locked preparation path or race a separate notification queue.
	if prepared.adventureTimeout != nil {
		if run := server.contest(prepared.adventureTimeout.GameID); run != nil {
			result.beforeResponse, err = game.BuildLocalRawSectionChatNotification(data, eventRecord(run.uin, "BEGIN", run.id, run.kind, run.mapID))
			result.beforeResponseResult = "qqt_event_begin_before_game_begin"
			if err != nil {
				server.log(logEvent{Level: "error", Event: "contest_begin_build_failed", ConnectionID: id, RoomID: fmt.Sprint(session.RoomID), ErrorContext: err.Error()})
			}
		}
	}
	if prefix := prepared.difficulty.prefix(session, data); len(prefix) > 0 {
		result.beforeResponse = append(result.beforeResponse, prefix...)
	}
	if prefix := teamStepPrefix(prepared.teamSteps, session, data); len(prefix) > 0 {
		result.beforeResponse = append(prefix, result.beforeResponse...)
		result.beforeResponseResult = "qqt_team_steps_arm_before_game_begin"
	}
	result.beforeResponse = append(result.beforeResponse, server.blastWavePrefix(session.CurrentGameID, session, data)...)
	result.beforeResponse = append(result.beforeResponse, server.matchPetsPrefix(session.CurrentGameID, data)...)
	result.beforeResponse = append(result.beforeResponse, server.adventurePetEggPrefix(session.CurrentGameID, data)...)
	result.beforeResponse = append(result.beforeResponse, server.pickupCapsPrefix(session.CurrentGameID, data)...)
	result.beforeResponse = append(result.beforeResponse, server.petrificationPrefix(session.CurrentGameID, session, data)...)
	result.beforeResponse = append(result.beforeResponse, server.adventureDamagePrefixForGame(session, data, session.CurrentGameID)...)
	result.followUp = prepared.followUp
	result.followUpResult = prepared.followUpResult
	result.startFollowUp = prepared.startFollowUp
	result.startFollowUpResult = prepared.startFollowUpResult
	result.startFollowUpDelay = prepared.startFollowUpDelay
	start := server.captureMatchStartDelivery(session)
	prefix, gateErr := start.armGate(server, session, prepared)
	if gateErr != nil {
		// Entry was deliberately deferred; an unarmed confirmation mechanism
		// must never silently fall back to an uncharged legacy start.
		if start.gate == nil {
			start.gate = &matchStartGate{owner: session}
		}
		if cancelErr := start.cancelGate(server, session, "control_prepare_failed"); cancelErr != nil {
			gateErr = fmt.Errorf("%w; rollback: %v", gateErr, cancelErr)
		}
		rejected, buildErr := server.buildRoomMatchStartRejection(data, session, gateErr)
		if buildErr != nil {
			server.log(logEvent{Level: "error", Event: "room_start_rejection_build_failed", ConnectionID: id, ErrorContext: buildErr.Error()})
			return matchStartMessageResult{handled: true, result: "qqt_start_game_rejected"}
		}
		return rejected
	}
	if len(prefix) > 0 {
		result.beforeResponse = append(result.beforeResponse, prefix...)
	}
	server.beginNativePreparedStage(prepared.nativeBegin, result.beforeResponse, prepared.followUp, prepared.startFollowUp)
	result.matchStart = start
	roomID, gameID, actorUIN := start.roomID, start.gameID, session.UIN
	sectionID := session.Profile.SectionID
	if len(prepared.followUp) != 0 {
		notification := append([]byte(nil), prepared.followUp...)
		result.afterFollowUp = start.callback(server, "match-start-followup", func() {
			buildBegin := func(recipient *connectionSession, template []byte) ([]byte, error) {
				rebound, err := game.RebindLocalServerNotification(template, notification)
				if err != nil {
					return nil, err
				}
				prefix := server.matchPetsPrefix(gameID, template)
				prefix = append(prefix, server.blastWavePrefix(gameID, recipient, template)...)
				prefix = append(prefix, server.adventurePetEggPrefix(gameID, template)...)
				prefix = append(prefix, server.pickupCapsPrefix(gameID, template)...)
				prefix = append(prefix, server.petrificationPrefix(gameID, recipient, template)...)
				prefix = append(prefix, server.adventureDamagePrefixForGame(recipient, template, gameID)...)
				prefix = append(prefix, teamStepPrefix(prepared.teamSteps, recipient, template)...)
				prefix = append(prefix, prepared.difficulty.prefix(recipient, template)...)
				if start.gate != nil {
					prefix = append(prefix, start.gatePacket(template, "A")...)
				}
				return append(prefix, rebound...), nil
			}
			start.broadcast(server, actorUIN, prepared.followUpResult+"_peer", buildBegin)
			activate := func() {
				server.startActivityRound(roomID, gameID)
				if prepared.competitiveAI != nil {
					server.installCompetitiveAIRuntime(prepared.competitiveAI)
				}
				for _, projection := range prepared.passiveFunctionProjections {
					body, marshalErr := projection.MarshalNetworkBinary()
					if marshalErr != nil {
						server.log(logEvent{Level: "error", Event: "passive_function_projection_failed", RoomID: fmt.Sprint(roomID), ErrorContext: marshalErr.Error()})
						continue
					}
					sequence := server.nextGameDataSequence()
					start.broadcast(server, 0, "qqt_passive_function_projection", func(_ *connectionSession, template []byte) ([]byte, error) {
						return game.BuildLocalGameEventPushForRecipient(template, roomID, sequence, game.PlayerThrowBomb, body)
					})
				}
				server.broadcastRoomLobbyMutation(sectionID, roomID, false, "qqt_room_lobby_push_match_started")
				if prepared.competitiveTimeout != nil {
					server.scheduleCompetitiveTimeout(*prepared.competitiveTimeout)
				}
				if prepared.adventureTimeout != nil {
					if start.gate != nil {
						prepared.adventureTimeout.Stage, prepared.adventureTimeout.Deadline = prepared.adventureTimeout.Battle.StageClock()
					}
					server.scheduleAdventureTimeout(*prepared.adventureTimeout)
					if run := server.contest(prepared.adventureTimeout.GameID); run != nil && len(result.beforeResponse) == 0 && session.contestReady.Load() {
						// Preserve the retry path, bound to the original challenge.
						packet, err := game.BuildLocalRawSectionChatNotification(session.packetTemplate(), eventRecord(run.uin, "BEGIN", run.id, run.kind, run.mapID))
						if err == nil {
							server.enqueueTCPIfCurrent(session.connection, session.connectionID, session.localAddress, session.remoteAddress,
								packet, "qqt_event_private_state", func() bool { return start.recipientCurrent(server, session) })
						}
					}
				}
				if len(prepared.startFollowUp) == 0 {
					server.sendInventoryAbsoluteRefreshes(prepared.bossSummonRefreshes)
				}
				if start.gate != nil && len(prepared.startFollowUp) != 0 {
					start.broadcast(server, 0, prepared.startFollowUpResult+"_confirmed", func(_ *connectionSession, template []byte) ([]byte, error) {
						return game.RebindLocalServerNotification(template, prepared.startFollowUp)
					})
					if prepared.competitiveAirborne != nil {
						server.scheduleCompetitiveAirborne(*prepared.competitiveAirborne)
					}
				}
			}
			if start.gate != nil {
				start.gate.begin, start.gate.activate = buildBegin, activate
				start.watchGate(server)
			} else {
				activate()
			}
		})
	}
	if len(prepared.startFollowUp) != 0 {
		// This notification is a start-time BOSS creation, not a settlement
		// packet that needs rebuilding after its presentation delay.
		notification := append([]byte(nil), prepared.startFollowUp...)
		afterStart := start.callback(server, "match-start-boss-followup", func() {
			start.broadcast(server, actorUIN, prepared.startFollowUpResult+"_peer", func(_ *connectionSession, template []byte) ([]byte, error) {
				return game.RebindLocalServerNotification(template, notification)
			})
			if prepared.competitiveAirborne != nil {
				server.scheduleCompetitiveAirborne(*prepared.competitiveAirborne)
			}
			server.sendInventoryAbsoluteRefreshes(prepared.bossSummonRefreshes)
		})
		result.afterStartFollowUp = func([]byte) { afterStart() }
		if start.gate != nil {
			// BOSS creation must also wait for all real clients, including the
			// owner's ordered follow-up. Preserve one FIFO per recipient.
			result.startFollowUp = nil
			result.afterStartFollowUp = nil
		}
	}
	if prepared.competitiveAI != nil || len(prepared.teamChanges) != 0 {
		result.postResponse = start.callback(server, "match-start-projections", func() {
			if prepared.competitiveAI != nil {
				server.stageCompetitiveAIRuntime(prepared.competitiveAI)
				for _, projection := range prepared.competitiveAI.roomProjections {
					notification, err := projection.enterNotification(roomID)
					if err != nil {
						server.log(logEvent{Level: "error", Event: "competitive_ai_room_enter_build_failed", RoomID: fmt.Sprint(roomID), ErrorContext: err.Error()})
						continue
					}
					start.broadcast(server, 0, fmt.Sprintf("qqt_competitive_ai_player_%d_enter", projection.PlayerID), func(_ *connectionSession, template []byte) ([]byte, error) {
						return game.BuildLocalEnterRoomNotification(template, notification)
					})
				}
			}
			for _, change := range prepared.teamChanges {
				start.broadcast(server, 0, "qqt_match_team_sync", func(_ *connectionSession, template []byte) ([]byte, error) {
					return game.BuildLocalChangeTeamNotificationForRecipient(template, roomID, change)
				})
			}
		})
	}
	return result
}

func (server *Server) prepareRoomMatchStart(session *connectionSession, request []byte) (prepared preparedRoomMatchStart, err error) {
	pets, err := server.roomMatchPets(session)
	if err != nil {
		return prepared, err
	}
	defer func() {
		if err == nil {
			if r := server.activityRound(session.CurrentGameID); r != nil {
				r.mu.Lock()
				r.petSnapshots = pets
				r.mu.Unlock()
			}
		}
	}()
	state, err := server.sessionRoom(session)
	if err != nil {
		return preparedRoomMatchStart{}, err
	}
	category, err := state.Snapshot().Settings.GameType.Category()
	if err != nil {
		return preparedRoomMatchStart{}, err
	}
	switch category {
	case roomstate.CategoryAdventure:
		return server.prepareAdventureRoomMatchStart(session, request)
	case roomstate.CategoryCompetitive:
		return server.prepareCompetitiveRoomMatchStart(session, request)
	case roomstate.CategoryChat:
		return preparedRoomMatchStart{}, fmt.Errorf("chat room %d cannot start a match", session.RoomID)
	default:
		return preparedRoomMatchStart{}, fmt.Errorf("room %d has unsupported category %d", session.RoomID, category)
	}
}

func (server *Server) prepareAdventureRoomMatchStart(session *connectionSession, request []byte) (prepared preparedRoomMatchStart, err error) {
	participants, err := server.localAdventureParticipants(session)
	if err != nil {
		return prepared, err
	}
	level, err := server.adventureDifficultyForStart(session, participants)
	if err != nil {
		return prepared, err
	}
	arbitratorID, err := match.SelectAdventureArbitrator(session.Profile.PlayerID, participants)
	if err != nil {
		return prepared, err
	}
	selectedMap, err := server.resolveSessionRoomMap(session)
	if err != nil {
		return prepared, err
	}
	session.CurrentGameID = server.worldState().AllocateGameID()
	session.CurrentStageGameID = session.CurrentGameID
	started := false
	defer func() {
		if err != nil {
			if started {
				server.removeAdventureBattle(session.CurrentGameID)
			} else if cancelErr := server.discardUnstartedAdventureBattle(session.RoomID, session.CurrentGameID); cancelErr != nil {
				err = fmt.Errorf("%w; cancel unstarted adventure: %v", err, cancelErr)
			}
			session.CurrentGameID = 0
			session.CurrentStageGameID = 0
			session.CurrentMapID = 0
		}
	}()
	gameData, err := server.newAdventureGameData(session, session.CurrentStageGameID, selectedMap, arbitratorID, participants)
	if err != nil {
		return prepared, err
	}
	stageRule, hasStageRule := server.adventureStageRuleForSession(session, selectedMap.ID)
	if err = server.replaceAdventureBattleWithStage(session.CurrentGameID, selectedMap.ID, gameData.ItemSeed, stageRule.ExpectedNPCDeaths, arbitratorID, participants); err != nil {
		return prepared, err
	}
	if hasStageRule {
		prepared.startFollowUp, err = game.BuildLocalCreatePVENPCBossNotify(request, session.RoomID, server.nextGameDataSequence(), adventurePVEBossData(stageRule, gameData.ItemSeed))
		if err != nil {
			return prepared, err
		}
		prepared.startFollowUpResult = fmt.Sprintf("qqt_adventure_create_pve_npc_boss_map_%d_groups_%d", selectedMap.ID, len(stageRule.NPCDropGroups))
		prepared.startFollowUpDelay = 50 * time.Millisecond
	}
	battle, err := server.adventureBattle(session.CurrentGameID)
	if err != nil {
		return prepared, err
	}
	if err = battle.SetDifficulty(level); err != nil {
		return prepared, err
	}
	prepared.difficulty = difficultyStage(session, gameData, battle)
	if selectedMap.ID == contests.DamageClientMapID {
		if err = battle.ConfigureTimeLimit(contests.DamageDuration); err != nil {
			return prepared, err
		}
	}
	// Freeze difficulty/event duration before serializing the native seconds.
	// The deadline and every recipient's countdown use the same stage limit.
	gameData.GameTime = uint32(battle.TimeLimit() / time.Second)
	prepared.followUp, err = game.BuildLocalGameBegin(request, gameData)
	if err != nil {
		return prepared, err
	}
	if err = server.freezeAdventureGuard(session, battle, gameData); err != nil {
		return prepared, err
	}
	policy, err := server.adventureCouragePolicyAt(selectedMap.ID, time.Now())
	if err != nil {
		return prepared, fmt.Errorf("prepare adventure courage policy: %w", err)
	}
	if server.contestPlanForRoom(session.RoomID) == nil {
		battle.PinMoneyPolicy(server.adventureMoneyPolicyForMap(selectedMap.ID))
	}
	if err = battle.SetCourageRewardPolicy(policy); err != nil {
		return prepared, err
	}
	server.log(logEvent{Level: "info", Event: "adventure_courage_policy_frozen", RoomID: fmt.Sprint(session.RoomID),
		Result: fmt.Sprintf("game_%d_day_%s_route_%d_today_%d_permanent_%g_daily_%d", session.CurrentGameID, policy.DayKey, policy.RouteID, policy.DailyRouteID, policy.PermanentMultiplier, policy.DailyMultiplier)})
	if err = server.startSessionRoomMatch(session); err != nil {
		return prepared, err
	}
	started = true
	if server.roomSupportsMatchStart(session) {
		prepared.commitEntry = func(owner *connectionSession) ([]inventoryAbsoluteRefresh, error) {
			return server.consumeAdventureEntry(owner, selectedMap.ID, participants)
		}
	} else {
		prepared.bossSummonRefreshes, err = server.consumeAdventureEntry(session, selectedMap.ID, participants)
	}
	if err != nil {
		if _, rollbackErr := server.worldState().CompleteMatch(sessionWorldUIN(session), session.CurrentGameID); rollbackErr != nil {
			return prepared, fmt.Errorf("%w; rollback adventure entry: %v", err, rollbackErr)
		}
		return prepared, err
	}
	session.CurrentMapID = selectedMap.ID
	roster := nativeAdventureRoster(participants)
	blastWaves := server.matchBlastWaves(roster)
	gameData.ServerBlastWaves = blastWaves
	if err = server.startContest(session, battle, gameData); err != nil {
		_, _ = server.worldState().CompleteMatch(sessionWorldUIN(session), session.CurrentGameID)
		return prepared, err
	}
	// handleTCPMessage owns session.mu while preparing this start. Project the
	// actor without reacquiring that mutex and lock only the peer sessions.
	server.projectRoomMatchFromLockedSession(session, session.RoomID, session.CurrentGameID, selectedMap.ID, nil)
	server.freezeAdventureDamageStage(session, battle, stageRule)
	server.initializeAdventureActivity(session.RoomID, session.CurrentGameID, selectedMap.ID, battle)
	server.storeBlastWaves(session.CurrentGameID, blastWaves)
	prepared.adventureTimeout = &adventureTimeoutSchedule{
		RoomID: session.RoomID, GameID: session.CurrentGameID, Battle: battle,
	}
	prepared.teamSteps = server.prepareTeamStepStage(session, gameData, teamStepBossTypes(stageRule))
	prepared.nativeBegin = server.prepareNativeDataStage(session.RoomID, session.CurrentGameID, gameData, roster)
	prepared.followUpResult = fmt.Sprintf("qqt_adventure_game_begin_map_%d", selectedMap.ID)
	prepared.teamChanges = server.gameBeginTeamNotifications(session, gameData.Players)
	return prepared, nil
}

func competitiveBossInventoryRefreshes(activation competitiveMatchActivation, profiles map[uint32]game.PlayerProfile) []inventoryAbsoluteRefresh {
	if len(activation.SummonItems) == 0 || len(profiles) == 0 {
		return nil
	}
	refreshes := make([]inventoryAbsoluteRefresh, 0)
	for uin, requirements := range activation.SummonItems {
		profile, ok := profiles[uin]
		if !ok {
			continue
		}
		seen := make(map[uint16]struct{}, len(requirements))
		for _, requirement := range requirements {
			if _, duplicate := seen[requirement.ItemID]; duplicate {
				continue
			}
			seen[requirement.ItemID] = struct{}{}
			item, exists := inventoryItemByID(profile.Inventory, requirement.ItemID)
			if !exists {
				item = game.NewPermanentItemInfo(requirement.ItemID, 0)
			}
			refreshes = append(refreshes, inventoryAbsoluteRefresh{
				UIN: uin, CommodityID: uint32(requirement.ItemID), Item: item,
			})
		}
	}
	return refreshes
}

func (server *Server) sendInventoryAbsoluteRefreshes(refreshes []inventoryAbsoluteRefresh) {
	for _, refresh := range refreshes {
		server.sendPrimaryInventoryItemRefresh(refresh.UIN, refresh.CommodityID, refresh.Item)
	}
}

func (server *Server) prepareCompetitiveRoomMatchStart(session *connectionSession, request []byte) (prepared preparedRoomMatchStart, err error) {
	room, err := server.sessionRoom(session)
	if err != nil {
		return prepared, err
	}
	field, ok := room.Snapshot().Settings.GameType.CompetitiveField()
	if !ok {
		return prepared, fmt.Errorf("room %d is not a competitive field", session.RoomID)
	}
	roomSnapshot := room.Snapshot()
	participants, err := server.localCompetitiveParticipants(session)
	if err != nil {
		return prepared, err
	}
	humanCount := len(participants)
	if roomSnapshot.Settings.RandomTeams {
		participants, err = randomCompetitiveTeams(participants, rand.Reader)
		if err != nil {
			return prepared, err
		}
	}
	arbitratorID, err := match.SelectCompetitiveArbitrator(session.Profile.PlayerID, participants)
	if err != nil {
		return prepared, err
	}
	aiAuthorized := !roomSnapshot.Settings.RandomTeams && server.config.CompetitiveAI.Enabled &&
		profileOwnsActiveUncollectedItem(session.Profile, game.CompetitiveAICardItemID)
	mapParticipantCount := len(participants)
	// AI fill is only defined for the no-item field. Do not let ownership of an
	// AI card alter random-map capacity selection in item/treasure rooms where
	// the fill plan will intentionally decline and normal start rules must apply.
	if aiAuthorized && field == roomstate.CompetitiveFieldNoItem && roomSnapshot.Settings.Map.Kind == roomstate.MapSelectionRandom {
		if roomSnapshot.Properties.UsesFreeRule() {
			mapParticipantCount = int(roomSnapshot.Capacity())
		} else {
			singleTeam := true
			for _, participant := range participants[1:] {
				if participant.TeamID != participants[0].TeamID {
					singleTeam = false
					break
				}
			}
			if singleTeam && len(participants)*2 <= int(roomSnapshot.Capacity()) {
				mapParticipantCount = len(participants) * 2
			}
		}
	}
	selectedMap, err := server.resolveSessionCompetitiveMap(session, mapParticipantCount)
	if err != nil {
		return prepared, err
	}
	if selectedMap.Rule == mapdata.CompetitiveRuleUnknown {
		return prepared, fmt.Errorf("competitive map %d family %s has unsupported native rule %d", selectedMap.ID, selectedMap.Family, selectedMap.NativeRule)
	}
	prepared.passiveFunctionProjections = server.competitivePassiveFunctionProjections(session, participants, selectedMap.Rule)
	conclusionPolicy := match.CompetitiveConclusionClientRule
	if selectedMap.UsesServerElimination() {
		conclusionPolicy = match.CompetitiveConclusionOrdinaryElimination
	}
	ruleSpec, ok := mapdata.LookupCompetitiveRule(selectedMap.Rule)
	if !ok {
		return prepared, fmt.Errorf("competitive map %d has no registered rule contract for %s", selectedMap.ID, selectedMap.Rule)
	}
	activation, err := server.resolveCompetitiveMatchActivation(session, selectedMap, participants)
	if err != nil {
		return prepared, err
	}
	var aiFill competitiveAIFillPlan
	if aiAuthorized && !activation.Active {
		aiFill, err = planCompetitiveAIFill(roomSnapshot, selectedMap, participants, uint64(time.Now().UnixNano()))
		if err != nil {
			return prepared, err
		}
		participants = append(participants, aiFill.Participants...)
	}
	if humanCount == 1 && activation.Active && !profileOwnsActiveUncollectedItem(session.Profile, game.SinglePlayerBossCardItemID) {
		return prepared, fmt.Errorf("single-player competitive Boss map %d requires item %d", selectedMap.ID, game.SinglePlayerBossCardItemID)
	}
	if len(participants) == 1 && !activation.Active {
		return prepared, &singlePlayerCompetitiveMapError{
			mapID:  selectedMap.ID,
			random: roomSnapshot.Settings.Map.Kind == roomstate.MapSelectionRandom,
		}
	}
	// Opposed rules such as rule 13 (tank) can only conclude once one team is
	// eliminated, so a start whose participants share one team would never
	// settle. Record the roster so that condition is observable in the log.
	rosters := make([]string, 0, len(participants))
	teamIDs := make(map[byte]struct{}, len(participants))
	for _, participant := range participants {
		rosters = append(rosters, fmt.Sprintf("player_%d_team_%d", participant.PlayerID, participant.TeamID))
		teamIDs[participant.TeamID] = struct{}{}
	}
	server.log(logEvent{
		Level: "info", Event: "competitive_match_participants", RoomID: fmt.Sprint(session.RoomID),
		Result: fmt.Sprintf("map_%d_rule_%s_teams_%d_%s", selectedMap.ID, selectedMap.Rule, len(teamIDs), strings.Join(rosters, "_")),
	})
	playerLifecycle, err := competitivePlayerLifecycle(ruleSpec.PlayerLifecycle)
	if err != nil {
		return prepared, fmt.Errorf("competitive map %d: %w", selectedMap.ID, err)
	}
	if activation.Active && activation.Candidate.Overlay.Kind != mapdata.CompetitiveOverlayNone {
		playerLifecycle, err = competitivePlayerLifecycle(activation.Candidate.Overlay.PlayerLifecycle)
		if err != nil {
			return prepared, fmt.Errorf("competitive map %d activation %q: %w", selectedMap.ID, activation.Candidate.ID, err)
		}
	}
	if activation.Active && activation.Candidate.Overlay.Kind != mapdata.CompetitiveOverlayNone {
		conclusionPolicy = match.CompetitiveConclusionClientRule
	}
	projectedParticipants, teamTopology, err := projectCompetitiveParticipants(activation.Candidate.Overlay, participants)
	if err != nil {
		return prepared, err
	}
	if roomSnapshot.Settings.RandomTeams {
		for _, projected := range projectedParticipants {
			for _, original := range participants {
				if projected.PlayerID == original.PlayerID && projected.TeamID != original.TeamID {
					return prepared, fmt.Errorf("random teams cannot use a Boss rule that replaces player teams")
				}
			}
		}
	}
	if selectedMap.NativeRule == 13 {
		projectedParticipants, err = normalizeTankParticipants(projectedParticipants)
		if err != nil {
			return prepared, fmt.Errorf("competitive map %d: %w", selectedMap.ID, err)
		}
	}
	// Apply the room rule after Boss/AI/random-team projection, before a game
	// ID, battle state or summon-item consumption can be created.
	if err = validateCompetitiveRoomParticipantTeams(selectedMap, projectedParticipants, roomSnapshot, activation.Active); err != nil {
		return prepared, fmt.Errorf("competitive map %d: %w", selectedMap.ID, err)
	}
	var seatPlan []seatSpawn
	if !activation.Active {
		seatPlan = competitiveSeatSpawns(roomSnapshot, selectedMap, projectedParticipants)
	}
	if len(seatPlan) == 0 {
		projectedParticipants, err = randomizeCompetitiveSpawnRoster(selectedMap, roomSnapshot.Properties.UsesFreeRule(), projectedParticipants, rand.Reader)
		if err != nil {
			return prepared, err
		}
	} else {
		if selectedMap.ID == 1205 {
			// Keep the first wire team bound to the original map's A side,
			// including its sculpture base. The room labels use the left side.
			sort.SliceStable(seatPlan, func(i, j int) bool { return seatPlan[i].camp > seatPlan[j].camp })
		}
		for i, row := range seatPlan {
			projectedParticipants[i] = row.player
		}
	}
	// Freeze one final participant roster after every activation projection.
	// GAME_BEGIN, settlement, the deterministic engine, room projection and
	// start validation must all consume these exact identities and team IDs.
	projectedVirtualParticipants := make([]match.CompetitiveParticipant, 0, len(aiFill.Participants))
	for _, participant := range projectedParticipants {
		if participant.Source == match.CompetitiveParticipantVirtualAI {
			projectedVirtualParticipants = append(projectedVirtualParticipants, participant)
		}
	}
	if len(projectedVirtualParticipants) != len(aiFill.Participants) {
		return prepared, fmt.Errorf("competitive map %d projected %d virtual participants from fill plan %d", selectedMap.ID, len(projectedVirtualParticipants), len(aiFill.Participants))
	}
	session.CurrentGameID = server.worldState().AllocateGameID()
	session.CurrentStageGameID = session.CurrentGameID
	defer func() {
		if err != nil {
			server.removeCompetitiveBattle(session.CurrentGameID)
			session.CurrentGameID = 0
			session.CurrentStageGameID = 0
			session.CurrentMapID = 0
		}
	}()
	gameData, err := server.newCompetitiveGameData(session, selectedMap, field, arbitratorID, projectedParticipants, activation.Active)
	if err != nil {
		return prepared, err
	}
	if len(seatPlan) != 0 {
		var points [8]byte
		for i, row := range seatPlan {
			points[i] = row.point
		}
		gameData.SetSeatSpawns(points[:])
	}
	if selectedMap.NativeRule == 13 {
		server.log(logEvent{
			Level: "info", Event: "competitive_tank_team_bindings", RoomID: fmt.Sprint(session.RoomID),
			GameID: session.CurrentGameID, MapID: selectedMap.ID,
			TankTeamBindings: competitiveTankTeamBindings(selectedMap, projectedParticipants),
		})
	}
	bossData, bossEnabled, bossErr := server.competitiveBossStartData(activation, gameData.ItemSeed, len(participants))
	if bossErr != nil {
		return prepared, bossErr
	}
	teamCoinPool, bossCoinPools, coinErr := competitiveDirectCoinPools(&gameData, &bossData, selectedMap.NativeRule)
	if coinErr != nil {
		return prepared, coinErr
	}
	prepared.followUp, err = game.BuildLocalGameBegin(request, gameData)
	if err != nil {
		return prepared, err
	}
	var goldenPrincePetCard uint32
	if bossEnabled && activation.Candidate.ID == match.GoldenPrinceID {
		// The inner-city prince keeps the 1.4 S/A pet reward, but it travels as
		// one native card in the staged victory notice instead of a scene shell.
		if pet, dropped := competitiveBossPetCardReward(selectedMap.ID, activation.Candidate.ID, gameData.ItemSeed); dropped {
			goldenPrincePetCard = uint32(pet.CardItemID)
		}
	}
	objective := competitiveObjective(ruleSpec.Objective)
	bossEntityIDs := make([]uint16, 0, len(bossData.Bosses))
	initialSceneItems := make(map[uint32]uint32, len(gameData.NewItems))
	for _, item := range gameData.NewItems {
		initialSceneItems[item.ItemID] += uint32(item.Quantity)
	}
	bossSceneItems := make(map[uint16]map[uint32]uint32, len(bossData.Bosses))
	bossDeathItems := make(map[uint16]map[uint32]uint32, len(bossData.Bosses))
	bossSkills := make(map[uint16][]uint16, len(bossData.Bosses))
	if bossEnabled {
		objective = match.CompetitiveObjectiveBoss
		for _, boss := range bossData.Bosses {
			bossEntityIDs = append(bossEntityIDs, boss.BossID)
			items := make(map[uint32]uint32, len(boss.NormalItems))
			for _, item := range boss.NormalItems {
				// The exact native hit-score marker preserves client dispatch,
				// but is never a pickup/scene inventory allowance.
				if boss.HasZeroCoinMarker() && item.ItemID == 82 && item.ItemCount == 0 {
					continue
				}
				items[item.ItemID] += uint32(item.ItemCount)
			}
			bossSceneItems[boss.BossID] = items
			deathItems := make(map[uint32]uint32, len(boss.OutfitItems))
			for _, item := range boss.OutfitItems {
				deathItems[item.ItemID] += uint32(item.ItemCount)
			}
			bossDeathItems[boss.BossID] = deathItems
			// An absent program authorizes no skill events for this actor.
			if len(boss.Skills) == 0 {
				continue
			}
			skills := make([]uint16, 0, len(boss.Skills))
			for _, skillID := range boss.Skills {
				// Zero is a native positional placeholder, not a skill.  The
				// kick-bomb controller indexes its cooldown storage by the wire
				// list position, so disabling skill 10 still requires
				// {0, 11, 12}.  Preserve that slot exactly as CREATE_NPC_BOSS
				// does; the battle whitelist ignores zero below.
				if skillID > 0xffff {
					return prepared, fmt.Errorf("competitive Boss %d skill ID %d is outside the native uint16 field", boss.BossID, skillID)
				}
				skills = append(skills, uint16(skillID))
			}
			bossSkills[boss.BossID] = skills
		}
	}
	var sculptureBaseCells []match.CompetitiveSculptureBaseCell
	if objective == match.CompetitiveObjectiveSculpture {
		sculptureBaseCells = make([]match.CompetitiveSculptureBaseCell, len(selectedMap.ObjectiveCells))
		for index, cell := range selectedMap.ObjectiveCells {
			sculptureBaseCells[index] = match.CompetitiveSculptureBaseCell{Row: cell.Row, Column: cell.Col}
		}
	}
	if err = server.replaceCompetitiveBattle(session.CurrentGameID, selectedMap.ID, arbitratorID, projectedParticipants, match.CompetitiveRuleConfig{
		ConclusionPolicy:    conclusionPolicy,
		PlayerLifecycle:     playerLifecycle,
		Objective:           objective,
		TeamTopology:        teamTopology,
		SculptureBaseCells:  sculptureBaseCells,
		NativeHitLimit:      ruleSpec.NativePlayerHitLimit,
		BossEntityIDs:       bossEntityIDs,
		BossID:              activation.Candidate.ID,
		BossSkills:          bossSkills,
		InitialSceneItems:   initialSceneItems,
		BossSceneItems:      bossSceneItems,
		BossDeathItems:      bossDeathItems,
		GoldenPrincePetCard: goldenPrincePetCard,
		TeamCoinsDirect:     true,
		TeamCoinPool:        teamCoinPool,
		BossCoinPools:       bossCoinPools,
	}); err != nil {
		return prepared, err
	}
	server.initializeActivitySpawnPositions(gameData, selectedMap, roomSnapshot.Properties.UsesFreeRule())
	if bossEnabled {
		server.initializePetrification(gameData, selectedMap)
	}
	if selectedMap.UsesWorkbookItems(false) || selectedMap.NativeRule == 1 || selectedMap.NativeRule == 4 {
		if err = server.initializeWorkbookDelivery(gameData); err != nil {
			return prepared, err
		}
	}
	if len(projectedVirtualParticipants) != 0 {
		roomProjections, projectionErr := buildCompetitiveAIRoomProjections(roomSnapshot, projectedVirtualParticipants)
		if projectionErr != nil {
			return prepared, fmt.Errorf("competitive map %d virtual room projection: %w", selectedMap.ID, projectionErr)
		}
		prepared.competitiveAI, err = newLiveCompetitiveAIRuntime(
			session.RoomID, selectedMap, gameData, projectedParticipants,
			roomSnapshot.Properties.UsesFreeRule(), server.competitiveAIPolicy, server.config.CompetitiveAI.TickMS,
		)
		if err != nil {
			return prepared, fmt.Errorf("competitive map %d virtual runtime: %w", selectedMap.ID, err)
		}
		prepared.competitiveAI.roomProjections = roomProjections
	}
	if bossEnabled {
		prepared.startFollowUp, err = game.BuildLocalCreateNPCBossNotify(request, session.RoomID, server.nextGameDataSequence(), bossData)
		if err != nil {
			return prepared, err
		}
		prepared.startFollowUpResult = fmt.Sprintf("qqt_competitive_create_npc_boss_map_%d_candidate_%s_template_%s", selectedMap.ID, activation.Candidate.ID, activation.Candidate.Overlay.BossTemplate)
		if competitiveOverlayHasSceneCapability(activation.Candidate.Overlay, mapdata.CompetitiveBossSceneAirborneBombs) {
			if len(selectedMap.AirborneCells) == 0 {
				return prepared, fmt.Errorf("competitive Boss %q map %d has no static airborne cells", activation.Candidate.ID, selectedMap.ID)
			}
			prepared.competitiveAirborne = &competitiveAirborneSchedule{
				RoomID: session.RoomID, GameID: session.CurrentGameID, MapID: selectedMap.ID,
				ArbitratorID: arbitratorID, BossID: activation.Candidate.ID,
				Cells: append([]mapdata.CompetitiveCell(nil), selectedMap.AirborneCells...),
			}
		}
	}
	if activation.Active {
		if err = server.startSessionRoomMatchWithOptions(session, room, roomstate.StartValidationOptions{DeferCompetitiveTopology: true}); err != nil {
			return prepared, err
		}
	} else if len(projectedVirtualParticipants) != 0 {
		virtualTeamIDs := make([]byte, len(projectedVirtualParticipants))
		for index, participant := range projectedVirtualParticipants {
			virtualTeamIDs[index] = participant.TeamID
		}
		if err = server.startSessionRoomMatchWithOptions(session, room, roomstate.StartValidationOptions{VirtualCompetitiveTeamIDs: virtualTeamIDs}); err != nil {
			return prepared, err
		}
	} else if err = server.startSessionRoomMatch(session); err != nil {
		return prepared, err
	}
	var profiles map[uint32]game.PlayerProfile
	var consumeErr error
	if server.roomSupportsMatchStart(session) {
		prepared.commitEntry = func(owner *connectionSession) ([]inventoryAbsoluteRefresh, error) {
			profiles, err := server.consumeCompetitiveBossSummonItems(owner, activation)
			return competitiveBossInventoryRefreshes(activation, profiles), err
		}
	} else {
		profiles, consumeErr = server.consumeCompetitiveBossSummonItems(session, activation)
	}
	if consumeErr != nil {
		_, rollbackErr := server.worldState().CompleteMatch(sessionWorldUIN(session), session.CurrentGameID)
		if rollbackErr != nil {
			return prepared, fmt.Errorf("%v; rollback competitive match %d after summon debit failure: %w", consumeErr, session.CurrentGameID, rollbackErr)
		}
		return prepared, consumeErr
	}
	prepared.bossSummonRefreshes = competitiveBossInventoryRefreshes(activation, profiles)
	if roomSnapshot.Settings.RandomTeams {
		teams := make(map[uint16]byte, len(projectedParticipants))
		for _, player := range projectedParticipants {
			teams[player.PlayerID] = player.TeamID
		}
		if err = room.SetMatchTeams(session.CurrentGameID, teams); err != nil {
			_, _ = server.worldState().CompleteMatch(sessionWorldUIN(session), session.CurrentGameID)
			return prepared, err
		}
	}
	// Every start primes the native room/actor colour cache from the exact
	// GAME_BEGIN roster, including fixed teams and temporary Boss projections.
	prepared.teamChanges = server.gameBeginTeamNotifications(session, gameData.Players)
	session.CurrentMapID = selectedMap.ID
	server.projectRoomMatchFromLockedSession(session, session.RoomID, session.CurrentGameID, selectedMap.ID, nil)
	timeoutDuration, timeoutResultTimeMS := competitiveTimeoutTiming(selectedMap.RoundDurationMS(activation.Active))
	prepared.competitiveTimeout = &competitiveTimeoutSchedule{
		RoomID: session.RoomID, GameID: session.CurrentGameID,
		// Client.exe renders its countdown from native rule-vtable slot 9.
		// GAME_BEGIN.GameTime is not a universal four-minute deadline. The
		// scene clock starts at zero and consumes its first 3000 ms in ReadyGo,
		// so the configured duration is already the absolute settlement deadline.
		Duration: timeoutDuration, ResultTimeMS: timeoutResultTimeMS,
	}
	if bossEnabled {
		prepared.teamSteps = server.prepareTeamStepStage(session, gameData, bossEntityIDs)
	}
	roster := nativeCompetitiveRoster(projectedParticipants)
	var humans []contests.NativeDataPlayer
	for i, player := range projectedParticipants {
		if player.Source == match.CompetitiveParticipantHuman {
			humans = append(humans, roster[i])
		}
	}
	server.storeBlastWaves(session.CurrentGameID, server.matchBlastWaves(humans))
	prepared.nativeBegin = server.prepareNativeDataStage(session.RoomID, session.CurrentGameID, gameData, roster)
	prepared.followUpResult = fmt.Sprintf("qqt_competitive_game_begin_map_%d_family_%s", selectedMap.ID, selectedMap.Family)
	return prepared, nil
}
