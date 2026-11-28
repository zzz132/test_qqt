package probe

import (
	"context"
	"fmt"

	gmserver "qqtang/internal/server/gm"
)

func (server *Server) livePrimaryUINs() map[uint32]struct{} {
	server.liveMu.RLock()
	result := make(map[uint32]struct{}, len(server.liveSessions))
	for _, session := range server.liveSessions {
		if session == nil {
			continue
		}
		if uin := session.liveUIN.Load(); uin != 0 {
			result[uin] = struct{}{}
		}
	}
	server.liveMu.RUnlock()
	return result
}

func (server *Server) onlineUsersForGM() []gmserver.OnlineUser {
	server.liveMu.RLock()
	usersByUIN := make(map[uint32]gmserver.OnlineUser, len(server.liveSessions))
	primaryByUIN := make(map[uint32]*connectionSession, len(server.liveSessions))
	for _, session := range server.liveSessions {
		if session == nil {
			continue
		}
		uin := session.liveUIN.Load()
		if uin == 0 || session.transportClosed.Load() || session.moderationKicked.Load() || session.auxiliary {
			continue
		}
		if current := primaryByUIN[uin]; current != nil && !session.openedAt.After(current.openedAt) {
			continue
		}
		primaryByUIN[uin] = session
		usersByUIN[uin] = gmserver.OnlineUser{
			UIN:           uin,
			PlayerID:      uint16(session.livePlayerID.Load()),
			SessionRoomID: uint16(session.liveRoomID.Load()),
			RemoteAddress: session.remoteAddress,
			ConnectedAt:   session.openedAt.UTC(),
		}
	}
	server.liveMu.RUnlock()

	users := make([]gmserver.OnlineUser, 0, len(usersByUIN))
	for _, user := range usersByUIN {
		user.RoomStatus = "lobby"
		if membership, _, valid := server.confirmedPlayerRoom(primaryByUIN[user.UIN]); valid {
			user.RoomID, user.RoomStatus = membership.RoomID, "confirmed_room"
		} else if user.SessionRoomID != 0 {
			user.RoomStatus = "room_state_mismatch"
		}
		users = append(users, user)
	}
	return users
}

// gmProfileEditedReload pulls the freshly rewritten durable profile into every
// live session of the account right after a GM profile edit. Without this
// bridge a GM change to pattern ranks (模式等级), competitive points, or
// adventure points only reaches SQLite, while the online session kept serving
// its login-time snapshot through player-info views (查看玩家资料), lobby
// lists, and room player entries — so the edited values looked lost or zero
// until the next relogin.
func (server *Server) gmProfileEditedReload(uin uint32) {
	if uin == 0 || server.playerStore == nil {
		return
	}
	profile, err := server.playerStore.Load(context.Background(), uin)
	if err != nil {
		server.log(logEvent{
			Level: "warn", Event: "gm_profile_reload_failed", AccountID: fmt.Sprint(uin), ErrorContext: err.Error(),
		})
		return
	}
	// source=nil refreshes every live session carrying this UIN: each target
	// applies the snapshot under its own lock (TryLock, else a pending profile).
	server.syncPrimarySessionProfile(nil, uin, profile)
	server.scheduleCommittedAdventureBalanceRefresh(uin)
}

// accountOnlineForGM treats both an owning game connection and the narrow
// authenticated reconnect lease as online. Deleting during either state can
// leave a running legacy client with durable state that no longer exists.
func (server *Server) accountOnlineForGM(uin uint32) bool {
	if uin == 0 {
		return false
	}
	server.liveMu.RLock()
	for _, session := range server.liveSessions {
		if session != nil && session.liveUIN.Load() == uin {
			server.liveMu.RUnlock()
			return true
		}
	}
	server.liveMu.RUnlock()
	return server.hasAuthenticatedSession(uin)
}
