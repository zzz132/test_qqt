package probe

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"qqtang/internal/game/mapdata"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/application"
	"qqtang/internal/server/persistence"
)

// The legacy UI has no extensible command schema. New UI controls use an
// explicitly reserved chat prefix over the existing authenticated connection.
// These commands are consumed here and never broadcast as public chat.
func (server *Server) handlePlayerFeatureCommand(session *connectionSession, packet []byte, content string, inRoom bool) (protocolMessageResult, bool) {
	command, recognized := normalizePlayerFeatureCommand(content)
	if !recognized {
		return protocolMessageResult{}, false
	}
	var response []byte
	var err error
	if inRoom {
		response, err = game.BuildLocalRoomChatResponse(packet, 0)
	} else {
		response, err = game.BuildLocalSectionChatResponse(packet, 0)
	}
	if err != nil {
		return protocolMessageResult{handled: true, result: "qqt_feature_response_failed"}, true
	}
	if args := strings.Fields(command); len(args) > 0 && args[0] == "inventory" {
		return server.handleInventoryPageCommand(session, packet, response, args, inRoom), true
	}
	if args := strings.Fields(command); len(args) > 0 && args[0] == "disconnect" {
		return server.handleDisconnectReady(session, response, args), true
	}
	if args := strings.Fields(command); len(args) > 0 && args[0] == "memorywindow" {
		if len(args) > 1 && args[1] == "v2" {
			return server.handleMemoryWindowV2Command(session, response, args), true
		}
		return server.handleMemoryWindowCommand(session, response, args), true
	}
	if args := strings.Fields(command); len(args) > 0 && args[0] == "integrity15" {
		return server.handleIntegrity15Command(session, response, args), true
	}
	if args := strings.Fields(command); len(args) > 0 && args[0] == "pve-damage" {
		return server.handleAdventureDamageCommand(session, response, args, inRoom), true
	}
	if args := strings.Fields(command); len(args) > 0 && args[0] == "pickup-cap" {
		return server.handlePickupCapCommand(session, response, args), true
	}
	if args := strings.Fields(command); len(args) > 0 && args[0] == "activities" {
		return server.handleActivitiesCommand(session, response, args), true
	}
	if args := strings.Fields(command); len(args) >= 2 && args[0] == "room-options" && (args[1] == "transfer" || args[1] == "owner-sync") {
		return server.handleRoomOwnerTransfer(session, response, args, inRoom), true
	}
	if args := strings.Fields(command); len(args) > 0 && args[0] == "petsell" {
		return server.handlePetCardSaleCommand(session, response, args, inRoom), true
	}
	if args := strings.Fields(command); len(args) > 0 && args[0] == "pve-difficulty" {
		return server.handleAdventureDifficultyCommand(session, response, args, inRoom), true
	}
	if args := strings.Fields(command); len(args) > 0 && args[0] == "pve-region" {
		return server.handleAdventureRegionCommand(session, response, args, inRoom), true
	}
	if args := strings.Fields(command); len(args) > 0 && args[0] == "room-previews" {
		return server.handleRoomPreviewCommand(session, response, args, inRoom), true
	}
	if args := strings.Fields(command); len(args) > 0 && args[0] == "seat-spawn" {
		// Older clients still request the retired room preview. Acknowledge it
		// without producing a label or showing a system chat message.
		return protocolMessageResult{handled: true, response: response, result: "qqt_seat_spawn_preview_retired"}, true
	}
	if args := strings.Fields(command); len(args) > 0 && args[0] == "room-signup" {
		return server.handleRoomSignupCommand(session, response, args, inRoom), true
	}
	if args := strings.Fields(command); len(args) > 0 && args[0] == "room-pet-sync" {
		return server.handleRoomPetSyncCommand(session, response, args, inRoom), true
	}
	if args := strings.Fields(command); len(args) > 0 && args[0] == "friend-track" {
		return server.handleFriendTrackCommand(session, response, args), true
	}
	if args := strings.Fields(command); len(args) > 0 && args[0] == "combine" {
		return server.handleCombineBatchCommand(session, packet, response, args), true
	}
	if args := strings.Fields(command); len(args) > 1 && args[0] == "purple" && args[1] == "buy" {
		return server.handlePurplePurchaseCommand(session, packet, response, args, inRoom), true
	}
	if args := strings.Fields(command); len(args) > 0 && args[0] == "blast-wave" {
		return server.handleBlastWaveCommand(session, response, args, inRoom), true
	}
	if command == "adventure-icons ready" {
		session.adventureIconsReady.Store(true)
		return protocolMessageResult{handled: true, response: response, result: "qqt_adventure_icons_ready"}, true
	}
	if args := strings.Fields(command); len(args) > 0 && args[0] == "today-adventure" {
		return server.handleTodayAdventureCommand(session, response, args), true
	}
	if args := strings.Fields(command); len(args) > 0 && args[0] == "today-competitive" {
		return server.handleTodayCompetitiveCommand(session, response, args), true
	}
	// The welcome notice uses a private acknowledgement, not a public feature
	// result. Consume it before the general command dispatcher sends chat text.
	if args := strings.Fields(command); len(args) > 0 && args[0] == "welcome-ack" {
		confirmed := len(args) == 2 && server.acknowledgeWelcomeNotice(session.UIN, args[1])
		return protocolMessageResult{handled: true, response: response,
			result: fmt.Sprintf("qqt_welcome_notice_ack_%t", confirmed)}, true
	}
	if args := strings.Fields(command); len(args) > 0 && args[0] == "staff-kick" {
		return server.handleStaffRoomKickCommand(session, packet, response, args, inRoom), true
	}
	if args := strings.Fields(command); len(args) > 0 && args[0] == "pve-tier" {
		syncState := len(args) == 2 && args[1] == "sync" && session != nil && session.UIN != 0
		var message string
		var points int64
		if syncState {
			session.adventureStateReady.Store(true)
			message, points = server.adventureTierSnapshot(session)
		} else {
			message = server.executeAdventureTierCommand(session, args)
		}
		uin := session.UIN
		return protocolMessageResult{handled: true, response: response, result: "qqt_adventure_tier", postResponse: func() {
			// Never put machine records in the chat of an unprepared client.
			server.sendChatNotifications([]*connectionSession{session}, "qqt_adventure_tier_state", func(template []byte) ([]byte, error) {
				if session.adventureStateReady.Load() {
					return game.BuildLocalRawSectionChatNotification(template, message)
				}
				return game.BuildLocalAcrossSectionChatNotification(template, game.AcrossSectionChatNotification{
					SourceUIN: uin, Nickname: "系统", Content: "探险档位请求已处理，请使用新版客户端查看服务器保存的档位。",
				})
			})
			if syncState {
				server.sendAdventureProgressToSession(session, uin, points, true)
			}
		}}, true
	}
	if args := strings.Fields(command); len(args) > 0 && args[0] == "screen" {
		return server.spectatorScreenCommandResult(session, response, args), true
	}
	if args := strings.Fields(command); len(args) > 0 && args[0] == "petrify" {
		return server.handlePetrificationCommand(session, response, args), true
	}
	if args := strings.Fields(command); len(args) > 0 && args[0] == "match-start" {
		return server.handleMatchStartCommand(session, response, args), true
	}
	if args := strings.Fields(command); len(args) > 0 && args[0] == "team-steps" {
		return server.handleTeamStepCommand(session, response, args), true
	}
	if args := strings.Fields(command); len(args) > 0 && args[0] == "events" {
		messages := server.executeContestCommand(session, args)
		return protocolMessageResult{handled: true, response: response, result: "qqt_event_command", postResponse: func() { server.sendContestMessages(session, messages) }}, true
	}
	// Only clients with the matching native receiver opt in; older clients keep
	// the across-section reply. Strip the transport option before validation.
	args := strings.Fields(command)
	if len(args) >= 2 && args[0] == "petcodex" && args[1] == "4" {
		raw := args[len(args)-1] == "raw"
		if raw {
			args = args[:len(args)-1]
		}
		messages := server.readPetCodexSnapshot(session, args, time.Now())
		uin := session.UIN
		return protocolMessageResult{handled: true, response: response, result: "qqt_pet_codex_snapshot", postResponse: func() {
			for _, message := range messages {
				value := message
				server.sendUINNotification(uin, "qqt_pet_codex_snapshot", func(template []byte) ([]byte, error) {
					if raw {
						return game.BuildLocalRawSectionChatNotification(template, fmt.Sprintf("QQT_PET_CODEX|%d|%s", uin, value))
					}
					return game.BuildLocalAcrossSectionChatNotification(template, game.AcrossSectionChatNotification{SourceUIN: uin, Nickname: "系统", Content: value})
				})
			}
		}}, true
	}
	rawCodex := len(args) == 4 && args[0] == "petcodex" && args[3] == "raw"
	if rawCodex {
		command = strings.Join(args[:3], " ")
	}
	message, after := server.executePlayerFeatureCommand(session, command)
	uin, roomID, playerID := session.UIN, session.RoomID, session.Profile.PlayerID
	codexReply := len(args) > 0 && args[0] == "petcodex"
	// Room state reaches clients through this human readable system line, e.g.
	// "房间设置：随机队友=开启；随机地图=关闭。".  A second machine readable
	// "QQT_ROOM_STATE:" line used to be pushed alongside it, but the retail client
	// draws room chat natively (it composes Win_SetColorText(...) itself and runs
	// it in a namespace Python cannot reach), so no client could consume or hide
	// it: players just saw a bogus "<host>说: QQT_ROOM_STATE: ..." chat line.
	// Only the readable form is sent now; uiRoom.py still parses both.
	return protocolMessageResult{handled: true, response: response, result: "qqt_player_feature", postResponse: func() {
		server.sendUINNotification(uin, "qqt_player_feature_result", func(template []byte) ([]byte, error) {
			if rawCodex {
				return game.BuildLocalRawSectionChatNotification(template, fmt.Sprintf("QQT_PET_CODEX|%d|%s", uin, message))
			}
			// The native room-chat namespace cannot reliably reach the Python
			// codex parser. Use its authenticated system callback in both scenes.
			if inRoom && roomID != 0 && !codexReply {
				return game.BuildLocalRoomChatNotification(template, game.RoomChatNotification{SourcePlayerID: game.RoomChatSystemSourcePlayerID, DestinationPlayerID: playerID, Content: message})
			}
			return game.BuildLocalAcrossSectionChatNotification(template, game.AcrossSectionChatNotification{SourceUIN: uin, Nickname: "系统", Content: message})
		})
		if after != nil {
			after()
		}
	}}, true
}

