package match

import "testing"

func v2TimedAuditBattle(t *testing.T, gameID uint32, objective CompetitiveObjectiveKind) *CompetitiveBattle {
	t.Helper()
	participants := []CompetitiveParticipant{{PlayerID: 1, UIN: 1000001, RoleID: 1, TeamID: 1}, {PlayerID: 2, UIN: 1000002, RoleID: 2, TeamID: 1}, {PlayerID: 3, UIN: 1000003, RoleID: 3, TeamID: 2}, {PlayerID: 4, UIN: 1000004, RoleID: 4, TeamID: 2}}
	battle, err := NewCompetitiveBattleWithRuleConfig(gameID, 801, 1, participants, CompetitiveRuleConfig{ConclusionPolicy: CompetitiveConclusionClientRule, PlayerLifecycle: CompetitivePlayerTimedRespawn, Objective: objective})
	if err != nil {
		t.Fatal(err)
	}
	return battle
}

// Shapes here are exact 0FA7/0FBA bodies. The production parsers remain in the
// integration tests; these checks isolate shared match state and new-round reset.
func TestV2TimedPlayerAuditRoundAndFailedRespawnBoundaries(t *testing.T) {
	death := []byte{0, 2, 0, 0, 0, 100, 0, 20, 0, 30, 0}
	relive := []byte{0, 2, 0, 0, 1, 44, 2, 3}
	for _, objective := range []CompetitiveObjectiveKind{CompetitiveObjectiveBun, CompetitiveObjectiveWrestle} {
		t.Run(objectiveNameV2(objective), func(t *testing.T) {
			first := v2TimedAuditBattle(t, 77, objective)
			first.ObserveTimedPlayerDeath(2, 2, death)
			if !first.RecordNativeRelay(0x0FA7, death) || first.RecordNativeRelay(0x0FA7, death) {
				t.Fatal("observation confused first relay with a duplicate")
			}
			if _, applied, err := first.RecordTimedPlayerDeath(2, death); err != nil || !applied {
				t.Fatalf("first reliable did not account fast observation: applied=%t err=%v", applied, err)
			}
			key := competitiveNativeRelayKey{schema: 0x0FA7, body: string(death)}
			oldObservation := first.nativeRelays[key]
			if applied, err := first.RecordTimedPlayerRespawn(2, relive); err != nil || !applied {
				t.Fatalf("first respawn: applied=%t err=%v", applied, err)
			}
			if applied, err := first.RecordTimedPlayerRespawn(2, relive); err != nil || applied {
				t.Fatalf("repeat respawn: applied=%t err=%v", applied, err)
			}
			if first.nativeRelays[key] != oldObservation || first.timedPlayerEpoch[2] != 1 {
				t.Fatal("fresh/repeat respawn changed the old death identity or advanced life twice")
			}
			if _, applied, err := first.RecordTimedPlayerDeath(2, death); err != nil || applied {
				t.Fatalf("old observed death reopened life: applied=%t err=%v", applied, err)
			}
			if err := first.RecordRescue(1, 2); err != nil {
				t.Fatalf("confirmed respawn no longer alive: %v", err)
			}
			second := v2TimedAuditBattle(t, 78, objective)
			second.ObserveTimedPlayerDeath(2, 2, death)
			if _, applied, err := second.RecordTimedPlayerDeath(2, death); err != nil || !applied {
				t.Fatalf("new battle swallowed identical native event: applied=%t err=%v", applied, err)
			}
			if err := second.RecordRescue(1, 2); err == nil {
				t.Fatal("new battle death was not applied")
			}
			if _, err := second.RecordTimedPlayerRespawn(99, relive); err == nil {
				t.Fatal("unknown target was accepted")
			}
			if applied, err := second.RecordTimedPlayerRespawn(2, relive); err != nil || !applied {
				t.Fatalf("failed attempt poisoned later valid respawn: applied=%t err=%v", applied, err)
			}
			third := v2TimedAuditBattle(t, 79, objective)
			third.ObserveTimedPlayerDeath(2, 2, death)
			third.ConcludeDraw()
			if _, err := third.RecordTimedPlayerRespawn(2, relive); err == nil {
				t.Fatal("concluded round respawn was accepted")
			}
			if third.timedPlayerEpoch[2] != 0 {
				t.Fatal("failed concluded respawn advanced life")
			}
		})
	}
}

func TestV2TimedPlayerAuditOtherAuthorDoesNotClaimHumanLife(t *testing.T) {
	death := []byte{0, 2, 0, 0, 0, 100, 0, 20, 0, 30, 0}
	relive := []byte{0, 2, 0, 0, 1, 44, 2, 3}
	for _, reporter := range []uint16{3, 30001} {
		battle := v2TimedAuditBattle(t, 77, CompetitiveObjectiveBun)
		battle.ObserveTimedPlayerDeath(reporter, 2, death)
		if _, err := battle.RecordTimedPlayerRespawn(2, relive); err != nil {
			t.Fatal(err)
		}
		if _, applied, err := battle.RecordTimedPlayerDeath(2, death); err != nil || !applied {
			t.Fatalf("reporter %d poisoned participant life: applied=%t err=%v", reporter, applied, err)
		}
	}
}

func TestV2TimedPlayerAuditPreservesOtherRuleRelayDedup(t *testing.T) {
	death := []byte{0, 2, 0, 0, 0, 100, 0, 20, 0, 30, 0}
	participants := []CompetitiveParticipant{{PlayerID: 1, RoleID: 1, TeamID: 1}, {PlayerID: 2, RoleID: 2, TeamID: 2}}
	for _, mapID := range []uint32{104, 1302, 1401} {
		config := CompetitiveRuleConfig{ConclusionPolicy: CompetitiveConclusionOrdinaryElimination, PlayerLifecycle: CompetitivePlayerPermanentElimination}
		if mapID != 104 {
			config.ConclusionPolicy = CompetitiveConclusionClientRule
			config.PlayerLifecycle = CompetitivePlayerNativeDurability
			config.NativeHitLimit = 4
		}
		battle, err := NewCompetitiveBattleWithRuleConfig(77, mapID, 1, participants, config)
		if err != nil {
			t.Fatal(err)
		}
		battle.ObserveTimedPlayerDeath(2, 2, death)
		if battle.UsesTimedPlayerAudit() || !battle.RecordNativeRelay(0x0FA7, death) || battle.RecordNativeRelay(0x0FA7, death) {
			t.Fatalf("map %d original first/repeated relay semantics changed", mapID)
		}
	}
}

func objectiveNameV2(objective CompetitiveObjectiveKind) string {
	if objective == CompetitiveObjectiveBun {
		return "bun"
	}
	return "wrestle"
}
