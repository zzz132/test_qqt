package contests_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	c "qqtang/internal/game/contests"
)

const policyManifest = "a9f5e34d3308bcda38b26503447adc16991a1c2d2b37b03953860ff03a12cf95"

// These are synthetic verifier reports, not a native recording fixture or an
// implementation of the independent source verifier still needed by callers.
func policyRun(kind c.Kind) c.Result {
	start := time.Date(2026, 10, 24, 1, 2, 3, 4000000, time.UTC)
	tier := byte(32)
	r := c.Result{ReplayRequirement: c.ReplayEvidenceNativeMatchV1, RuleVersion: c.CurrentRuleVersion,
		ID: strings.Repeat("1", 32), UIN: 2, Kind: kind, MapID: 1601, CurrentMapID: 1602,
		AttemptDay: "2026-10-24", ResultDay: "2026-10-24", StartedAt: start, FinishedAt: start.Add(2 * time.Minute),
		Status: "cleared", ElapsedMS: 120000, RecordingMS: 120000, ClearedStages: 2, InformationComplete: true}
	if kind == c.Damage {
		r.MapID, r.CurrentMapID, r.Damage = c.DamageMapID, c.DamageClientMapID, 123456
	}
	if kind == c.LowTier {
		r.CombatTier, r.CombatHP, r.CombatRole, r.CombatPoints = &tier, 100, 3, 580
	}
	return r
}

func policyReport(t *testing.T, r c.Result) c.NativeEvidenceReport {
	t.Helper()
	binding, err := c.SnapshotNativeRunBinding(r)
	if err != nil {
		t.Fatal(err)
	}
	return c.NativeEvidenceReport{Run: binding, SourceVersion: c.NativeMatchEvidenceSourceV1,
		ManifestSHA256: policyManifest, Source: c.NativeSourceUploaded, Playback: c.NativePlaybackReady,
		Verification: c.NativeVerificationComplete}
}