// Preserve the existing /qqt protocol, and accept the player-facing commands
// verbatim. Ordinary chat is never interpreted as a partial command.
func normalizePlayerFeatureCommand(content string) (string, bool) {
	content = strings.TrimSpace(content)
	if strings.HasPrefix(content, "/qqt ") {
		return strings.TrimSpace(strings.TrimPrefix(content, "/qqt ")), true
	}
	if content == "#pve" || strings.HasPrefix(content, "#pve ") {
		return "pve-tier " + strings.TrimSpace(strings.TrimPrefix(content, "#pve")), true
	}
	aliases := map[string]string{
		"查询房间设置": "room-options",
		"开启随机队友": "random-teams on", "关闭随机队友": "random-teams off",
		"开启随机地图": "random-map on", "关闭随机地图": "random-map off",
		"抢包山随机地图": "random-map 3", "英雄传说随机地图": "random-map 6",
		"机械世界随机地图": "random-map 7", "糖客战随机地图": "random-map 13",
	}
	command, ok := aliases[strings.TrimPrefix(content, "/")]
	return command, ok
}

func roomOptionsMessage(settings roomstate.MatchSettings) string {
	teams := "关闭"
	if settings.RandomTeams {
		teams = "开启"
	}
	mapMode := "关闭"
	if settings.Map.Kind == roomstate.MapSelectionRandom {
		switch {
		case settings.RandomCompetitivePool:
			mapMode = "混合"
		case settings.GameType == roomstate.GameTypeAdventure:
			mapMode = "探险"
		case settings.CompetitiveMode == 0:
			mapMode = "原生随机"
		case settings.CompetitiveMode == 3:
			mapMode = "抢包山"
		case settings.CompetitiveMode == 6:
			mapMode = "英雄传说"
		case settings.CompetitiveMode == 7:
			mapMode = "机械世界"
		case settings.CompetitiveMode == 13:
			mapMode = "糖客战"
		default:
			mapMode = fmt.Sprintf("模式%d", settings.CompetitiveMode)
		}
	}
	return "房间设置：随机队友=" + teams + "；随机地图=" + mapMode + "。"
}

