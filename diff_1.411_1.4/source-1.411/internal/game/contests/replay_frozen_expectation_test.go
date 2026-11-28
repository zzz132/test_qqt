package contests_test

import (
	"strings"
	"testing"
	"time"

	c "qqtang/internal/game/contests"
)

func TestReplayEvidenceFrozenRequirementPrecedesLegacyDispatch(t *testing.T) {
	r := policyRun(c.Speedrun)
	expected := policyExpected(c.Speedrun) // independent creation fixture, never re-derived after mutations
	partialReport := policyReport(t, r)
	partialReport.Verification = c.NativeVerificationPartial
	partial := bindPolicyReport(t, partialReport)
	complete := bindPolicyReport(t, policyReport(t, r))
	for _, value := range []c.ReplayEvidenceRequirement{"", c.ReplayEvidenceLegacy, "native-match-data-v2"} {
		for _, proof := range []struct {
			name     string
			evidence *c.BoundNativeEvidence
		}{
			{"nil", nil}, {"partial", &partial}, {"complete", &complete},
		} {
			t.Run(string(value)+"_"+proof.name, func(t *testing.T) {
				changed := r
				changed.ReplayRequirement = value
				changed.VideoComplete, changed.ServerDataComplete, changed.InformationComplete = true, true, true
				changed.ArchiveSHA256, changed.ServerDataSHA256 = policyManifest, policyManifest
				d := c.EvaluateReplayEvidence(changed, expected, proof.evidence)
				if d.AllowRanking || d.LegacyRules || d.RequirementSatisfied || d.Requirement != c.ReplayEvidenceNativeMatchV1 {
					t.Fatalf("frozen native requirement downgraded: %+v", d)
				}
			})
		}
	}
	for _, proof := range []*c.BoundNativeEvidence{nil, &partial} {
		if d := c.EvaluateReplayEvidence(r, expected, proof); d.AllowRanking || d.RequirementSatisfied {
			t.Fatal("unchanged native run accepted missing/partial proof")
		}
	}
}

func TestReplayEvidenceFrozenExpectationMissingUnknownOrCrossRunRejected(t *testing.T) {
	r := policyRun(c.Speedrun)
	complete := bindPolicyReport(t, policyReport(t, r))
	for _, tc := range []struct {
		name   string
		change func(*c.NativeEvidenceExpectation)
	}{
		{"zero", func(v *c.NativeEvidenceExpectation) { *v = c.NativeEvidenceExpectation{} }},
		{"unknown_requirement", func(v *c.NativeEvidenceExpectation) { v.Requirement = "native-match-data-v2" }},
		{"missing_run", func(v *c.NativeEvidenceExpectation) { v.Run = c.ReplayRunIdentity{} }},
		{"run", func(v *c.NativeEvidenceExpectation) { v.Run.ID = strings.Repeat("3", 32) }},
		{"uin", func(v *c.NativeEvidenceExpectation) { v.Run.UIN++ }},
		{"map", func(v *c.NativeEvidenceExpectation) { v.Run.MapID++ }},
		{"kind", func(v *c.NativeEvidenceExpectation) { v.Run.Kind = c.Damage; v.Run.MapID = c.DamageMapID }},
		{"rule", func(v *c.NativeEvidenceExpectation) { v.Run.RuleVersion = "another-frozen-rule" }},
		{"missing_native_rule", func(v *c.NativeEvidenceExpectation) { v.Run.RuleVersion = "" }},
		{"attempt_day", func(v *c.NativeEvidenceExpectation) { v.Run.AttemptDay = "2026-10-25" }},
		{"start", func(v *c.NativeEvidenceExpectation) { v.Run.StartedUTC = "2026-10-24T01:02:03.005Z" }},
		{"noncanonical_start", func(v *c.NativeEvidenceExpectation) { v.Run.StartedUTC = "2026-10-24T10:02:03.004+09:00" }},
		{"combat_hp", func(v *c.NativeEvidenceExpectation) { v.Run.CombatHP++ }},
		{"combat_points", func(v *c.NativeEvidenceExpectation) { v.Run.CombatPoints++ }},
		{"combat_role", func(v *c.NativeEvidenceExpectation) { v.Run.CombatRole++ }},
		{"combat_tier", func(v *c.NativeEvidenceExpectation) { v.Run.CombatTierKnown, v.Run.CombatTier = true, 32 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			expected := policyExpected(c.Speedrun)
			tc.change(&expected)
			for _, proof := range []*c.BoundNativeEvidence{nil, &complete} {
				d := c.EvaluateReplayEvidence(r, expected, proof)
				if d.AllowRanking || d.LegacyRules || d.RequirementSatisfied {
					t.Fatalf("invalid independent expectation accepted: %+v", d)
				}
			}
		})
	}
}

func TestReplayEvidenceFrozenLegacyRequiresIndependentIdentity(t *testing.T) {
	original := policyRun(c.Speedrun)
	complete := bindPolicyReport(t, policyReport(t, original))
	for _, requirement := range []c.ReplayEvidenceRequirement{"", c.ReplayEvidenceLegacy} {
		r := original
		r.ReplayRequirement = requirement
		expected := policyExpected(c.Speedrun)
		expected.Requirement, expected.ManifestSHA256 = requirement, ""
		d := c.EvaluateReplayEvidence(r, expected, nil)
		if !d.LegacyRules || !d.RequirementSatisfied || !d.AllowRanking {
			t.Fatalf("genuine frozen legacy context denied: %+v", d)
		}
		for _, mutation := range []struct {
			name   string
			change func(*c.Result)
		}{
			{"different_run", func(v *c.Result) { v.ID = strings.Repeat("4", 32) }},
			{"different_uin", func(v *c.Result) { v.UIN++ }},
			{"different_map", func(v *c.Result) { v.MapID++ }},
			{"different_start", func(v *c.Result) { v.StartedAt = v.StartedAt.Add(time.Nanosecond) }},
			{"requirement_removed_or_added", func(v *c.Result) {
				if requirement == "" {
					v.ReplayRequirement = c.ReplayEvidenceLegacy
				} else {
					v.ReplayRequirement = ""
				}
			}},
		} {
			t.Run(string(requirement)+"_"+mutation.name, func(t *testing.T) {
				changed := r
				mutation.change(&changed)
				if d := c.EvaluateReplayEvidence(changed, expected, nil); d.AllowRanking || d.LegacyRules || d.RequirementSatisfied {
					t.Fatalf("cross-run legacy context passed: %+v", d)
				}
			})
		}
		for _, invalid := range []c.NativeEvidenceExpectation{{}, {Requirement: "future"}} {
			if d := c.EvaluateReplayEvidence(r, invalid, nil); d.AllowRanking || d.LegacyRules || d.RequirementSatisfied {
				t.Fatal("missing/unknown context silently became legacy")
			}
		}
		conflictingManifest := expected
		conflictingManifest.ManifestSHA256 = policyManifest
		if d := c.EvaluateReplayEvidence(r, conflictingManifest, nil); d.AllowRanking || d.LegacyRules || d.Reason != "legacy_native_context_conflict" {
			t.Fatal("sealed native manifest silently delegated legacy")
		}
		if d := c.EvaluateReplayEvidence(r, expected, &complete); d.AllowRanking || d.LegacyRules || d.Reason != "legacy_native_context_conflict" {
			t.Fatal("bound native proof silently delegated legacy")
		}
	}
}
