package probe

import (
	"context"
	"fmt"

	"qqtang/internal/protocol/game"
)

// KickPlayerOffline disconnects an online player, independently of the staff
// preparation-room kick action. Closing the socket lets the read loop run the
// normal departure cleanup, which leaves any room the player was in.
func (server *Server) KickPlayerOffline(uin uint32) error {
	if uin == 0 {
		return fmt.Errorf("kick requires a UIN")
	}
	server.liveMu.RLock()
	targets := make([]*connectionSession, 0, 1)
	for _, session := range server.liveSessions {
		if session.liveUIN.Load() == uin {
			targets = append(targets, session)
		}
	}
	server.liveMu.RUnlock()
	if len(targets) == 0 {
		return fmt.Errorf("player %d is not online", uin)
	}
	for _, target := range targets {
		if err := target.connection.Close(); err != nil {
			server.log(logEvent{
				Level: "error", Event: "staff_kick_close_failed", AccountID: fmt.Sprint(uin),
				Result: "kick", ErrorContext: err.Error(),
			})
		}
	}
	server.log(logEvent{Level: "info", Event: "staff_kick_offline", AccountID: fmt.Sprint(uin), Result: "kicked"})
	return nil
}

// staffCanKickAnyone reports whether an official staff identity may kick any
// room member without owning the room. 网管 / 巡查 may also remove the owner
// and bypass ready-state/card protection; 巡查 still cannot remove 网管.
// Other owners cannot remove 主播 / 巡查 / 网管. 紫钻 alone provides no
// protection; 裁判 retains ordinary owner restrictions.
func staffCanKickAnyone(identity uint32) bool {
	return identity&uint32(game.IdentityNetAdmin|game.IdentityPatrol) != 0
}

// staffBypassesRoomPassword reports whether an official staff identity may
// enter a password-protected room without supplying the password. Only 网管
// holds that right; 巡查 and identities inheriting patrol perks must supply
// the same correct password as an ordinary player.
func staffBypassesRoomPassword(identity uint32) bool {
	return identity&uint32(game.IdentityNetAdmin) != 0
}

// staffCanModerateChat reports whether an official staff identity may mute a
// player's chat ("禁言"). The moderation ladder is the same one the native
// client gates its own mute request on: 网管 and 巡查 hold it, while 裁判 only
// officiates matches and keeps ordinary rights, matching staffCanKickAnyone.
func staffCanModerateChat(identity uint32) bool {
	return identity&uint32(game.IdentityNetAdmin|game.IdentityPatrol) != 0
}

// staffRank encodes the moderation hierarchy among the official identities.
// 网管 (net-admin) outranks 巡查 (patrol), which outranks 裁判 (referee), which
// outranks an ordinary player. The rank only orders staff authority; see
// staffMayActOn for the actual guard.
func staffRank(identity uint32) int {
	switch {
	case identity&uint32(game.IdentityNetAdmin) != 0:
		return 3
	case identity&uint32(game.IdentityPatrol) != 0:
		return 2
	case identity&uint32(game.IdentityReferee) != 0:
		return 1
	default:
		return 0
	}
}

// staffMayActOn reports whether an operator identity may exercise moderation
// authority over a target identity. The operator must hold staff rights
// (网管/巡查) and rank at least as high as the target, so a 巡查 (rank 2) can
// never mute, ban or kick a 网管 (rank 3) — yet freely moderates ordinary
// players and its own peers. Password bypass is separately limited to 网管.
func staffMayActOn(operator, target uint32) bool {
	if operator&uint32(game.IdentityNetAdmin|game.IdentityPatrol) == 0 {
		return false
	}
	return staffRank(operator) >= staffRank(target)
}

// staffTargetIdentity resolves the stored staff identity of an account so a
// moderation action can be denied when the target outranks the operator. A
// missing account reads as ordinary (rank 0), which never blocks the operator.
func (server *Server) staffTargetIdentity(targetUIN uint32) (uint32, error) {
	if server == nil || server.playerStore == nil {
		return 0, fmt.Errorf("player store unavailable")
	}
	profile, err := server.playerStore.Load(context.Background(), targetUIN)
	if err != nil {
		return 0, err
	}
	return profile.Identity, nil
}

// staffRoomOwnerIdentity is the staff identity of a room's owner, resolved from
// the owner's live session. An offline owner has no live session, so the call
// returns 0 (ordinary): the rank gate cannot confirm a higher-rank owner for
// that one case and stays permissive.
func (server *Server) staffRoomOwnerIdentity(roomID, ownerPlayerID uint16) uint32 {
	owner := server.liveRoomSessionForPlayer(roomID, ownerPlayerID)
	if owner == nil {
		return 0
	}
	return owner.Profile.Identity
}
