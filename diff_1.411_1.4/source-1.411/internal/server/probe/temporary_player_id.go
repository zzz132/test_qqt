package probe

import "qqtang/internal/protocol/game"

// allocateTemporaryPlayerIDLocked returns a client-visible human actor ID.
// The caller must hold server.liveMu. Only sessions with a published live UIN
// occupy the ID space; auxiliary and continuation sockets do not publish one.
func (server *Server) allocateTemporaryPlayerIDLocked(exclude *connectionSession, preferred uint16) (uint16, bool) {
	used := make(map[uint16]struct{})
	for _, active := range server.liveSessions {
		if active == nil || active == exclude || active.liveUIN.Load() == 0 {
			continue
		}
		id := uint16(active.livePlayerID.Load())
		if game.IsHumanPlayerID(id) {
			used[id] = struct{}{}
		}
	}
	if game.IsHumanPlayerID(preferred) {
		if _, exists := used[preferred]; !exists {
			return preferred, true
		}
	}
	for id := uint32(1); id <= uint32(game.HumanPlayerIDMaximum); id++ {
		if _, exists := used[uint16(id)]; !exists {
			return uint16(id), true
		}
	}
	return 0, false
}

// reserveTemporaryPlayerID assigns the session's client-visible identity.
// A continuation with an active room must retain the lease's old ID, so the
// optional preserve flag rejects a fallback allocation in that case.
func (server *Server) reserveTemporaryPlayerID(session *connectionSession, preferred uint16, preserve bool) bool {
	if server == nil || session == nil {
		return false
	}
	server.liveMu.Lock()
	defer server.liveMu.Unlock()
	id, ok := server.allocateTemporaryPlayerIDLocked(session, preferred)
	if !ok || preserve && id != preferred {
		return false
	}
	session.temporaryPlayerID = id
	session.Profile.PlayerID = id
	session.livePlayerID.Store(uint32(id))
	return true
}
