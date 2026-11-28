package probe

import "time"

// The codex and adventure calendar use this server-owned settlement instant.
// Competitive daily limits retain their original clocks.
func petCodexSettlementTime(at time.Time) time.Time {
	if at.IsZero() {
		return time.Now()
	}
	return at
}

// Callers already own session.mu. The shared battle owns the first projection
// timestamp; no new unlocked reads of other players' session state are needed.
func (server *Server) competitiveCodexSettlementTime(session *connectionSession, at time.Time) time.Time {
	if !at.IsZero() {
		return at
	}
	now := time.Now()
	if server != nil && session != nil && session.CurrentGameID != 0 {
		if battle, err := server.competitiveBattle(session.CurrentGameID); err == nil {
			return battle.PetCodexSettlementTime(now)
		}
	}
	return now
}