func bindPolicyReport(t *testing.T, report c.NativeEvidenceReport) c.BoundNativeEvidence {
	t.Helper()
	e, err := c.BindNativeEvidenceFromTrustedReport(report)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

// This expectation is a separate creation fixture. Never construct it from
// the mutable Result passed to policyEvaluate, including in downgrade tests.
func policyExpected(kind c.Kind) c.NativeEvidenceExpectation {
	identity := c.ReplayRunIdentity{ID: strings.Repeat("1", 32), UIN: 2, MapID: 1601, Kind: kind,
		RuleVersion: c.CurrentRuleVersion, AttemptDay: "2026-10-24", StartedUTC: "2026-10-24T01:02:03.004Z"}
	if kind == c.Damage {
		identity.MapID = c.DamageMapID
	}
	if kind == c.LowTier {
		identity.CombatTierKnown, identity.CombatTier = true, 32
		identity.CombatHP, identity.CombatPoints, identity.CombatRole = 100, 580, 3
	}
	return c.NativeEvidenceExpectation{Requirement: c.ReplayEvidenceNativeMatchV1, Run: identity, ManifestSHA256: policyManifest}
}

func policyEvaluate(r c.Result, e *c.BoundNativeEvidence) c.ReplayEvidenceDecision {
	return c.EvaluateReplayEvidence(r, policyExpected(c.Speedrun), e)
}

func TestReplayEvidencePolicyFreezeAndLegacyDelegation(t *testing.T) {
	for _, value := range []c.ReplayEvidenceRequirement{"", c.ReplayEvidenceLegacy, c.ReplayEvidenceNativeMatchV1} {
		t.Run("accepted_"+string(value), func(t *testing.T) {
			got, err := c.FreezeReplayEvidenceRequirement(value)
			if err != nil || got != value {
				t.Fatalf("freeze changed requirement: %q %v", got, err)
			}
		})
	}
	for _, value := range []c.ReplayEvidenceRequirement{"native-match-data-v2", "NATIVE-MATCH-DATA-V1", " legacy", "none"} {
		t.Run("unknown_"+string(value), func(t *testing.T) {
			got, err := c.FreezeReplayEvidenceRequirement(value)
			if err == nil || got != value {
				t.Fatal("unknown requirement downgraded on ignored error")
			}
			r := policyRun(c.Speedrun)
			r.ReplayRequirement = got
			d := policyEvaluate(r, nil)
			if d.AllowRanking || d.LegacyRules || d.RequirementSatisfied || d.Reason != "unknown_requirement" {
				t.Fatalf("unknown requirement passed: %+v", d)
			}
		})
	}
	for _, value := range []c.ReplayEvidenceRequirement{"", c.ReplayEvidenceLegacy} {
		r := policyRun(c.Speedrun)
		r.ReplayRequirement = value
		// Delegation preserves the old no-replay pending-first behavior; this
		// decision alone is never permission to replace the existing Rank gate.
		expected := policyExpected(c.Speedrun)
		expected.Requirement = value
		expected.ManifestSHA256 = ""
		d := c.EvaluateReplayEvidence(r, expected, nil)
		rows := c.Rank(c.Speedrun, []c.Result{r})
		if !d.LegacyRules || !d.AllowRanking || d.ScoreReviewState != "legacy_rules" || len(rows) != 1 || !rows[0].PendingFirstPlace || rows[0].Rank != 0 {
			t.Fatal("legacy gate was replaced by policy delegation")
		}
		b, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		if value == "" && strings.Contains(string(b), "replay_requirement") {
			t.Fatal("legacy absent field changed JSON encoding")
		}
		var restored c.Result
		if err := json.Unmarshal(b, &restored); err != nil || restored.ReplayRequirement != value {
			t.Fatal("frozen requirement did not roundtrip")
		}
	}
}

func TestReplayEvidencePolicyNoLegacyFlagsOrLowerRankBypass(t *testing.T) {
	for flags := 0; flags < 8; flags++ {
		t.Run(fmt.Sprint(flags), func(t *testing.T) {
			r := policyRun(c.Speedrun)
			r.InformationComplete, r.VideoComplete, r.ServerDataComplete = flags&1 != 0, flags&2 != 0, flags&4 != 0
			r.ArchiveSHA256, r.ServerDataSHA256, r.ServerDataStatus, r.ReplayState = policyManifest, policyManifest, "complete", "verified"
			for _, e := range []*c.BoundNativeEvidence{nil, new(c.BoundNativeEvidence)} {
				d := policyEvaluate(r, e)
				if d.AllowRanking || d.RequirementSatisfied || d.Reason != "missing_trusted_native_proof" {
					t.Fatalf("flags bypassed native requirement: %+v", d)
				}
			}
		})
	}
	leader, lower := policyRun(c.Speedrun), policyRun(c.Speedrun)
	leader.ReplayRequirement, leader.VideoComplete, leader.ArchiveSHA256 = "", true, policyManifest
	lower.UIN, lower.ID, lower.ElapsedMS = 3, strings.Repeat("2", 32), 121000
	rows := c.Rank(c.Speedrun, []c.Result{leader, lower})
	if len(rows) != 2 || rows[1].Rank != 2 {
		t.Fatal("fixture did not exercise actual old rank-two exception")
	}
	if d := policyEvaluate(lower, nil); d.AllowRanking || d.RequirementSatisfied {
		t.Fatal("old lower-rank exception bypassed new requirement")
	}
	var fromClient c.BoundNativeEvidence
	if err := json.Unmarshal([]byte(`{"complete":true,"bound":true}`), &fromClient); err == nil {
		t.Fatal("client naked-complete receipt deserialized as trusted evidence")
	}
	if d := policyEvaluate(lower, &fromClient); d.AllowRanking {
		t.Fatal("client receipt satisfied policy")
	}
}

func TestReplayEvidencePolicySeparatesSourcePlaybackVerificationAndScore(t *testing.T) {
	r := policyRun(c.Speedrun)
	for _, tc := range []struct {
		name         string
		source       c.NativeEvidenceSourceState
		playback     c.NativeEvidencePlaybackState
		verification c.NativeEvidenceVerificationState
		allow        bool
	}{
		{"missing", c.NativeSourceMissing, c.NativePlaybackUnavailable, c.NativeVerificationUnverified, false},
		{"uploading", c.NativeSourceUploading, c.NativePlaybackUnavailable, c.NativeVerificationRunning, false},
		{"uploaded_only", c.NativeSourceUploaded, c.NativePlaybackUnavailable, c.NativeVerificationUnverified, false},
		{"playable_only", c.NativeSourceUploaded, c.NativePlaybackReady, c.NativeVerificationUnverified, false},
		{"verifying", c.NativeSourceUploaded, c.NativePlaybackReady, c.NativeVerificationRunning, false},
		{"partial", c.NativeSourceUploaded, c.NativePlaybackReady, c.NativeVerificationPartial, false},
		{"failed", c.NativeSourceUploaded, c.NativePlaybackReady, c.NativeVerificationFailed, false},
		{"upload_failed", c.NativeSourceFailed, c.NativePlaybackUnavailable, c.NativeVerificationFailed, false},
		{"verified_not_playable", c.NativeSourceUploaded, c.NativePlaybackUnavailable, c.NativeVerificationComplete, true},
		{"verified_playable", c.NativeSourceUploaded, c.NativePlaybackReady, c.NativeVerificationComplete, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			report := policyReport(t, r)
			report.Source, report.Playback, report.Verification = tc.source, tc.playback, tc.verification
			e := bindPolicyReport(t, report)
			d := policyEvaluate(r, &e)
			if d.Source != tc.source || d.Playback != tc.playback || d.Verification != tc.verification || d.AllowRanking != tc.allow || d.RequirementSatisfied != tc.allow {
				t.Fatalf("states conflated: %+v", d)
			}
		})
	}
	t.Run("complete_data_not_score_audit", func(t *testing.T) {
		incomplete := r
		incomplete.InformationComplete = false
		e := bindPolicyReport(t, policyReport(t, incomplete))
		d := policyEvaluate(incomplete, &e)
		if !d.RequirementSatisfied || d.AllowRanking || d.ScoreReviewState != "audit_incomplete" {
			t.Fatalf("data verification skipped existing audit: %+v", d)
		}
	})
	for _, tc := range []struct {
		name  string
		run   c.Result
		allow bool
	}{
		{"speedrun", r, true}, {"damage", policyRun(c.Damage), true}, {"lowtier", policyRun(c.LowTier), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := bindPolicyReport(t, policyReport(t, tc.run))
			d := c.EvaluateReplayEvidence(tc.run, policyExpected(c.Kind(tc.name)), &e)
			if !d.RequirementSatisfied || d.AllowRanking != tc.allow || d.ScoreReviewState != "eligible" {
				t.Fatalf("complete bound native proof rejected: %+v", d)
			}
		})
	}
	for _, name := range []string{"failed_speed", "zero_damage", "over_damage_time"} {
		t.Run(name, func(t *testing.T) {
			bad := r
			switch name {
			case "failed_speed":
				bad.Status = "failed"
			case "zero_damage":
				bad = policyRun(c.Damage)
				bad.Damage = 0
			case "over_damage_time":
				bad = policyRun(c.Damage)
				bad.ElapsedMS = 300001
			}
			e := bindPolicyReport(t, policyReport(t, bad))
			expected := policyExpected(c.Speedrun)
			if name != "failed_speed" {
				expected = policyExpected(c.Damage)
			}
			d := c.EvaluateReplayEvidence(bad, expected, &e)
			if !d.RequirementSatisfied || d.AllowRanking || d.ScoreReviewState != "ineligible_score" {
				t.Fatalf("source proof overrode score conditions: %+v", d)
			}
		})
	}
}

