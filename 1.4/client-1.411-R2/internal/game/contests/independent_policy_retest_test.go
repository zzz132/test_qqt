package contests_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	c "qqtang/internal/game/contests"
)

const independentManifest = "be6e810fb93b70349f0709b51972cd815b338e68a4f28cb8e729d6903b2b6ccc"

func independentPolicyRun() c.Result {
	start := time.Date(2026, 10, 24, 0, 1, 2, 0, time.UTC)
	return c.Result{
		ReplayRequirement: c.ReplayEvidenceNativeMatchV1, RuleVersion: c.CurrentRuleVersion,
		ID: strings.Repeat("4", 32), UIN: 42, Kind: c.Speedrun, MapID: 1601, CurrentMapID: 1602,
		StartedAt: start, FinishedAt: start.Add(time.Minute), Status: "cleared",
		AttemptDay: "2026-10-24", ResultDay: "2026-10-24", ElapsedMS: 60000, RecordingMS: 60000,
		ClearedStages: 2, InformationComplete: true,
		VideoComplete: true, ArchiveSHA256: independentManifest, ServerDataComplete: true,
		ServerDataSHA256: independentManifest, ServerDataStatus: "complete",
	}
}

func independentPolicyProof(t *testing.T, run c.Result, state c.NativeEvidenceVerificationState) c.BoundNativeEvidence {
	t.Helper()
	binding, err := c.SnapshotNativeRunBinding(run)
	if err != nil {
		t.Fatal(err)
	}
	proof, err := c.BindNativeEvidenceFromTrustedReport(c.NativeEvidenceReport{
		Run: binding, SourceVersion: c.NativeMatchEvidenceSourceV1, ManifestSHA256: independentManifest,
		Source: c.NativeSourceUploaded, Playback: c.NativePlaybackUnavailable, Verification: state,
	})
	if err != nil {
		t.Fatal(err)
	}
	return proof
}

func independentFrozenExpectation(t *testing.T, legacy bool) c.NativeEvidenceExpectation {
	t.Helper()
	fixture := `{"Requirement":"native-match-data-v1","ManifestSHA256":"be6e810fb93b70349f0709b51972cd815b338e68a4f28cb8e729d6903b2b6ccc","Run":{"ID":"44444444444444444444444444444444","UIN":42,"MapID":1601,"Kind":"speedrun","RuleVersion":"contests-20261010-v1","StartedUTC":"2026-10-24T00:01:02Z","AttemptDay":"2026-10-24"}}`
	if legacy {
		fixture = `{"Requirement":"","ManifestSHA256":"","Run":{"ID":"66666666666666666666666666666666","UIN":43,"MapID":1601,"Kind":"speedrun","RuleVersion":"contests-20261010-v1","StartedUTC":"2026-10-24T00:01:02Z","AttemptDay":"2026-10-24"}}`
	}
	var expected c.NativeEvidenceExpectation
	if err := json.Unmarshal([]byte(fixture), &expected); err != nil {
		t.Fatal(err)
	}
	return expected
}

func independentPolicyEval(t *testing.T, run c.Result, proof *c.BoundNativeEvidence) c.ReplayEvidenceDecision {
	return c.EvaluateReplayEvidence(run, independentFrozenExpectation(t, false), proof)
}

func TestIndependentReplayPolicyTrustedDataAndPlaybackSeparate(t *testing.T) {
	run := independentPolicyRun()
	partial := independentPolicyProof(t, run, c.NativeVerificationPartial)
	if decision := independentPolicyEval(t, run, &partial); decision.AllowRanking || decision.RequirementSatisfied {
		t.Fatalf("native partial proof escaped gate via old complete flags: %+v", decision)
	}
	complete := independentPolicyProof(t, run, c.NativeVerificationComplete)
	if decision := independentPolicyEval(t, run, &complete); !decision.AllowRanking || decision.Playback != c.NativePlaybackUnavailable {
		t.Fatalf("playback failure wrongly invalidated separately verified complete data: %+v", decision)
	}
	var fromClient c.BoundNativeEvidence
	if err := json.Unmarshal([]byte(`{"bound":true,"verification":"complete-verified"}`), &fromClient); err == nil {
		t.Fatal("client JSON constructed a proof")
	}
	if decision := independentPolicyEval(t, run, &fromClient); decision.AllowRanking {
		t.Fatal("failed JSON became a valid proof")
	}
}

func TestIndependentReplayPolicyRunClockAndManifestStillBound(t *testing.T) {
	run := independentPolicyRun()
	complete := independentPolicyProof(t, run, c.NativeVerificationComplete)
	for _, change := range []struct {
		name  string
		apply func(*c.Result)
	}{
		{"cross_run", func(r *c.Result) { r.ID = strings.Repeat("5", 32) }},
		{"other_uin", func(r *c.Result) { r.UIN++ }},
		{"clock_1ns", func(r *c.Result) { r.FinishedAt = r.FinishedAt.Add(time.Nanosecond) }},
		{"other_stage", func(r *c.Result) { r.CurrentMapID++ }},
	} {
		t.Run(change.name, func(t *testing.T) {
			changed := run
			change.apply(&changed)
			if decision := independentPolicyEval(t, changed, &complete); decision.AllowRanking || decision.RequirementSatisfied {
				t.Fatalf("different native binding passed: %+v", decision)
			}
		})
	}
	wrongExpected := independentFrozenExpectation(t, false)
	wrongExpected.ManifestSHA256 = strings.Repeat("f", 64)
	wrong := c.EvaluateReplayEvidence(run, wrongExpected, &complete)
	if wrong.AllowRanking || wrong.RequirementSatisfied {
		t.Fatal("independent manifest mismatch accepted")
	}
}

func TestIndependentReplayPolicyRejectsFrozenNativeRequirementDowngrade(t *testing.T) {
	run := independentPolicyRun()
	partial := independentPolicyProof(t, run, c.NativeVerificationPartial)
	for _, downgrade := range []c.ReplayEvidenceRequirement{"", c.ReplayEvidenceLegacy} {
		for _, context := range []struct {
			name     string
			evidence *c.BoundNativeEvidence
		}{
			{"partial_proof", &partial}, {"missing_proof", nil},
		} {
			t.Run(string(downgrade)+"_"+context.name, func(t *testing.T) {
				changed := run
				changed.ReplayRequirement = downgrade // simulate metadata field lost/downgraded after Start freeze
				decision := independentPolicyEval(t, changed, context.evidence)
				if decision.AllowRanking || decision.RequirementSatisfied || decision.LegacyRules {
					t.Fatalf("sealed native-manifest context downgraded to legacy: %+v", decision)
				}
			})
		}
	}
}

func TestIndependentReplayPolicyUntouchedLegacyStillDelegates(t *testing.T) {
	leader, lower := independentPolicyRun(), independentPolicyRun()
	leader.ReplayRequirement, lower.ReplayRequirement = "", ""
	lower.UIN, lower.ID, lower.ElapsedMS = 43, strings.Repeat("6", 32), 61000
	lower.VideoComplete, lower.ServerDataComplete = false, false
	lower.ArchiveSHA256, lower.ServerDataSHA256 = "", ""
	decision := c.EvaluateReplayEvidence(lower, independentFrozenExpectation(t, true), nil)
	ranks := c.Rank(c.Speedrun, []c.Result{leader, lower})
	if !decision.LegacyRules || !decision.AllowRanking || len(ranks) != 2 || ranks[1].Rank != 2 {
		t.Fatalf("historical info-only second place changed: decision=%+v ranks=%+v", decision, ranks)
	}
}
