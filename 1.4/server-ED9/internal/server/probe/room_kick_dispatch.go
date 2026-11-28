package probe

import (
	"context"
	"fmt"
	"time"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

// handleKickOffPlayerMessage owns the preparation-room kick transaction. The
// room state is changed before the success response is exposed, while client
// notifications are delivered afterwards from each recipient's own packet
// template.
func (server *Server) handleKickOffPlayerMessage(config ListenerConfig, actor *connectionSession, connectionID string, data []byte) protocolMessageResult {
	if !config.Response.QQTRoomList || actor == nil {
		return protocolMessageResult{}
	}
	request, err := game.DecodeLocalKickOffPlayerRequest(data)
	if err != nil {
		return protocolMessageResult{}
	}
	return server.kickRoomPlayer(actor, connectionID, data, request, func(result game.KickOffPlayerResult) ([]byte, error) {
		return game.BuildLocalKickOffPlayerResponse(data, result)
	})
}

// kickRoomPlayer is shared by the native host action and the staff UI action.
// The latter has its own authenticated chat ACK, but uses exactly the same
// target, phase, protection, rank and membership checks as the native request.
func (server *Server) kickRoomPlayer(actor *connectionSession, connectionID string, data []byte, request game.KickOffPlayerRequest, buildResponse func(game.KickOffPlayerResult) ([]byte, error)) protocolMessageResult {
	var err error
	fail := func(reason string) protocolMessageResult {
		response, responseErr := buildResponse(game.KickOffPlayerFailed)
		if responseErr != nil {
			server.log(logEvent{Level: "error", Event: "room_kick_response_failed", ConnectionID: connectionID, AccountID: fmt.Sprint(actor.UIN), ErrorContext: responseErr.Error()})
			return protocolMessageResult{handled: true, result: "qqt_room_kick_response_failed"}
		}
		server.log(logEvent{Level: "info", Event: "room_kick_rejected", ConnectionID: connectionID, AccountID: fmt.Sprint(actor.UIN), RoomID: fmt.Sprint(actor.RoomID), Result: reason})
		return protocolMessageResult{handled: true, response: response, result: "qqt_room_kick_rejected_" + reason}
	}
	if request.UIN != actor.UIN || actor.RoomID == 0 || request.PlayerUIN == actor.UIN || request.PlayerID == actor.Profile.PlayerID {
		return fail("invalid_target")
	}
	state, stateErr := server.sessionRoom(actor)
	if stateErr != nil {
		return fail("room_unavailable")
	}
	snapshot := state.Snapshot()
	// 网管 and 巡查 are not bound by the host-only rule, which is also what
	// lets them remove the room owner. The preparing phase still gates the
	// transaction for everybody so a running match is never torn down.
	staffKick := staffCanKickAnyone(actor.Profile.Identity)
	if snapshot.Phase != roomstate.PhasePreparing {
		return fail("not_preparing_owner")
	}
	var targetReady bool
	targetInRoom := false
	actorInRoom := false
	for _, member := range snapshot.Members {
		if member.PlayerID == actor.Profile.PlayerID {
			actorInRoom = true
		}
		if member.PlayerID == request.PlayerID {
			targetReady = member.Ready
			targetInRoom = true
		}
	}
	if !actorInRoom {
		return fail("actor_not_in_room")
	}
	if !targetInRoom {
		return fail("target_not_in_room")
	}

	target := server.liveRoomSessionForPlayer(actor.RoomID, request.PlayerID)
	if target == nil {
		return fail("target_offline")
	}
	if target.liveRoomID.Load() != uint32(actor.RoomID) || target.liveUIN.Load() != request.PlayerUIN || target.routingPlayerID() != request.PlayerID {
		return fail("target_mismatch")
	}
	targetProfile := server.config.playerProfileForUIN(request.PlayerUIN)
	if server.playerStore != nil {
		targetProfile, err = server.playerStore.Load(context.Background(), request.PlayerUIN)
		if err != nil {
			return fail("target_profile")
		}
	} else if target.mu.TryLock() {
		targetProfile = clonePlayerProfile(target.Profile)
		target.mu.Unlock()
	} else {
		return fail("target_busy")
	}
	targetProfile, err = server.effectivePublicProfile(context.Background(), request.PlayerUIN, targetProfile, time.Now())
	if err != nil {
		return fail("target_identity")
	}
	// Only the real owner or a moderator can remove a room member. A target's
	// staff title must never grant an ordinary member permission to kick it.
	if !staffKick && snapshot.OwnerID != actor.Profile.PlayerID {
		return fail("not_preparing_owner")
	}
	if !staffKick && game.NewbieRole(targetProfile.NewbieRole) == game.NewbieRoleGuardian {
		return fail("guardian_protected")
	}
	if !staffKick && targetProfile.Identity&uint32(game.IdentityStreamer|game.IdentityPatrol|game.IdentityNetAdmin) != 0 {
		return fail("protected_identity")
	}
	// Purple diamond is no longer a protected target identity. Retain the
	// existing anti-kick card rule for owners; moderators bypass that card.
	purpleOwner := game.PlayerIdentity(actor.Profile.Identity)&game.IdentityPurpleDiamond != 0
	if !staffKick && (!purpleOwner || targetReady) && server.profileHasKickProtection(targetProfile) {
		return fail("protected")
	}
	// A staff kick must still respect the rank ladder: a 巡查 cannot remove a
	// 网管 from a room. The target identity is authoritative from the store.
	if staffKick && !staffMayActOn(actor.Profile.Identity, targetProfile.Identity) {
		return fail("outranked_target")
	}
	targetTemplate := target.packetTemplate()
	response, buildErr := buildResponse(game.KickOffPlayerSuccess)
	if buildErr != nil {
		return fail("response_build")
	}
	leaveNotification := game.LeaveRoomNotification{
		PlayerID: request.PlayerID, NewRoomOwnerID: snapshot.OwnerID,
		NewArbitratorID: 0, MapID: selectedRoomMapID(snapshot),
	}
	followUp, buildErr := game.BuildLocalLeaveRoomNotification(data, actor.RoomID, leaveNotification)
	if buildErr != nil {
		return fail("leave_notification_build")
	}
	var targetNotification []byte
	if len(targetTemplate) != 0 {
		targetNotification, buildErr = game.BuildLocalKickOffRoomNotification(targetTemplate, actor.RoomID, game.KickOffRoomNotification{
			RoomID: actor.RoomID, PlayerUIN: request.PlayerUIN,
		})
		if buildErr != nil {
			return fail("target_notification_build")
		}
	}
	departure, leaveErr := server.worldState().LeaveRoom(request.PlayerUIN, roomstate.LeaveKicked)
	if leaveErr != nil {
		initialErr := leaveErr
		departure, leaveErr = server.worldState().ReconcileRoomDeparture(request.PlayerUIN, actor.RoomID, request.PlayerID, roomstate.LeaveKicked)
		if leaveErr != nil {
			server.log(logEvent{
				Level: "error", Event: "room_kick_state_reconcile_failed", ConnectionID: connectionID,
				AccountID: fmt.Sprint(actor.UIN), RoomID: fmt.Sprint(actor.RoomID), Result: "state_rejected",
				ErrorContext: fmt.Sprintf("leave: %v; reconcile: %v", initialErr, leaveErr),
			})
			return fail("state_rejected")
		}
	}
	// World is authoritative. Retire the recipient from routing immediately and
	// let its own connection actor consume the local projection without a
	// cross-session lock edge.
	target.publishLiveRoomID(0)
	target.applyOrEnqueueProjection(sessionProjection{kind: sessionProjectionLeaveRoom, roomID: actor.RoomID})
	ownerID, ownerErr := server.currentRoomOwnerAfterDeparture(actor.RoomID, departure)
	if ownerErr != nil {
		server.log(logEvent{Level: "error", Event: "room_kick_owner_projection_failed", ConnectionID: connectionID, RoomID: fmt.Sprint(actor.RoomID), ErrorContext: ownerErr.Error()})
		return fail("owner_projection")
	}
	// Kicking another member preserves the real host; kicking the host follows
	// the room's ordinary successor selection instead of promoting the operator.
	leaveNotification.NewRoomOwnerID = ownerID
	followUp, buildErr = game.BuildLocalLeaveRoomNotification(data, actor.RoomID, leaveNotification)
	if buildErr != nil {
		return fail("leave_notification_build")
	}
	roomID := actor.RoomID
	actorUIN := actor.UIN
	targetUIN := request.PlayerUIN
	postResponse := func() {
		if len(targetNotification) != 0 {
			server.enqueueTCP(target.connection, target.connectionID, target.localAddress, target.remoteAddress, targetNotification, "qqt_room_kicked")
		}
		// 被踢者已在 LeaveRoom 之后移出房间成员，被房间广播排除在外。必须单独
		// 给它下发一条以自身 PlayerID 为目标的 NOTIFY_LEAVE_ROOM，否则其客户端
		// 只收到踢人弹窗、不会退出房间回到大厅。原生产物对房主踢人同样走此分支。
		if len(targetTemplate) != 0 {
			targetLeave, leaveErr := game.BuildLocalLeaveRoomNotification(targetTemplate, roomID, leaveNotification)
			if leaveErr == nil {
				server.enqueueTCP(target.connection, target.connectionID, target.localAddress, target.remoteAddress, targetLeave, "qqt_room_kicked_leave")
			}
		}
		server.broadcastRoomNotification(roomID, actorUIN, "qqt_room_kick_peer_leave", func(recipient []byte) ([]byte, error) {
			return game.BuildLocalLeaveRoomNotification(recipient, roomID, leaveNotification)
		})
	}
	kickResult := fmt.Sprintf("player_%d_uin_%d_reason_%d", departure.Member.PlayerID, targetUIN, departure.Reason)
	if staffKick {
		kickResult += "_staff"
	}
	server.log(logEvent{Level: "info", Event: "room_player_kicked", ConnectionID: connectionID, AccountID: fmt.Sprint(actor.UIN), RoomID: fmt.Sprint(roomID), Result: kickResult})
	return protocolMessageResult{
		handled: true, response: response, result: "qqt_room_kick_success",
		followUp: followUp, followUpResult: "qqt_room_kick_owner_leave_notify", postResponse: postResponse,
	}
}

func selectedRoomMapID(snapshot roomstate.Snapshot) uint16 {
	if snapshot.Settings.Map.Kind == roomstate.MapSelectionFixed && snapshot.Settings.Map.MapID <= 0xFFFF {
		return uint16(snapshot.Settings.Map.MapID)
	}
	return 0
}
