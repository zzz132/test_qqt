package securityaudit

import (
	"encoding/json"
	"testing"
	"time"
)

func TestMinimumVictoryUsesEveryExistingExactMapBoundary(t *testing.T) {
	count := 0
	for _, rule := range AdventureRules() {
		for index, seconds := range rule.Seconds {
			mapID := rule.FirstMapID + uint32(index)
			minimum := time.Duration(seconds) * time.Second
			proof, valid := NewMinimumVictoryEvidence(7, 8, mapID, 42, minimum-time.Nanosecond)
			if !valid || proof.MinimumMS != seconds*1000 || ValidateMinimumVictoryEvidence(7, []MinimumVictoryEvidence{proof}) != nil {
				t.Fatal("existing map threshold changed", mapID, proof)
			}
			for _, duration := range []time.Duration{-time.Nanosecond, minimum, minimum + time.Nanosecond} {
				if _, valid := NewMinimumVictoryEvidence(7, 8, mapID, 42, duration); valid {
					t.Fatal("negative clock/equality/ordinary completion was accused", mapID, duration)
				}
			}
			count++
		}
	}
	if count != 43 {
		t.Fatal("minimum table changed without a new reviewed oracle", count)
	}
}

// The 2026-11-18 user table must be exact per route and stage, including the
// retained MinimumHP values.
func TestMinimumVictoryNewStageFloorsMatchUserTableExactly(t *testing.T) {
	want := []struct {
		first      uint32
		hp         uint32
		seconds    []uint32
		firstMapID uint32
	}{
		{1601, 700, []uint32{9, 40, 50, 38, 40, 20}, 1601},
		{1607, 1900, []uint32{20, 25, 20, 33, 21}, 1607},
		{1612, 1400, []uint32{13, 17, 18, 20}, 1612},
		{1616, 1900, []uint32{20, 20, 20, 40, 14, 30, 40}, 1616},
		{1623, 1900, []uint32{16, 12, 12, 12, 20}, 1623},
		{1628, 2600, []uint32{12, 12, 11, 17, 27}, 1628},
		{1633, 2600, []uint32{12, 20, 14, 30}, 1633},
		{1800, 4000, []uint32{20, 25, 27, 29, 48}, 1800},
		{1649, 2100, []uint32{10, 13}, 1649},
	}
	rules := AdventureRules()
	if len(rules) != len(want) {
		t.Fatalf("route count %d", len(rules))
	}
	for index, expected := range want {
		rule := rules[index]
		if rule.FirstMapID != expected.firstMapID || rule.MinimumHP != expected.hp || len(rule.Seconds) != len(expected.seconds) {
			t.Fatalf("route %s header changed: %+v", rule.Name, rule)
		}
		for stage, seconds := range expected.seconds {
			if rule.Seconds[stage] != seconds {
				t.Fatalf("%s stage%d = %ds want %ds", rule.Name, stage+1, rule.Seconds[stage], seconds)
			}
			mapID := rule.FirstMapID + uint32(stage)
			limit := time.Duration(seconds) * time.Second
			if _, valid := NewMinimumVictoryEvidence(7, 8, mapID, 42, limit-time.Nanosecond); !valid {
				t.Fatalf("map%d one nanosecond under %ds was not accused", mapID, seconds)
			}
			if _, valid := NewMinimumVictoryEvidence(7, 8, mapID, 42, 0); !valid {
				t.Fatalf("map%d zero-clock completion lost its accusation", mapID)
			}
			for _, duration := range []time.Duration{limit, limit + time.Nanosecond} {
				if _, valid := NewMinimumVictoryEvidence(7, 8, mapID, 42, duration); valid {
					t.Fatalf("map%d equality/over %s was accused", mapID, duration)
				}
			}
		}
	}
}

// Proofs already durable under the audited 2026-10-15 table must keep verifying
// against that exact version+hash. A mixed generation, an unknown version or a
// self-declared threshold is rejected.
func TestMinimumVictoryLegacyGenerationVerifiesOnlyItsOwnExactTable(t *testing.T) {
	if CurrentAdventurePolicyGeneration().Version == LegacyAdventurePolicyGeneration().Version ||
		AdventureMinimumPolicySHA256() == LegacyAdventureMinimumPolicySHA256() {
		t.Fatal("new rule reused the legacy generation identity")
	}
	// Map 1601 was 10s in the legacy table and 9s now.
	legacyProof, valid := NewLegacyMinimumVictoryEvidence(7, 8, 1601, 42, 9*time.Second+500*time.Millisecond)
	if !valid || legacyProof.MinimumMS != 10000 || legacyProof.PolicyVersion != AdventurePolicyVersion || legacyProof.PolicySHA256 != LegacyAdventureMinimumPolicySHA256() {
		t.Fatal("legacy proof not rebuilt from its own table", legacyProof)
	}
	if err := ValidateMinimumVictoryEvidence(7, []MinimumVictoryEvidence{legacyProof}); err != nil {
		t.Fatal("already durable legacy proof lost validation", err)
	}
	// The same clock now exceeds the current 9s floor, so it is not evidence.
	if _, valid := NewMinimumVictoryEvidence(7, 8, 1601, 42, 9*time.Second+500*time.Millisecond); valid {
		t.Fatal("new rule accepted a clock above its own floor")
	}
	for _, mutate := range []func(*MinimumVictoryEvidence){
		func(p *MinimumVictoryEvidence) { p.MinimumMS++ },
		func(p *MinimumVictoryEvidence) { p.MinimumMS-- },
		func(p *MinimumVictoryEvidence) { p.PolicyVersion = "20260101-self-declared" },
		func(p *MinimumVictoryEvidence) { p.PolicySHA256 = AdventureMinimumPolicySHA256() },
		func(p *MinimumVictoryEvidence) { p.PolicySHA256 = "unknown" },
	} {
		altered := legacyProof
		mutate(&altered)
		if err := ValidateMinimumVictoryEvidence(7, []MinimumVictoryEvidence{altered}); err == nil {
			t.Fatal("tampered/unknown legacy generation accepted", altered)
		}
	}
	// A legacy proof for a stage absent from the legacy table is also rejected.
	missing, valid := newMinimumVictoryEvidenceFor(LegacyAdventurePolicyGeneration(), 7, 8, 1637, 42, time.Second)
	if valid || missing != (MinimumVictoryEvidence{}) {
		t.Fatal("legacy table gained an unlisted stage", missing)
	}
}

