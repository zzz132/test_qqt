package rolecatalog

import (
	_ "embed"
	"encoding/json"
)

// CombatProfile is the base and maximum for each attribute in the native
// character constructor. Mode-specific overrides still apply after this row.
type CombatProfile struct {
	BombCapacity    byte `json:"bomb_capacity"`
	MaxBombCapacity byte `json:"max_bomb_capacity"`
	BombPower       byte `json:"bomb_power"`
	MaxBombPower    byte `json:"max_bomb_power"`
	SpeedRate       byte `json:"speed_rate"`
	MaxSpeedRate    byte `json:"max_speed_rate"`
}

// combat_profiles.json also supplies the staged Client.exe and room UI rows.
//
//go:embed combat_profiles.json
var combatProfilesJSON []byte

var playableCombatProfiles = loadCombatProfiles()

func loadCombatProfiles() map[uint16]CombatProfile {
	var profiles map[uint16]CombatProfile
	if err := json.Unmarshal(combatProfilesJSON, &profiles); err != nil {
		panic("rolecatalog: invalid embedded combat profiles: " + err.Error())
	}
	return profiles
}

// PlayableCombatProfile returns the profile used to initialize a playable role.
func PlayableCombatProfile(roleID uint16) (CombatProfile, bool) {
	profile, ok := playableCombatProfiles[roleID]
	return profile, ok
}
