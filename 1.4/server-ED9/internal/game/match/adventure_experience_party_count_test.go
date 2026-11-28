package match

import (
	"qqtang/internal/protocol/game"
	"testing"
)

func TestExperiencePartyCountRequiresSealedPositiveTotal(t *testing.T) {
	for _, tc := range []struct {
		name    string
		count   int
		targets []uint16
		seal    bool
		want    uint32
		highID  uint16
	}{
		{"solo_positive", 1, []uint16{1}, true, 1, 0},
		{"two_one_zero", 2, []uint16{2}, true, 1, 0},
		{"mixed_party", 5, []uint16{2, 4}, true, 2, 0},
		{"positive_high_level_no_new_low_bonus", 5, []uint16{2, 4}, true, 2, 2},
		{"zero_high_level_does_not_subtract_low", 2, []uint16{1}, true, 1, 2},
		{"all_zero_total_unknown", 3, nil, true, 3, 0},
		{"missing_evidence", 3, nil, false, 3, 0},
		{"unsealed_zero_unknown", 3, []uint16{2}, false, 3, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			players := make([]AdventureParticipant, tc.count)
			for i := range players {
				players[i] = AdventureParticipant{UIN: uint32(1001 + i), PlayerID: uint16(i + 1), TeamID: 1}
			}
			if tc.highID != 0 {
				players[tc.highID-1].ExtPoint = game.AdventureRanks()[33].MinPoints
			}
			b, err := NewAdventureBattleWithStage(77, 1602, 1, 1, 1, players)
			if err != nil {
				t.Fatal(err)
			}
			hp := uint16(10 * len(tc.targets))
			if hp == 0 {
				hp = 10
			}
			if err = b.ConfigureAdventureThreatStage(damageTestToken, 77, 1602, []uint16{hp}); err != nil {
				t.Fatal(err)
			}
			b.MarkDamageStageArmed(damageTestToken)
			before := hp
			for i, target := range tc.targets {
				bomb := damageTestBomb(1, uint32(11+i))
				after := before - 10
				damageTestOriginals(t, b, 77, []game.ExplodedBomb{bomb}, uint32(55+i), after)
				hit := damageTestHit(before, after, AdventureDamageContribution{bomb, 10, 1})
				hit.Version, hit.ThreatPlayer = 2, target
				hit.Sequence, hit.Tick = uint32(i+1), uint32(55+i)
				if ack, reason := damageTestSubmit(t, b, hit); !ack || reason != 0 {
					t.Fatal(ack, reason)
				}
				before = after
			}
			if tc.seal {
				b.RequestAdventureDamageSeal(len(tc.targets) > 0)
				if known, reason := b.SealAdventureDamage(damageTestToken, uint32(len(tc.targets)), 0); !known || reason != 0 {
					t.Fatal(known, reason)
				}
			}
			wantLow := tc.want
			if tc.highID != 0 {
				for _, target := range tc.targets {
					if target == tc.highID {
						wantLow--
						break
					}
				}
			}
			if humans, low := b.ExperiencePartyRewardSnapshot(); humans != tc.want || low != wantLow {
				t.Fatalf("eligible %d/%d want%d", humans, low, tc.want)
			}
			originalLow := uint32(tc.count)
			if tc.highID != 0 {
				originalLow--
			}
			if humans, low := b.PartyRewardSnapshot(); humans != uint32(tc.count) || low != originalLow {
				t.Fatal("unrelated population changed")
			}
			if len(tc.targets) > 0 && tc.seal && tc.count > 1 {
				tiers := b.AdventureContributionSnapshots()
				if tc.targets[0] != 1 && tiers[1].Percent != 5 {
					t.Fatal("own zero contribution tier changed")
				}
			}
		})
	}
}
