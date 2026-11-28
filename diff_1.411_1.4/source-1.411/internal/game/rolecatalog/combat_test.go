package rolecatalog

import (
	"encoding/json"
	"os"
	"testing"
)

func TestPlayableCombatProfilesCoverRoomAndRandomRoles(t *testing.T) {
	data, err := os.ReadFile("../../../configs/role-rules.json")
	if err != nil {
		t.Fatal(err)
	}
	var rules struct {
		Normal      []uint16 `json:"normal_role_ids"`
		Premium     []uint16 `json:"purple_diamond_role_ids"`
		Competitive []uint16 `json:"competitive_random_extra_role_ids"`
		Adventure   []uint16 `json:"adventure_random_extra_role_ids"`
	}
	if err := json.Unmarshal(data, &rules); err != nil {
		t.Fatal(err)
	}
	wanted := make(map[uint16]bool)
	for _, ids := range [][]uint16{rules.Normal, rules.Premium, rules.Competitive, rules.Adventure} {
		for _, roleID := range ids {
			wanted[roleID] = true
			profile, ok := PlayableCombatProfile(roleID)
			if !ok {
				t.Fatalf("RoleID %d has no combat profile", roleID)
			}
			for _, pair := range [][2]byte{
				{profile.BombCapacity, profile.MaxBombCapacity},
				{profile.BombPower, profile.MaxBombPower},
				{profile.SpeedRate, profile.MaxSpeedRate},
			} {
				if pair[0] == 0 || pair[0] > pair[1] || pair[1] > 10 {
					t.Errorf("RoleID %d has invalid initial/maximum pair %v", roleID, pair)
				}
			}
		}
	}
	for roleID := range playableCombatProfiles {
		if !wanted[roleID] {
			t.Errorf("RoleID %d is not a configured playable role", roleID)
		}
	}
	if _, ok := PlayableCombatProfile(12); ok {
		t.Fatal("reserved native attribute slot 12 is not a playable role")
	}
}
