package probe

import "qqtang/internal/protocol/game"

// The caller supplies a committed snapshot, not a client-supplied projection.
// Room fast events never invoke this path. Full courage is delivered over the
// ordered TCP connection on lobby entry, profile queries and balance changes.
func (server *Server) sendAdventureProgress(uin uint32, points int64) {
	if uin == 0 {
		return
	}
	server.sendAdventureProgressToSession(server.primarySessionForUIN(uin), uin, points, false)
}

func (server *Server) sendAdventureProgressToSession(session *connectionSession, uin uint32, points int64, force bool) {
	if session == nil || !session.adventureStateReady.Load() || session.connection == nil {
		return
	}
	session.adventureProgressMu.Lock()
	defer session.adventureProgressMu.Unlock()
	if !force && session.adventureProgressSent && session.adventureProgressPoints == points {
		return
	}
	template := session.packetTemplate()
	if len(template) == 0 {
		return
	}
	packet, err := game.BuildLocalAdventureProgressNotification(template, uin, points)
	if err != nil {
		server.log(logEvent{Level: "warn", Event: "adventure_progress_build_failed", ConnectionID: session.connectionID, ErrorContext: err.Error()})
		return
	}
	if server.enqueueTCP(session.connection, session.connectionID, session.localAddress, session.remoteAddress, packet, "qqt_adventure_progress") {
		session.adventureProgressPoints, session.adventureProgressSent = points, true
	}
}