func TestReplayEvidencePolicyBindsImmutableRunAndScore(t *testing.T) {
	r := policyRun(c.LowTier)
	evaluate := func(run c.Result, proof *c.BoundNativeEvidence) c.ReplayEvidenceDecision {
		return c.EvaluateReplayEvidence(run, policyExpected(c.LowTier), proof)
	}
	e := bindPolicyReport(t, policyReport(t, r))
	mutations := []struct {
		name   string
		change func(*c.Result)
	}{
		{"run", func(v *c.Result) { v.ID = strings.Repeat("3", 32) }},
		{"uin", func(v *c.Result) { v.UIN++ }},
		{"map", func(v *c.Result) { v.MapID++ }},
		{"current_map", func(v *c.Result) { v.CurrentMapID++ }},
		{"kind", func(v *c.Result) { v.Kind = c.Speedrun }},
		{"rule", func(v *c.Result) { v.RuleVersion = "contests-next-rule" }},
		{"outcome", func(v *c.Result) { v.Status = "quit" }},
		{"attempt_day", func(v *c.Result) { v.AttemptDay = "2026-10-25" }},
		{"result_day", func(v *c.Result) { v.ResultDay = "2026-10-25" }},
		{"started", func(v *c.Result) { v.StartedAt = v.StartedAt.Add(time.Millisecond) }},
		{"finished", func(v *c.Result) { v.FinishedAt = v.FinishedAt.Add(time.Millisecond) }},
		{"elapsed", func(v *c.Result) { v.ElapsedMS++ }},
		{"recording_time", func(v *c.Result) { v.RecordingMS++ }},
		{"stages", func(v *c.Result) { v.ClearedStages++ }},
		{"damage", func(v *c.Result) { v.Damage++ }},
		{"tier", func(v *c.Result) { tier := byte(33); v.CombatTier = &tier }},
		{"missing_tier", func(v *c.Result) { v.CombatTier = nil }},
		{"hp", func(v *c.Result) { v.CombatHP++ }},
		{"role", func(v *c.Result) { v.CombatRole++ }},
		{"points", func(v *c.Result) { v.CombatPoints++ }},
		{"information_audit", func(v *c.Result) { v.InformationComplete = false }},
	}
	for _, mutation := range mutations {
		t.Run(mutation.name, func(t *testing.T) {
			changed := r
			mutation.change(&changed)
			d := evaluate(changed, &e)
			if d.RequirementSatisfied || d.AllowRanking {
				t.Fatalf("different immutable identity accepted: %+v", d)
			}
		})
	}
	// Read-time display/file flags are explicitly not immutable score identity.
	display := r
	display.Nickname = "different display"
	display.ReplayState = "missing"
	display.VideoComplete = true
	display.ServerDataComplete = true
	display.ArchiveSHA256, display.ServerDataSHA256, display.ServerDataStatus = strings.Repeat("0", 64), "bad", "failed"
	display.StartedAt, display.FinishedAt = r.StartedAt.In(time.FixedZone("other", 9*3600)), r.FinishedAt.In(time.FixedZone("other", 9*3600))
	if d := evaluate(display, &e); !d.AllowRanking {
		t.Fatalf("unrelated legacy/display flags changed native binding: %+v", d)
	}
	// Changing the original pointer or report after binding cannot mutate the
	// bound value; a new result with the changed tier still has to re-verify.
	report := policyReport(t, r)
	copied := bindPolicyReport(t, report)
	report.Run.ElapsedMS = 1
	report.ManifestSHA256 = strings.Repeat("b", 64)
	if d := evaluate(r, &copied); !d.AllowRanking {
		t.Fatal("bound object aliases report")
	}
	*r.CombatTier = 34
	if d := evaluate(r, &copied); d.AllowRanking {
		t.Fatal("bound combat tier aliases original pointer")
	}
}