func featureUint(value string, bits int) (uint32, error) {
	n, err := strconv.ParseUint(value, 10, bits)
	if err != nil || n == 0 {
		return 0, fmt.Errorf("expected positive integer")
	}
	return uint32(n), nil
}

// Retain the previous client's acquisition-only reply. The new UI explicitly
// requests protocol 2, with bounded pages that fit the native 500-byte slot.
func formatSPetCodex(entries []persistence.SPetCodexEntry) string {
	var message strings.Builder
	message.WriteString("宠物图鉴|")
	for index, pet := range entries {
		if index != 0 {
			message.WriteByte(';')
		}
		state := 0
		if pet.Acquired {
			state = 1
		}
		fmt.Fprintf(&message, "%d,%s,%d", pet.CardItemID, pet.Name, state)
	}
	return message.String()
}

const petCodexPageSize = 12

func formatPetCodexPage(entries []persistence.PetCodexEntry, page, version int, snapshot persistence.PetCodexDailySnapshot) (string, error) {
	if page < 0 || page*petCodexPageSize >= len(entries) {
		return "", fmt.Errorf("invalid pet codex page")
	}
	if version != 2 && version != 3 {
		return "", fmt.Errorf("invalid pet codex version")
	}
	var message strings.Builder
	fmt.Fprintf(&message, "宠物图鉴|%d,%d,%d,%d,%d,%d,%d,%d,%d|", version, page, len(entries), snapshot.ActivatedCount,
		snapshot.PointBPS, snapshot.CourageBPS, snapshot.MoneyBPS, snapshot.IntimacyBPS, snapshot.MaterialBPS)
	end := (page + 1) * petCodexPageSize
	if end > len(entries) {
		end = len(entries)
	}
	for index, entry := range entries[page*petCodexPageSize : end] {
		if index != 0 {
			message.WriteByte(';')
		}
		state := 0
		if entry.Acquired {
			state = 1
		}
		if entry.Activated {
			state = 2
		} else if entry.Pending && version == 3 {
			state = 3
		}
		fmt.Fprintf(&message, "%d,%d", entry.CardItemID, state)
	}
	return message.String(), nil
}

