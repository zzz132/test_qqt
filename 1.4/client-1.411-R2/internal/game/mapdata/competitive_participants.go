package mapdata

import "fmt"

// NativeParticipantCountError identifies the legacy two-camp initializer's
// unconditional parity check, independent of room colors and free rules.
type NativeParticipantCountError struct {
	NativeRule uint32
	Count      int
}

func (err *NativeParticipantCountError) Error() string {
	return fmt.Sprintf("native competitive rule %d requires an even number of players, at least two: participants=%d", err.NativeRule, err.Count)
}

func nativeRuleRequiresEvenPlayers(nativeRule uint32) bool {
	// Client 0x005B68D3 is called by rules 3, 6, 7, 8 and 13.
	spec, ok := LookupCompetitiveRuleByNativeID(nativeRule)
	return ok && spec.BalancedTeams
}

func (entry CompetitiveMap) ValidateParticipantCount(count int) error {
	if nativeRuleRequiresEvenPlayers(entry.NativeRule) && (count < 2 || count%2 != 0) {
		return &NativeParticipantCountError{NativeRule: entry.NativeRule, Count: count}
	}
	return nil
}

// NativeTeamLayoutError preserves the actual colors and counts for diagnostics.
type NativeTeamLayoutError struct {
	NativeRule         uint32
	TeamSizes          map[byte]int
	AllowMultipleTeams bool
}

func (err *NativeTeamLayoutError) Error() string {
	if err.AllowMultipleTeams {
		return fmt.Sprintf("native competitive rule %d requires at least two equally sized teams in free rooms: teams=%v", err.NativeRule, err.TeamSizes)
	}
	return fmt.Sprintf("native competitive rule %d requires exactly two equal teams of 1..4 players: teams=%v", err.NativeRule, err.TeamSizes)
}

// ValidateParticipantTeams must receive the final roster after random-team or
// Boss projections. It does not change colors or rebalance manually chosen teams.
func (entry CompetitiveMap) ValidateParticipantTeams(teamIDs []byte) error {
	if err := entry.ValidateParticipantCount(len(teamIDs)); err != nil {
		return err
	}
	if !nativeRuleRequiresEvenPlayers(entry.NativeRule) {
		return nil
	}
	return entry.validateEqualParticipantTeams(teamIDs, false)
}

// ValidateRoomParticipantTeams applies ordinary PvP room rules to the final
// roster. Callers resolve Boss activation and the separate lobby loot field
// before using this gate; those keep their existing topology contracts.
func (entry CompetitiveMap) ValidateRoomParticipantTeams(teamIDs []byte, usesFreeRule bool) error {
	if err := entry.ValidateParticipantTeams(teamIDs); err != nil {
		return err
	}
	spec, ok := LookupCompetitiveRuleByNativeID(entry.NativeRule)
	if !ok || spec.BalancedTeams {
		return nil
	}
	if !usesFreeRule && spec.StandardBalancedTeams {
		return entry.validateEqualParticipantTeams(teamIDs, false)
	}
	if usesFreeRule && spec.FreeEqualTeams {
		return entry.validateEqualParticipantTeams(teamIDs, true)
	}
	return nil
}

func (entry CompetitiveMap) validateEqualParticipantTeams(teamIDs []byte, allowMultipleTeams bool) error {
	sizes := make(map[byte]int)
	valid := len(teamIDs) >= 2 && len(teamIDs) <= 8
	for _, teamID := range teamIDs {
		if teamID < 1 || teamID > 8 {
			valid = false
		}
		sizes[teamID]++
	}
	if len(sizes) < 2 || (!allowMultipleTeams && len(sizes) != 2) {
		valid = false
	}
	expected := 0
	for _, size := range sizes {
		if expected == 0 {
			expected = size
		}
		if size != expected {
			valid = false
		}
	}
	if !valid {
		return &NativeTeamLayoutError{NativeRule: entry.NativeRule, TeamSizes: sizes, AllowMultipleTeams: allowMultipleTeams}
	}
	return nil
}
