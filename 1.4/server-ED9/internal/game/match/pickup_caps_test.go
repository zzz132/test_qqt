package match

import "testing"

func TestStartPickupCapsLeaveOrdinaryAndBossSourcesForPeer(t *testing.T) {
	for _, boss := range []bool{false, true} {
		t.Run(map[bool]string{false: "ordinary", true: "boss"}[boss], func(t *testing.T) {
			people := []CompetitiveParticipant{{PlayerID: 1, RoleID: 1, TeamID: 1}, {PlayerID: 2, RoleID: 2, TeamID: 2}}
			rules := CompetitiveRuleConfig{InitialSceneItems: map[uint32]uint32{81: 1, 86: 1}}
			if boss {
				people[1].TeamID = 1
				rules = CompetitiveRuleConfig{Objective: CompetitiveObjectiveBoss, ConclusionPolicy: CompetitiveConclusionClientRule, TeamTopology: CompetitiveTeamsCooperative, BossID: "sailor", BossEntityIDs: []uint16{30001}, BossSceneItems: map[uint16]map[uint32]uint32{30001: {81: 1, 86: 1}}}
			}
			b, err := NewCompetitiveBattleWithRuleConfig(71, 11, 1, people, rules)
			if err != nil {
				t.Fatal(err)
			}
			flags := map[uint16]PickupCaps{1: PickupCapMoney | PickupCapExperience}
			b.PinPickupCaps(flags)
			flags[1] = 0
			b.PinPickupCaps(map[uint16]PickupCaps{2: PickupCapMoney | PickupCapExperience})
			for _, item := range []uint32{81, 86} {
				if ok, e := b.RecordNativeSceneReward(1, 100, item, 40, 40); e != nil || ok {
					t.Fatalf("capped source consumed: %v %v", ok, e)
				}
				if ok, e := b.RecordNativeSceneReward(2, 100, item, 40, 40); e != nil || !ok {
					t.Fatalf("peer source missing: %v %v", ok, e)
				}
			}
			if got := b.SceneRewards()[1]; got != (CompetitiveSceneRewards{}) {
				t.Fatalf("capped player accrued %+v", got)
			}
			if got := b.SceneRewards()[2]; got.Money == 0 || got.Experience == 0 {
				t.Fatalf("peer missing reward %+v", got)
			}
			if b.PickupCaps(1).Blocks(32005) || b.PickupCaps(1).Blocks(91) || b.PickupCaps(1).Blocks(1) {
				t.Fatal("unrelated item blocked")
			}
		})
	}
}

func TestStartPickupCapsApplyToBossVictoryGrace(t *testing.T) {
	b, err := NewCompetitiveBattleWithRuleConfig(72, 11, 1, []CompetitiveParticipant{{PlayerID: 1, RoleID: 1, TeamID: 1}, {PlayerID: 2, RoleID: 2, TeamID: 1}}, CompetitiveRuleConfig{Objective: CompetitiveObjectiveBoss, ConclusionPolicy: CompetitiveConclusionClientRule, TeamTopology: CompetitiveTeamsCooperative, BossID: "ghost_griffin", BossEntityIDs: []uint16{30001}, BossDeathItems: map[uint16]map[uint32]uint32{30001: {89: 1}}})
	if err != nil {
		t.Fatal(err)
	}
	b.PinPickupCaps(map[uint16]PickupCaps{1: PickupCapExperience})
	if _, err = b.RecordCompetitiveBossDeathEvent(30001, 100, []uint32{89}); err != nil {
		t.Fatal(err)
	}
	if ok, err := b.RecordBossVictoryScenePickup(1, 101, 89, 40, 40); err != nil || ok {
		t.Fatalf("capped victory pickup %v %v", ok, err)
	}
	if ok, err := b.RecordBossVictoryScenePickup(2, 101, 89, 40, 40); err != nil || !ok {
		t.Fatalf("peer victory pickup %v %v", ok, err)
	}
}