func (server *Server) executePlayerFeatureCommand(session *connectionSession, content string) (string, func()) {
	if session == nil || session.UIN == 0 {
		return "请先登录。", nil
	}
	args := strings.Fields(content)
	if len(args) == 0 {
		return "请选择功能。", nil
	}
	ctx := context.Background()
	switch args[0] {
	case "effect-test":
		return server.executeLocalEffectTest(session, args)
	case "newbie":
		return server.executeNewbieCommand(session, args)
	case "petcodex":
		if server.playerStore == nil {
			return "宠物图鉴暂不可用。", nil
		}
		if len(args) != 1 {
			if len(args) != 3 || (args[1] != "2" && args[1] != "3") {
				return "宠物图鉴读取失败：查询格式无效。", nil
			}
			page, err := strconv.ParseUint(args[2], 10, 16)
			if err != nil {
				return "宠物图鉴读取失败：页码无效。", nil
			}
			now := time.Now()
			entries, err := server.playerStore.ListPetCodexAt(ctx, session.UIN, now)
			if err != nil {
				return "宠物图鉴读取失败，请稍后重试。", nil
			}
			snapshot, err := server.playerStore.PetCodexDailySnapshotAt(ctx, session.UIN, now)
			if err != nil {
				return "宠物图鉴读取失败，请稍后重试。", nil
			}
			version, _ := strconv.Atoi(args[1])
			message, err := formatPetCodexPage(entries, int(page), version, snapshot)
			if err != nil {
				return "宠物图鉴读取失败：页码无效。", nil
			}
			return message, nil
		}
		entries, err := server.playerStore.ListSPetCodex(ctx, session.UIN)
		if err != nil {
			return "宠物图鉴读取失败，请稍后重试。", nil
		}
		return formatSPetCodex(entries), nil
	case "room-options":
		state, err := server.sessionRoom(session)
		if err != nil {
			return "请先进入房间。", nil
		}
		if state.Snapshot().Settings.GameType == roomstate.GameTypeAdventure {
			return "探险房间不再提供扩展房间功能；竞技房保留。", nil
		}
		return roomOptionsMessage(state.Snapshot().Settings), nil
	case "patrol":
		parts := strings.SplitN(content, " ", 5)
		if len(parts) < 2 {
			return "巡查命令：locate/watch/warn/mute/ban/kick/dissolve/announce。", nil
		}
		if parts[1] != "watch" && parts[1] != "locate" {
			if _, err := server.patrolAuthority(session.UIN); err != nil {
				return err.Error(), nil
			}
		}
		switch parts[1] {
		case "locate":
			return server.patrolLocatePlayer(session, parts), nil
		case "watch":
			watchRoom := uint16(0)
			if len(parts) >= 3 {
				if value, err := featureUint(parts[2], 16); err == nil {
					watchRoom = uint16(value)
				}
			}
			watchRejected := func(reason, message string) string {
				server.log(logEvent{Level: "warn", Event: "patrol_event_watch_rejected", AccountID: fmt.Sprint(session.UIN), RoomID: fmt.Sprint(watchRoom), Result: "rejected", RejectReason: reason})
				return message
			}
			authority, err := server.patrolWatchAuthority(session.UIN)
			if err != nil {
				return watchRejected("permission_denied", err.Error()), nil
			}
			if len(parts) < 3 {
				return watchRejected("invalid_request", "用法：/qqt patrol watch <房间号|off>"), nil
			}
			if parts[2] == "off" {
				watched := uint16(session.spectatingRoomID.Load())
				session.spectatingRoomID.Store(0)
				if watched != 0 {
					_ = server.playerStore.RecordPatrolAction(ctx, persistence.ModerationAction{ActorUIN: session.UIN, ActorAuthority: authority, Action: "spectator_leave", RoomID: watched, Reason: "结束只读旁观"})
					server.log(logEvent{Level: "info", Event: "patrol_event_watch_ended", AccountID: fmt.Sprint(session.UIN), RoomID: fmt.Sprint(watched), Result: "ended"})
				}
				return "已退出巡查旁观。", nil
			}
			if session.RoomID != 0 || session.CurrentGameID != 0 {
				return watchRejected("viewer_in_room", "请先退出自己的房间和对局，再进入巡查旁观。"), nil
			}
			roomID, err := featureUint(parts[2], 16)
			if err != nil || roomID == 0 {
				return watchRejected("invalid_room_id", "房间号无效。"), nil
			}
			state, ok := server.worldState().Room(uint16(roomID))
			// Passwords and seat availability govern joining as a player. An
			// authorized patrol subscription remains read-only even in a locked,
			// full room, so it must not call the ordinary room-entry gate.
			if !ok {
				return watchRejected("room_missing", "该房间不存在，请重新查询玩家当前房间。"), nil
			}
			if state.Snapshot().Phase == roomstate.PhasePreparing {
				return watchRejected("room_not_in_match", "只能旁观已经开局的房间。"), nil
			}
			session.spectatingRoomID.Store(roomID)
			if err := server.playerStore.RecordPatrolAction(ctx, persistence.ModerationAction{ActorUIN: session.UIN, ActorAuthority: authority, Action: "spectator_join", RoomID: uint16(roomID), Reason: "订阅房间聊天和对局事件；不代表收到实时画面"}); err != nil {
				session.spectatingRoomID.Store(0)
				return watchRejected("audit_failed", "旁观记录失败："+err.Error()), nil
			}
			server.log(logEvent{Level: "info", Event: "patrol_event_watch_subscribed", AccountID: fmt.Sprint(session.UIN), RoomID: fmt.Sprint(roomID), Result: "event_subscription_only"})
			return fmt.Sprintf("已进入[%d]号房间的只读巡查旁观：不占座、不能操作，可接收房间聊天和对局事件。", roomID), nil
		case "warn":
			if len(parts) < 4 {
				return "用法：/qqt patrol warn <账号> <原因>", nil
			}
			target, err := featureUint(parts[2], 32)
			if err != nil {
				return "目标账号无效。", nil
			}
			return server.patrolWarn(session, target, strings.Join(parts[3:], " "))
		case "mute":
			if len(parts) < 5 {
				return "用法：/qqt patrol mute <账号> <小时，最多12> <原因>", nil
			}
			target, err := featureUint(parts[2], 32)
			hours, hoursErr := strconv.ParseFloat(parts[3], 64)
			if err != nil || hoursErr != nil {
				return "目标账号或禁言时长无效。", nil
			}
			return server.patrolMute(session, target, hours, parts[4])
		case "ban":
			if len(parts) < 5 {
				return "用法：/qqt patrol ban <账号> <1-7天|permanent> <原因>", nil
			}
			target, err := featureUint(parts[2], 32)
			if err != nil {
				return "目标账号无效。", nil
			}
			if parts[3] == "permanent" {
				return server.patrolBan(session, target, 0, true, parts[4])
			}
			days, daysErr := strconv.Atoi(parts[3])
			if daysErr != nil || days <= 0 {
				return "临时封禁天数无效。", nil
			}
			return server.patrolBan(session, target, days, false, parts[4])
		case "kick":
			if len(parts) < 5 {
				return "用法：/qqt patrol kick <房间号> <账号> <原因>", nil
			}
			roomID, e1 := featureUint(parts[2], 16)
			target, e2 := featureUint(parts[3], 32)
			if e1 != nil || e2 != nil {
				return "房间号或目标账号无效。", nil
			}
			return server.patrolKick(session, uint16(roomID), target, parts[4])
		case "dissolve":
			if len(parts) < 4 {
				return "用法：/qqt patrol dissolve <房间号> <原因>", nil
			}
			roomID, err := featureUint(parts[2], 16)
			if err != nil {
				return "房间号无效。", nil
			}
			return server.patrolDissolve(session, uint16(roomID), strings.Join(parts[3:], " "))
		case "announce":
			announcement := strings.TrimSpace(strings.TrimPrefix(content, "patrol announce"))
			return server.patrolAnnouncement(session, announcement)
		default:
			return "未知巡查命令。", nil
		}
	case "random-teams", "random-map":
		if len(args) != 2 {
			return "房间选项参数不正确。", nil
		}
		state, err := server.sessionRoom(session)
		if err != nil {
			return "请先进入房间。", nil
		}
		snapshot := state.Snapshot()
		if snapshot.OwnerID != session.Profile.PlayerID || snapshot.Phase != roomstate.PhasePreparing {
			return "只有房主可以在准备阶段更改设置。", nil
		}
		category, _ := snapshot.Settings.GameType.Category()
		if category == roomstate.CategoryAdventure {
			return "探险房间不再提供扩展房间功能；竞技房保留。", nil
		}
		settings := snapshot.Settings
		message := ""
		if args[0] == "random-teams" {
			if category != roomstate.CategoryCompetitive {
				return "随机队友用于竞技房间。", nil
			}
			if args[1] != "on" && args[1] != "off" {
				return "随机队友设置无效。", nil
			}
			settings.RandomTeams = args[1] == "on"
			message = "随机队友已关闭。"
			if settings.RandomTeams {
				message = "随机队友已开启：开局时随机平分两队。"
			}
		} else {
			settings.RandomCompetitivePool = false
			if category == roomstate.CategoryAdventure {
				if args[1] != "adventure" {
					return "探险房间请选择探险随机。", nil
				}
				settings.CompetitiveMode = 0
				message = "探险随机地图已开启。"
			} else if category == roomstate.CategoryCompetitive {
				if args[1] == "on" {
					settings.CompetitiveMode = 0
					settings.RandomCompetitivePool = true
					message = "随机地图已开启：当前竞技场所有可用模式和地图，每次开局重新抽取。"
				} else if args[1] == "off" {
					if snapshot.Settings.Map.Kind == roomstate.MapSelectionRandom {
						selected, err := server.resolveSessionCompetitiveMap(session, len(snapshot.Members))
						if err != nil {
							return "请手动选择一张地图，即可关闭随机地图。", nil
						}
						settings.Map = roomstate.FixedMapSelection(selected.ID)
						settings.CompetitiveMode = byte(selected.NativeRule)
						settings.PlayerLimit = selected.PlayerLimit
					}
					message = "随机地图已关闭，已固定当前地图。"
				} else {
					mode, parseErr := featureUint(args[1], 8)
					if parseErr != nil {
						return "竞技房间请选择对应的竞技模式。", nil
					}
					if _, ok := mapdata.LookupCompetitiveRuleByNativeID(mode); !ok {
						return "该竞技模式不存在。", nil
					}
					settings.CompetitiveMode = byte(mode)
					message = "已启用该模式的随机地图，每次开局重新抽取。"
				}
			} else {
				return "聊天房不支持随机战斗地图。", nil
			}
			if args[1] != "off" {
				settings.Map = roomstate.RandomMapSelection()
				settings.PlayerLimit = 0
				settings.ContinueID = 0
			}
		}
		if _, err := server.worldState().UpdateMatchSettings(sessionWorldUIN(session), settings); err != nil {
			return "房间设置失败，请重新确认房间状态。", nil
		}
		message = roomOptionsMessage(settings) + message
		roomID, sectionID := session.RoomID, session.Profile.SectionID
		return message, func() {
			if args[0] == "random-map" {
				// A command selection has no native map-dialog response to update
				// the owner's UI, so include the owner in this notification too.
				server.broadcastRoomNotification(roomID, 0, "qqt_random_map_selected", func(template []byte) ([]byte, error) {
					mapID := uint16(0)
					if settings.Map.Kind == roomstate.MapSelectionFixed {
						mapID = uint16(settings.Map.MapID)
					}
					return game.BuildLocalModifyRoomInfoNotification(template, roomID, mapID, byte(settings.GameType), 0)
				})
			}
			server.broadcastRoomNotification(roomID, session.UIN, "qqt_room_feature_changed", func(template []byte) ([]byte, error) {
				return game.BuildLocalRoomChatNotification(template, game.RoomChatNotification{SourcePlayerID: game.RoomChatSystemSourcePlayerID, Content: message})
			})
			server.broadcastRoomLobbyMutation(sectionID, roomID, false, "qqt_room_feature_lobby")
		}
	case "remark":
		parts := strings.SplitN(content, " ", 3)
		if len(parts) < 2 || server.playerStore == nil {
			return "请选择好友并输入备注。", nil
		}
		target, err := featureUint(parts[1], 32)
		if err != nil {
			return "好友账号无效。", nil
		}
		remark := ""
		if len(parts) == 3 {
			remark = parts[2]
		}
		if err := server.playerStore.SetFriendRemark(ctx, session.UIN, target, remark); err != nil {
			return "备注保存失败：仅能备注自己的好友，最多19字节（约9个汉字）。", nil
		}
		owner := session.UIN
		return "好友备注已保存；清空备注可恢复原昵称。", func() {
			update, err := server.friendUpdateProjection(owner, target, nil)
			if err == nil {
				server.sendUINNotification(owner, "qqt_friend_remark", func(template []byte) ([]byte, error) {
					return game.BuildLocalFriendUpdateNotification(template, update)
				})
			}
		}
	case "buy":
		if len(args) != 3 {
			return "请输入商品编号和购买份数。", nil
		}
		commodity, e1 := featureUint(args[1], 32)
		quantity, e2 := featureUint(args[2], 32)
		if e1 != nil || e2 != nil {
			return "购买份数必须为正整数。", nil
		}
		players, err := server.players()
		if err != nil {
			return "购买服务暂不可用。", nil
		}
		purchase, err := players.PurchaseCommodityQuantity(ctx, session.UIN, server.shopCatalog, commodity, application.PaymentGameMoney, false, quantity)
		if err != nil {
			return "购买失败：数量过大或该装备不支持批量购买。", nil
		}
		if purchase.Status != application.PurchaseSuccess {
			return purchase.Message, nil
		}
		session.replaceProfile(purchase.Profile)
		server.syncPrimarySessionProfile(session, session.UIN, purchase.Profile)
		item, _ := inventoryItemByID(purchase.Profile.Inventory, purchase.Product.ItemID)
		uin := session.UIN
		return fmt.Sprintf("购买成功：%d份，共%d件，扣除%d糖币，剩余%d。", quantity, purchase.Product.Quantity, purchase.Product.SugarPrice, purchase.BalanceLeft), func() {
			server.sendUINNotification(uin, "qqt_bulk_purchase_balance", func(template []byte) ([]byte, error) {
				return game.BuildLocalGameMoneyNotificationFromRequest(template, game.GameMoneyNotification{
					ResultID: 0, MoneyType: 0, Money: purchase.BalanceLeft, UIN: uin,
				})
			})
			server.sendPrimaryInventoryItemRefresh(uin, commodity, item)
		}
	case "vip":
		if len(args) != 3 || args[1] != "use" || session.CurrentGameID != 0 || server.accountContestActive(session.UIN) {
			return "请在对局外使用VIP卡。", nil
		}
		id, err := featureUint(args[2], 16)
		if err != nil {
			return "无效的VIP卡编号。", nil
		}
		players, err := server.players()
		if err != nil {
			return "背包服务暂不可用。", nil
		}
		profile, changed, expiry, err := players.ActivateVIPCard(ctx, session.UIN, uint16(id), time.Now())
		if err != nil {
			switch {
			case errors.Is(err, persistence.ErrVIPAlreadyActive):
				return "VIP卡未使用：VIP仍在生效，请到期后再使用，卡片未消耗。", nil
			case errors.Is(err, persistence.ErrInvalidVIPCard):
				return "VIP卡未使用：请选择VIP 1日卡、3日卡或7日卡。", nil
			case errors.Is(err, persistence.ErrInventoryItemMissing):
				return "VIP卡未使用：背包中没有这张卡，请刷新背包。", nil
			case errors.Is(err, persistence.ErrInventoryKindLimitReached):
				return "VIP卡未使用：背包种类已满，请整理背包后重试，卡片未消耗。", nil
			default:
				return "VIP卡暂时无法使用，请稍后重试。", nil
			}
		}
		session.replaceProfile(profile)
		server.syncPrimarySessionProfile(session, session.UIN, profile)
		uin := session.UIN
		return fmt.Sprintf("VIP已激活，有效期至%s。", expiry.In(time.Local).Format("2006-01-02 15:04")), func() {
			server.sendPrimaryInventoryItemsRefresh(uin, 0, changed)
		}
	case "card":
		if len(args) != 3 || args[1] != "use" || session.CurrentGameID != 0 || server.accountContestActive(session.UIN) {
			return "请在对局外使用天书或爱情卡。", nil
		}
		id, err := featureUint(args[2], 16)
		if err != nil {
			return "无效的道具编号。", nil
		}
		players, err := server.players()
		if err != nil {
			return "背包服务暂不可用。", nil
		}
		profile, changed, expiry, err := players.ActivateTimedCard(ctx, session.UIN, uint16(id), time.Now())
		if err != nil {
			return "使用失败：没有该道具，或同类效果仍在生效。", nil
		}
		session.replaceProfile(profile)
		server.syncPrimarySessionProfile(session, session.UIN, profile)
		uin := session.UIN
		return fmt.Sprintf("道具已使用，效果持续至%s。", expiry.In(time.Local).Format("2006-01-02 15:04")), func() {
			server.sendPrimaryInventoryItemsRefresh(uin, 0, changed)
		}
	case "purple":
		if len(args) != 4 || args[1] != "use" || session.CurrentGameID != 0 || server.accountContestActive(session.UIN) {
			return "请在对局外使用紫钻卡。", nil
		}
		id, err := featureUint(args[2], 16)
		if err != nil || len(args[3]) != 32 {
			return "紫钻卡使用失败：请求无效，未消耗卡片。", nil
		}
		if _, err = hex.DecodeString(args[3]); err != nil {
			return "紫钻卡使用失败：请求编号无效，未消耗卡片。", nil
		}
		players, err := server.players()
		if err != nil {
			return "背包服务暂不可用。", nil
		}
		profile, receipt, changed, err := players.ActivatePurpleDiamondCard(ctx, session.UIN, uint16(id), args[3], time.Now())
		if err != nil {
			switch {
			case errors.Is(err, persistence.ErrPurpleCardInvalid):
				return "紫钻卡使用失败：请求无效，未消耗卡片。", nil
			case errors.Is(err, persistence.ErrInventoryItemMissing):
				return "紫钻卡未使用：背包中没有这张卡，请刷新背包。", nil
			default:
				return "紫钻卡暂时无法使用，请稍后重试。", nil
			}
		}
		session.replaceProfile(profile)
		server.syncPrimarySessionProfile(session, session.UIN, profile)
		uin := session.UIN
		state := "紫钻已续期"
		if receipt.Replayed {
			state = "原请求已确认，紫钻有效期"
		}
		expiry := time.Unix(receipt.ExpiresUnix, 0).In(time.Local).Format("2006-01-02 15:04")
		return fmt.Sprintf("%s至%s，背包剩余%d张。", state, expiry, receipt.Remaining), func() {
			server.sendPrimaryInventoryItemsRefresh(uin, 0, changed)
			server.scheduleCommittedCurrencyRefresh(uin)
		}
	case "discard":
		if len(args) != 4 || args[3] != "confirm" {
			return "删除不可恢复，请确认物品与数量后再提交。", nil
		}
		if session.CurrentGameID != 0 {
			return "请结束对局后再删除背包物品。", nil
		}
		id, e1 := featureUint(args[1], 16)
		quantity, e2 := featureUint(args[2], 32)
		if e1 != nil || e2 != nil {
			return "物品编号和数量必须为正整数。", nil
		}
		players, err := server.players()
		if err != nil {
			return "背包服务暂不可用。", nil
		}
		profile, changed, err := players.ExchangeInventoryItems(ctx, session.UIN, []persistence.InventoryConsumption{{UIN: session.UIN, ItemID: uint16(id), Quantity: quantity}}, nil)
		if err != nil {
			return "删除失败：物品不存在或数量不足。", nil
		}
		session.replaceProfile(profile)
		server.syncPrimarySessionProfile(session, session.UIN, profile)
		uin := session.UIN
		return fmt.Sprintf("已删除物品%d，共%d件。", id, quantity), func() { server.sendPrimaryInventoryItemsRefresh(uin, 0, changed) }
	default:
		return "未知功能，请更新客户端。", nil
	}
}
