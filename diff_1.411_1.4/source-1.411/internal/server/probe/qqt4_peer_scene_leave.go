package probe

import "errors"

// 0x10EC is synthesized by the receiving client from the server's reliable
// NOTIFY_LEAVE_ROOM. Neither a participant nor the elected native arbitrator
// can send it on another player's behalf (or use it to leave without changing
// authoritative room membership). REQUEST_LEAVE_ROOM and disconnect handling
// retain their existing owner transfer, settlement and scene notification.
func rejectPeerSceneLeave() error {
	return &qqt4MatchInputRejection{kind: qqt4PeerSceneLeaveInput,
		cause: errors.New("NOTIFY_PLAYER_LEAVE is a server-owned room lifecycle event, not a peer notification")}
}