func TestMinimumVictoryRejectsMixedGenerationChangedTableAndDuplicatedStage(t *testing.T) {
	proof, valid := NewMinimumVictoryEvidence(7, 8, 1601, 42, time.Second)
	if !valid {
		t.Fatal("original threshold unavailable")
	}
	for _, mutate := range []func(*MinimumVictoryEvidence){
		func(p *MinimumVictoryEvidence) { p.GameID++ },
		func(p *MinimumVictoryEvidence) { p.StageID = 0 },
		func(p *MinimumVictoryEvidence) { p.ItemSeed = 0 },
		func(p *MinimumVictoryEvidence) { p.MapID = 0 },
		func(p *MinimumVictoryEvidence) { p.ElapsedNS = -1 },
		func(p *MinimumVictoryEvidence) { p.ElapsedNS = int64(10 * time.Second) },
		func(p *MinimumVictoryEvidence) { p.MinimumMS++ },
		func(p *MinimumVictoryEvidence) { p.PolicyVersion = "unknown" },
		func(p *MinimumVictoryEvidence) { p.PolicySHA256 = "unknown" },
	} {
		altered := proof
		mutate(&altered)
		if ValidateMinimumVictoryEvidence(7, []MinimumVictoryEvidence{altered}) == nil {
			t.Fatal("unbound minimum-time evidence accepted", altered)
		}
	}
	if ValidateMinimumVictoryEvidence(7, []MinimumVictoryEvidence{proof, proof}) == nil {
		t.Fatal("duplicated stage proof accepted")
	}
}

func TestMagicTwoFifthFloorPreservesPreviousProofs(t *testing.T) {
	old := previousAdventureStageFloorGeneration()
	if old.sha256() != "0b5588b3e3dfca5058695bd330236f4c3b97d46acee89f329b769782d0aea8f4" {
		t.Fatal("frozen 20261118 policy hash changed", old.sha256())
	}
	current := CurrentAdventurePolicyGeneration()
	for i, rule := range old.Rules {
		for j, seconds := range rule.Seconds {
			want := seconds
			if rule.FirstMapID == 1607 && j == 4 {
				want = 21
			}
			if current.Rules[i].Seconds[j] != want {
				t.Fatalf("unexpected change map %d", rule.FirstMapID+uint32(j))
			}
		}
	}
	for _, elapsed := range []time.Duration{21*time.Second - time.Nanosecond, 21 * time.Second, 22 * time.Second, 23*time.Second - time.Nanosecond, 23 * time.Second} {
		proof, valid := newMinimumVictoryEvidenceFor(old, 7, 8, 1611, 42, elapsed)
		if valid != (elapsed < 23*time.Second) {
			t.Fatal("old boundary", elapsed)
		}
		if valid {
			var restored MinimumVictoryEvidence
			encoded, err := json.Marshal(proof)
			if err != nil {
				t.Fatal(err)
			}
			if err = json.Unmarshal(encoded, &restored); err != nil {
				t.Fatal(err)
			}
			if err = ValidateMinimumVictoryEvidence(7, []MinimumVictoryEvidence{restored}); err != nil {
				t.Fatal("old serialized pending/held proof rejected", err)
			}
			if err := ValidateMinimumVictoryEvidence(7, []MinimumVictoryEvidence{proof}); err != nil {
				t.Fatal(err)
			}
			tampered := proof
			tampered.PolicySHA256 = current.sha256()
			if ValidateMinimumVictoryEvidence(7, []MinimumVictoryEvidence{tampered}) == nil {
				t.Fatal("mixed generation accepted")
			}
		}
		_, valid = NewMinimumVictoryEvidence(7, 8, 1611, 42, elapsed)
		if valid != (elapsed < 21*time.Second) {
			t.Fatal("new boundary", elapsed)
		}
	}
}