func TestReplayEvidencePolicyRejectsWrongSourceDigestAndInvalidReports(t *testing.T) {
	r := policyRun(c.Speedrun)
	for _, tc := range []struct {
		name   string
		change func(*c.NativeEvidenceReport)
	}{
		{"old_geometry_source", func(v *c.NativeEvidenceReport) { v.SourceVersion = "server-data-v1" }},
		{"scene_source", func(v *c.NativeEvidenceReport) { v.SourceVersion = "scene-v2" }},
		{"future_version", func(v *c.NativeEvidenceReport) { v.SourceVersion = "native-match-data-v2" }},
		{"empty_digest", func(v *c.NativeEvidenceReport) { v.ManifestSHA256 = "" }},
		{"zero_digest", func(v *c.NativeEvidenceReport) { v.ManifestSHA256 = strings.Repeat("0", 64) }},
		{"upper_digest", func(v *c.NativeEvidenceReport) { v.ManifestSHA256 = strings.ToUpper(policyManifest) }},
		{"nonhex_digest", func(v *c.NativeEvidenceReport) { v.ManifestSHA256 = strings.Repeat("g", 64) }},
		{"short_digest", func(v *c.NativeEvidenceReport) { v.ManifestSHA256 = "abcd" }},
		{"unknown_upload_state", func(v *c.NativeEvidenceReport) { v.Source = "done" }},
		{"unknown_play_state", func(v *c.NativeEvidenceReport) { v.Playback = "looks-ok" }},
		{"unknown_verifier_state", func(v *c.NativeEvidenceReport) { v.Verification = "client-complete" }},
		{"complete_without_upload", func(v *c.NativeEvidenceReport) { v.Source = c.NativeSourceUploading }},
		{"missing_rule", func(v *c.NativeEvidenceReport) { v.Run.RuleVersion = "" }},
		{"running", func(v *c.NativeEvidenceReport) { v.Run.Status = "running" }},
		{"wrong_requirement", func(v *c.NativeEvidenceReport) { v.Run.Requirement = c.ReplayEvidenceLegacy }},
		{"noncanonical_time", func(v *c.NativeEvidenceReport) { v.Run.StartedUTC = "2026-10-24T10:02:03.004+09:00" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			report := policyReport(t, r)
			tc.change(&report)
			e, err := c.BindNativeEvidenceFromTrustedReport(report)
			if err == nil {
				t.Fatal("invalid verifier report bound")
			}
			if d := policyEvaluate(r, &e); d.AllowRanking || d.RequirementSatisfied {
				t.Fatal("ignored constructor error bypassed native gate")
			}
		})
	}
	e := bindPolicyReport(t, policyReport(t, r))
	for _, digest := range []string{"", "bad", strings.Repeat("0", 64), strings.ToUpper(policyManifest), strings.Repeat("b", 64)} {
		expected := policyExpected(c.Speedrun)
		expected.ManifestSHA256 = digest
		d := c.EvaluateReplayEvidence(r, expected, &e)
		if d.AllowRanking || d.RequirementSatisfied {
			t.Fatal("wrong or invalid repository manifest accepted")
		}
	}
	report := policyReport(t, r)
	report.ManifestSHA256 = strings.Repeat("b", 64)
	otherManifest := bindPolicyReport(t, report)
	if d := policyEvaluate(r, &otherManifest); d.AllowRanking || d.Reason != "manifest_binding_mismatch" {
		t.Fatal("different source manifest reused")
	}
}
