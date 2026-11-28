package room

import "fmt"

// SetMatchTeams publishes the final server-chosen teams after a successful
// start. It never changes readiness or permits a client to change live teams.
func (state *State) SetMatchTeams(gameID uint32, teams map[uint16]byte) error {
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.phase != PhaseInMatch || state.activeGameID != gameID || !state.settings.RandomTeams {
		return fmt.Errorf("random teams require the active random-team match")
	}
	if len(teams) != len(state.members) {
		return fmt.Errorf("random team roster differs from room membership")
	}
	sizes := [3]int{}
	for id, team := range teams {
		if _, ok := state.members[id]; !ok || team < 1 || team > 2 {
			return fmt.Errorf("invalid random team member %d", id)
		}
		sizes[team]++
	}
	if sizes[1] == 0 || sizes[1] != sizes[2] {
		return fmt.Errorf("random teams must be balanced")
	}
	for id, team := range teams {
		member := state.members[id]
		member.TeamID = team
		state.members[id] = member
	}
	state.revision++
	return nil
}
