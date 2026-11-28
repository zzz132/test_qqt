package probe

import (
	"context"
	"fmt"
	"time"

	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

// roomChatNickname resolves the name the sender's own client renders the room
// line with. The profile is authoritative because the native widget skips the
// prefix by the local player's name; the lobby presence is only a fallback for
// profiles whose nickname was never filled in.
func (server *Server) roomChatNickname(session *connectionSession) string {
	if session == nil {
		return ""
	}
	if session.Profile.Nickname != "" {
		return session.Profile.Nickname
	}
	if server == nil || server.world == nil {
		return ""
	}
	presence, err := server.worldState().LobbyPresence(sessionWorldUIN(session), session.Profile.SectionID)
	if err != nil {
		return ""
	}
	return presence.Nickname
}

func (server *Server) handleChatMessage(session *connectionSession, connectionID string, data []byte) protocolMessageResult {
	inspection, err := game.InspectLocalPacket(data)
	if err != nil {
		return protocolMessageResult{}
	}
	// 网管/巡查的禁言（"关闭聊天"）是账号级状态，先于任何聊天分支拦截：被禁言账号
	// 的大厅发言、房间发言与跨区私聊全部丢弃，只回一条私人提示，原文不会进入任
	// 何广播；被禁言期间也不能用小喇叭。
	if inspection.Command == game.RoomChatCommand ||
		inspection.Command == game.SectionChatCommand ||
		inspection.Command == game.ChatAcrossSectionCommand {
		tracking := false
		// Private controls never broadcast; speech muting must not disable the
		// legacy client's spectator publisher. Ordinary chat stays muted.
		if inspection.Command == game.RoomChatCommand {
			if request, err := game.DecodeLocalRoomChatRequest(data); err == nil {
				tracking = isMatchSceneControl(request.Content) || isFriendTrackCommand(request.Content) || isAdventureIconsHello(request.Content) || isSpectatorTransportControl(request.Content) || isRoomSignupCommand(request.Content) || isAdventureDifficultyCommand(request.Content) || isAdventureRegionCommand(request.Content) || isRoomPetSyncCommand(request.Content) || isRoomOwnerTransferCommand(request.Content) || isIntegrity15Command(request.Content)
			}
		} else if inspection.Command == game.SectionChatCommand {
			if request, err := game.DecodeLocalSectionChatRequest(data); err == nil {
				tracking = request.DestinationPlayerUIN == game.SectionChatPublicUIN &&
					request.DestinationPlayerID == game.SectionChatBroadcastPlayerID && (isMatchSceneControl(request.Content) || isFriendTrackCommand(request.Content) || isAdventureIconsHello(request.Content) || isCombineBatchCommand(request.Content) || isSpectatorTransportControl(request.Content) || isRoomPreviewCommand(request.Content) || isIntegrity15Command(request.Content))
			}
		} else if inspection.Command == game.ChatAcrossSectionCommand {
			if request, err := game.DecodeLocalAcrossSectionChatRequest(data); err == nil {
				// Consume internal controls before speech muting and the native
				// success response can turn them into visible private messages.
				if result, handled := server.handlePrivateFeatureControl(session, data, request); handled {
					return result
				}
			}
		}
		if status := server.muteStatusForSession(session); status.Active && !tracking {
			return server.rejectMutedChat(session, connectionID, inspection.Command, status)
		}
	}
	switch inspection.Command {
	case game.RoomChatCommand:
		request, decodeErr := game.DecodeLocalRoomChatRequest(data)
		if decodeErr != nil {
			return server.rejectedChat(connectionID, inspection.Command, decodeErr)
		}
		if session.RoomID == 0 {
			return server.rejectedChat(connectionID, inspection.Command, fmt.Errorf("sender is not in a room"))
		}
		if result, handled := server.handlePlayerFeatureCommand(session, data, request.Content, true); handled {
			return result
		}
		if message, muted := server.manualMuteMessage(session.UIN); muted {
			return server.mutedChatResult(session, data, true, message)
		}
		if session.Profile.Nickname == "" {
			return server.rejectedChat(connectionID, inspection.Command, fmt.Errorf("sender UIN %d has no nickname", session.UIN))
		}
		request.Content = server.filterChat(request.Content)
		response, responseErr := game.BuildLocalRoomChatResponse(data, 0)
		if responseErr != nil {
			return server.rejectedChat(connectionID, inspection.Command, responseErr)
		}
		notification := game.RoomChatNotification{
			SourcePlayerID: session.Profile.PlayerID, DestinationPlayerID: request.DestinationPlayerID,
			Nickname: session.Profile.Nickname, Content: request.Content,
		}
		courage := session.Profile.GameInfo.ExtPoint
		audience := server.adventureChatAudience()
		adventure := false
		if state, err := server.sessionRoom(session); err == nil {
			adventure = state.Snapshot().Settings.GameType == 2
		}
		return protocolMessageResult{
			handled: true, response: response, result: "qqt_room_chat",
			postResponse: func() {
				// The native chat widget is populated by the content-bearing chat
				// notification, not by the two-byte request result. Echo the accepted
				// message to its sender as well as every peer in the room.
				server.sendUINNotification(session.UIN, "qqt_room_chat_self", func(recipient []byte) ([]byte, error) {
					return audience.buildRoom(recipient, notification, courage, adventure)
				})
				server.broadcastRoomNotification(session.RoomID, session.UIN, "qqt_room_chat_peer", func(recipient []byte) ([]byte, error) {
					return audience.buildRoom(recipient, notification, courage, adventure)
				})
			},
		}
	case game.SectionChatCommand:
		request, decodeErr := game.DecodeLocalSectionChatRequest(data)
		if decodeErr != nil {
			return server.rejectedChat(connectionID, inspection.Command, decodeErr)
		}
		uin := sessionWorldUIN(session)
		sectionID := session.Profile.SectionID
		if uin == 0 || sectionID == 0 {
			return server.rejectedChat(connectionID, inspection.Command, fmt.Errorf("sender has no section"))
		}
		presence, presenceErr := server.worldState().LobbyPresence(uin, sectionID)
		if presenceErr != nil {
			return server.rejectedChat(connectionID, inspection.Command, presenceErr)
		}
		if presence.Nickname == "" {
			return server.rejectedChat(connectionID, inspection.Command, fmt.Errorf("sender UIN %d has no authoritative lobby nickname", uin))
		}
		if request.DestinationPlayerUIN == game.SectionChatPublicUIN && request.DestinationPlayerID == game.SectionChatBroadcastPlayerID {
			if result, handled := server.handlePlayerFeatureCommand(session, data, request.Content, false); handled {
				return result
			}
		}
		if message, muted := server.manualMuteMessage(uin); muted {
			return server.mutedChatResult(session, data, false, message)
		}
		if request.DestinationPlayerID != game.SectionChatBroadcastPlayerID {
			return server.rejectedChat(connectionID, inspection.Command, fmt.Errorf(
				"section chat selector player ID is %d, want %d", request.DestinationPlayerID, game.SectionChatBroadcastPlayerID,
			))
		}
		bugle := request.DestinationPlayerUIN == game.SectionChatSmallBugleUIN
		if request.DestinationPlayerUIN != game.SectionChatPublicUIN && !bugle {
			return server.rejectedChat(connectionID, inspection.Command, fmt.Errorf(
				"unknown section chat selector UIN %d", request.DestinationPlayerUIN,
			))
		}
		request.Content = server.filterChat(request.Content)
		response, responseErr := game.BuildLocalSectionChatResponse(data, 0)
		if responseErr != nil {
			return server.rejectedChat(connectionID, inspection.Command, responseErr)
		}

		// 巡查/网管前台命令：section 聊天输入 "/解散房间 <房间号>" 触发与 GM
		// 后台一致的强制解散。识别后立即执行并私聊回执，命令文本不会进入普通
		// 聊天广播；非巡查身份输入则静默拒绝。
		if roomID, ok := parseStaffDissolveRoomCommand(request.Content); ok {
			if !staffCanKickAnyone(session.Profile.Identity) {
				return server.rejectedChat(connectionID, inspection.Command, fmt.Errorf("dissolve command requires a patrol or game-master identity"))
			}
			// 以巡查本人名义广播原版公告："[巡查]名字说: [N]号房间被巡查员强制解散！"
			removed, derr := server.DissolveRoomByStaffAs(roomID, session)
			reply := fmt.Sprintf("已强制解散 %d 号房间，请回 %d 人。", roomID, removed)
			if derr != nil {
				reply = "解散房间失败：" + derr.Error()
			}
			roomIDForLog := roomID
			return protocolMessageResult{
				handled: true, response: response, result: "qqt_staff_dissolve_room",
				postResponse: func() {
					server.staffDissolveReply(session, reply)
					server.log(logEvent{
						Level: "info", Event: "staff_dissolve_room_command", ConnectionID: connectionID,
						AccountID: fmt.Sprint(uin), RoomID: fmt.Sprint(roomIDForLog), Result: fmt.Sprintf("removed_%d", removed),
						ErrorContext: errorContextText(derr),
					})
				},
			}
		}

		// 巡查/网管前台命令：" /禁言 <UIN> [小时|永久] [原因]" 对辱骂、刷屏的玩家执
		// 行"关闭聊天"（最长 12 小时，与原版网管规则一致），"/解禁 <UIN>" 解除。
		// 结果以客户端自带的原生措辞向全服公告，命令文本不会进入普通聊天广播。
		staffMute, isMuteCommand := parseStaffMuteCommand(request.Content)
		if !isMuteCommand {
			if targetUIN, ok := parseStaffUnmuteCommand(request.Content); ok {
				staffMute, isMuteCommand = staffMuteRequest{TargetUIN: targetUIN}, true
			}
		}
		if isMuteCommand {
			if !staffCanModerateChat(session.Profile.Identity) {
				return server.rejectedChat(connectionID, inspection.Command, fmt.Errorf("mute command requires a patrol or game-master identity"))
			}
			reply, muteErr := server.runStaffMuteCommand(staffMute, session)
			return protocolMessageResult{
				handled: true, response: response, result: "qqt_staff_mute",
				postResponse: func() {
					server.staffPrivateNotice(session, reply)
					server.log(logEvent{
						Level: "info", Event: "staff_mute_command", ConnectionID: connectionID,
						AccountID:    fmt.Sprint(uin),
						Result:       fmt.Sprintf("target_%d_hours_%d", staffMute.TargetUIN, staffMute.Hours),
						ErrorContext: errorContextText(muteErr),
					})
				},
			}
		}

		// 巡查/网管前台命令：" /拉黑 <UIN> [天] [原因]" 执行较重的"服务器踢出 + 限时
		// 封禁登录"（默认 7 天，上限 30 天；不提供永久封），"/解除拉黑 <UIN>"、
		// "/解封 <UIN>" 提前解封。目标立即被踢下线，并先收到客户端原生的提示。
		staffBan, isBanCommand := parseStaffBanCommand(request.Content)
		if !isBanCommand {
			if targetUIN, ok := parseStaffUnbanCommand(request.Content); ok {
				staffBan, isBanCommand = staffBanRequest{TargetUIN: targetUIN}, true
			}
		}
		if isBanCommand {
			if !staffCanModerateChat(session.Profile.Identity) {
				return server.rejectedChat(connectionID, inspection.Command, fmt.Errorf("ban command requires a patrol or game-master identity"))
			}
			reply, banErr := server.runStaffBanCommand(staffBan, session)
			return protocolMessageResult{
				handled: true, response: response, result: "qqt_staff_ban",
				postResponse: func() {
					server.staffPrivateNotice(session, reply)
					server.log(logEvent{
						Level: "info", Event: "staff_ban_command", ConnectionID: connectionID,
						AccountID:    fmt.Sprint(uin),
						Result:       fmt.Sprintf("target_%d_days_%d", staffBan.TargetUIN, staffBan.Days),
						ErrorContext: errorContextText(banErr),
					})
				},
			}
		}

		// 巡查/网管前台命令：" /喇叭 <内容>"（别名 "/公告"）是巡查专用喇叭：以操作者
		// 名义把活动/公告广播到大厅、房间与对局跑马灯，不消耗玩家商店里的小喇叭
		// 道具。规则上只用于通知与公告，不用于闲聊。
		if bugleCommand, ok := parseStaffBugleCommand(request.Content); ok {
			if !staffCanModerateChat(session.Profile.Identity) {
				return server.rejectedChat(connectionID, inspection.Command, fmt.Errorf("bugle command requires a patrol or game-master identity"))
			}
			reply, bugleErr := server.runStaffBugleCommand(bugleCommand, session)
			return protocolMessageResult{
				handled: true, response: response, result: "qqt_staff_bugle",
				postResponse: func() {
					server.staffPrivateNotice(session, reply)
					server.log(logEvent{
						Level: "info", Event: "staff_bugle_command", ConnectionID: connectionID,
						AccountID: fmt.Sprint(uin), Result: fmt.Sprintf("runes_%d", len([]rune(bugleCommand.Content))),
						ErrorContext: errorContextText(bugleErr),
					})
				},
			}
		}

		var consumedBugle game.ItemInfo
		bugleConsumed := false
		if bugle {
			players, playersErr := server.players()
			if playersErr == nil {
				var profiles map[uint32]game.PlayerProfile
				profiles, playersErr = players.ConsumeInventoryItems(context.Background(), []persistence.InventoryConsumption{{
					UIN: uin, ItemID: game.SmallBugleItemID, Quantity: 1,
				}})
				if playersErr == nil {
					bugleConsumed = true
					profile := profiles[uin]
					session.replaceProfile(profile)
					server.syncPrimarySessionProfile(session, uin, profile)
					consumedBugle = game.NewPermanentItemInfo(game.SmallBugleItemID, 0)
					for _, item := range profile.Inventory {
						if item.ItemID == game.SmallBugleItemID {
							consumedBugle = item
							break
						}
					}
				}
			}
			if playersErr != nil {
				response, responseErr := game.BuildLocalSectionChatResponse(data, 1)
				if responseErr != nil {
					return server.rejectedChat(connectionID, inspection.Command, responseErr)
				}
				server.log(logEvent{
					Level: "warn", Event: "section_bugle_rejected", ConnectionID: connectionID,
					AccountID: fmt.Sprint(uin), MessageID: fmt.Sprintf("0x%04X", inspection.Command),
					Result: "missing_small_bugle", ErrorContext: playersErr.Error(),
				})
				return protocolMessageResult{handled: true, response: response, result: "qqt_section_bugle_rejected"}
			}
		}
		if _, routeErr := server.worldState().RouteSectionChat(uin, sectionID, request.Content, time.Now()); routeErr != nil {
			if bugleConsumed {
				if refundErr := server.refundSmallBugle(session, uin); refundErr != nil {
					server.log(logEvent{
						Level: "error", Event: "section_bugle_refund_failed", ConnectionID: connectionID,
						AccountID: fmt.Sprint(uin), Result: "route_failed_after_consume",
						ErrorContext: fmt.Sprintf("route: %v; refund: %v", routeErr, refundErr),
					})
				} else {
					server.log(logEvent{
						Level: "warn", Event: "section_bugle_refunded", ConnectionID: connectionID,
						AccountID: fmt.Sprint(uin), Result: "route_failed_after_consume", ErrorContext: routeErr.Error(),
					})
				}
			}
			return server.rejectedChat(connectionID, inspection.Command, routeErr)
		}
		publicProfile, identityErr := server.effectivePublicProfile(context.Background(), uin, session.Profile, time.Now())
		if identityErr != nil {
			return server.rejectedChat(connectionID, inspection.Command, identityErr)
		}
		identity := publicProfile.Identity
		if bugle {
			identity |= game.SectionChatSmallBugleIdentity
		}
		notification := game.SectionChatNotification{
			SourcePlayerID: presence.PlayerID, DestinationPlayerID: request.DestinationPlayerID,
			Nickname: presence.Nickname, Content: request.Content, UIN: presence.UIN, Identity: identity,
			Point:     session.Profile.GameInfo.Point,
			KinFlagID: game.KinFlagIDForWire(session.Profile.KinIndex, session.Profile.KinFlagID),
		}
		resultName := "qqt_section_chat"
		courage := session.Profile.GameInfo.ExtPoint
		audience := server.adventureChatAudience()
		if bugle {
			resultName = "qqt_section_bugle"
		}
		return protocolMessageResult{
			handled: true, response: response, result: resultName,
			postResponse: func() {
				if bugle {
					server.sendPrimaryInventoryItemRefresh(uin, 0, consumedBugle)
				}
				server.sendUINNotification(uin, resultName+"_self", func(recipient []byte) ([]byte, error) {
					return audience.buildSection(recipient, notification, courage)
				})
				server.broadcastSectionNotification(sectionID, uin, resultName+"_peer", 0, func(recipient []byte) ([]byte, error) {
					return audience.buildSection(recipient, notification, courage)
				})
			},
		}
	case game.ChatAcrossSectionCommand:
		request, decodeErr := game.DecodeLocalAcrossSectionChatRequest(data)
		if decodeErr != nil {
			return server.rejectedChat(connectionID, inspection.Command, decodeErr)
		}
		if request.DestinationPlayerUIN == 0 {
			return server.rejectedChat(connectionID, inspection.Command, fmt.Errorf("cross-section chat has no destination UIN"))
		}
		if message, muted := server.manualMuteMessage(session.UIN); muted {
			response, responseErr := game.BuildLocalAcrossSectionChatResponse(data, 1, request.DestinationPlayerUIN)
			if responseErr != nil {
				return server.rejectedChat(connectionID, inspection.Command, responseErr)
			}
			uin := session.UIN
			return protocolMessageResult{handled: true, response: response, result: "qqt_chat_muted", postResponse: func() {
				server.sendPatrolSystemMessage(uin, message)
			}}
		}
		request.Content = server.filterChat(request.Content)
		response, responseErr := game.BuildLocalAcrossSectionChatResponse(data, 0, request.DestinationPlayerUIN)
		if responseErr != nil {
			return server.rejectedChat(connectionID, inspection.Command, responseErr)
		}
		notification := game.AcrossSectionChatNotification{SourceUIN: session.UIN, Content: request.Content, Nickname: session.Profile.Nickname}
		return protocolMessageResult{
			handled: true, response: response, result: "qqt_cross_section_chat",
			postResponse: func() {
				// RESPONSE_CHAT_ACROSS_SECTION renders the retained request for
				// the sender. A second content notification creates the duplicate
				// targetless whisper seen by the original client, so only notify the
				// destination here.
				server.broadcastDirectNotification(session.UIN, request.DestinationPlayerUIN, "qqt_cross_section_chat_peer", func(recipient []byte) ([]byte, error) {
					return game.BuildLocalAcrossSectionChatNotification(recipient, notification)
				})
			},
		}
	default:
		return protocolMessageResult{}
	}
}

func (server *Server) refundSmallBugle(session *connectionSession, uin uint32) error {
	players, err := server.players()
	if err != nil {
		return err
	}
	profile, _, err := players.ExchangeInventoryItems(context.Background(), uin, nil, []game.ItemInfo{
		game.NewPermanentItemInfo(game.SmallBugleItemID, 1),
	})
	if err != nil {
		return err
	}
	session.replaceProfile(profile)
	server.syncPrimarySessionProfile(session, uin, profile)
	return nil
}

func (server *Server) rejectedChat(connectionID string, command uint16, err error) protocolMessageResult {
	server.log(logEvent{Level: "warn", Event: "chat_rejected", ConnectionID: connectionID, MessageID: fmt.Sprintf("0x%04X", command), Result: "rejected", ErrorContext: err.Error()})
	return protocolMessageResult{handled: true}
}
