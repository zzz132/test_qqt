//go:build windows

package disconnectdiag

// These tests drive the real runState.observeAux -> event log -> finish ->
// summary.json path with a scripted AuxSource. They are fake-deps tests: they
// do not read a live client, do not prove visual smoothness and do not replace
// in-game acceptance.

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type scriptedAuxSource struct {
	steps []AuxObservation
	next  int
}

func (s *scriptedAuxSource) Observe([]Identity, time.Time) AuxObservation {
	if s.next >= len(s.steps) {
		return s.steps[len(s.steps)-1]
	}
	obs := s.steps[s.next]
	s.next++
	return obs
}

func newAuxRunState(t *testing.T, name string, now *time.Time, src AuxSource) (*runState, *Config) {
	t.Helper()
	root := fixtureInstall(t)
	cfg := &Config{Root: root, Output: filepath.Join(root, name)}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("validate config: %v", err)
	}
	store, err := openStore(cfg, *now)
	if err != nil {
		cfg.Close()
		t.Fatalf("open store: %v", err)
	}
	s := &runState{
		cfg: cfg, store: store, begin: *now, lastBeat: *now,
		instances: make(map[Identity]*instance),
		deps:      Deps{Now: func() time.Time { return *now }, Aux: src},
	}
	return s, cfg
}

func nativeGuestObservation(state AuxState, detail string) AuxObservation {
	return AuxObservation{
		State: state, Detail: detail, ObservedUTC: "2026-11-14T00:00:00Z",
		Native: &NativeSample{
			Installed: true, MovementHooks: 4, DrawHooks: 1, HookComplete: true,
			GamePresent: true, SceneBound: true, TwoReadsStable: true,
			Growth: "counter_growth", WindowSeconds: 5,
		},
	}
}

func readAuxEventStates(t *testing.T, dir string) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "events.jsonl"))
	if err != nil {
		t.Fatalf("read events.jsonl: %v", err)
	}
	var states []string
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var rec struct {
			Event string          `json:"event"`
			Info  json.RawMessage `json:"info"`
		}
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("decode event line %q: %v", line, err)
		}
		if rec.Event != "aux_observation" {
			continue
		}
		var info struct {
			State string `json:"state"`
		}
		if err := json.Unmarshal(rec.Info, &info); err != nil {
			t.Fatalf("decode aux_observation info: %v", err)
		}
		states = append(states, info.State)
	}
	return states
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TestObserveAuxCountsNativeGuestSamples is the regression for the observed
// live session: the native reader reported counters_updating/counters_no_growth
// for a guest client with all five hooks, yet every period was counted as
// "no_sample". Growth and no-growth, repeated or throttled, must both count.
func TestObserveAuxCountsNativeGuestSamples(t *testing.T) {
	now := time.Unix(3000, 0)
	moving1 := nativeGuestObservation(AuxCountersMoving, "accepted +4 / autonomyTicks +12 / autonomyDraws +12")
	moving2 := nativeGuestObservation(AuxCountersMoving, "accepted +8 / autonomyTicks +24 / autonomyDraws +24")
	noGrowth := nativeGuestObservation(AuxCountersNoMove, "窗口内未见增长：accepted 42 / autonomyTicks 900")
	moving3 := nativeGuestObservation(AuxCountersMoving, "accepted +3 / autonomyTicks +9 / autonomyDraws +9")
	src := &scriptedAuxSource{steps: []AuxObservation{moving1, moving2, noGrowth, noGrowth, noGrowth, moving3}}
	s, cfg := newAuxRunState(t, "aux-native", &now, src)
	defer cfg.Close()

	tick := func(step time.Duration) {
		now = now.Add(step)
		s.observeAux(nil)
	}
	tick(0)
	tick(time.Second)
	tick(time.Second)
	tick(time.Second)
	tick(time.Second)
	if s.auxSamples != 5 || s.auxNoSample != 0 {
		t.Fatalf("after 5 native guest periods samples=%d no_sample=%d, want 5/0 (heartbeat throttling must not stop counting)", s.auxSamples, s.auxNoSample)
	}
	tick(time.Second)
	if s.auxSamples != 6 || s.auxNoSample != 0 {
		t.Fatalf("final native guest run samples=%d no_sample=%d, want 6/0", s.auxSamples, s.auxNoSample)
	}
	if err := s.finish(context.Background()); err != nil {
		t.Fatalf("finish: %v", err)
	}

	summary, raw := readAuxSummary(t, cfg.Output)
	if summary.AuxSamples != 6 || summary.AuxNoSample != 0 {
		t.Fatalf("summary counts samples=%d no_sample=%d, want 6/0", summary.AuxSamples, summary.AuxNoSample)
	}
	if raw["auxiliary_valid_samples"] != float64(6) || raw["auxiliary_no_sample_periods"] != float64(0) {
		t.Fatalf("summary JSON keys changed value: valid=%v no_sample=%v", raw["auxiliary_valid_samples"], raw["auxiliary_no_sample_periods"])
	}
	if summary.Aux.State != AuxCountersMoving {
		t.Fatalf("summary aux state = %q, want %q", summary.Aux.State, AuxCountersMoving)
	}
	want := []string{string(AuxCountersMoving), string(AuxCountersMoving), string(AuxCountersNoMove), string(AuxCountersMoving)}
	if got := readAuxEventStates(t, cfg.Output); !equalStrings(got, want) {
		t.Fatalf("logged aux states = %v, want %v", got, want)
	}
}

// TestObserveAuxExcludesNonValidStates checks that host, practice, missing
// game, hook gaps, unstable reads, unknown versions, read failures and bare
// no-sample periods keep their own states, are never counted as valid
// samples, and still reach summary.json unchanged.
func TestObserveAuxExcludesNonValidStates(t *testing.T) {
	now := time.Unix(4000, 0)
	legacy := AuxObservation{State: AuxSampleReady, Detail: "已取得只读数值样本", Values: map[string]float64{"accepted_delta": 3}, SamplePID: 7}

	host := nativeGuestObservation(AuxHostMode, "联网房主：game 本地 actor 与仲裁者相等（hostID 3）")
	host.Native.HostMode = true
	practice := nativeGuestObservation(AuxNonValidSample, "练习模式：当前非有效辅机样本")
	practice.Native.PracticeMode = true
	noGame := nativeGuestObservation(AuxNonValidSample, "没有 game：当前非有效辅机样本")
	noGame.Native.GamePresent = false
	noGame.Native.SceneBound = false
	hooks := nativeGuestObservation(AuxHookIncomplete, "辅机钩子未安装/已变化（移动钩子 2/4）")
	hooks.Native.MovementHooks = 2
	hooks.Native.HookComplete = false
	unstable := nativeGuestObservation(AuxCountersNoMove, "新观测代，窗口未满 5 秒")
	unstable.Native.TwoReadsStable = false
	noNative := AuxObservation{State: AuxCountersMoving, Detail: "native 样本缺失（不应计有效）"}
	unknown := AuxObservation{State: AuxUnknownVersion, Detail: "版本/hash/模块头未知，未读内存"}
	readFail := AuxObservation{State: AuxReadUnknown, Detail: "只读计数读取失败（unknown）"}
	empty := AuxObservation{State: AuxNoSample, Detail: "尚无有效辅机样本（未配置只读计数来源）"}
	moving := nativeGuestObservation(AuxCountersMoving, "accepted +5 / autonomyTicks +15 / autonomyDraws +15")

	src := &scriptedAuxSource{steps: []AuxObservation{
		legacy, legacy, legacy,
		host, host,
		practice, noGame, hooks, unstable, noNative, unknown, readFail, empty, empty,
		moving,
	}}
	s, cfg := newAuxRunState(t, "aux-mixed", &now, src)
	defer cfg.Close()

	tick := func(step time.Duration) {
		now = now.Add(step)
		s.observeAux(nil)
	}
	tick(0)
	tick(61 * time.Second)
	tick(time.Second)
	if s.auxSamples != 3 || s.auxNoSample != 0 {
		t.Fatalf("legacy ready periods samples=%d no_sample=%d, want 3/0", s.auxSamples, s.auxNoSample)
	}
	for i := 0; i < 11; i++ {
		tick(time.Second)
	}
	if s.auxSamples != 3 || s.auxNoSample != 9 {
		t.Fatalf("non-valid periods samples=%d no_sample=%d, want 3/9", s.auxSamples, s.auxNoSample)
	}
	tick(time.Second)
	if s.auxSamples != 4 || s.auxNoSample != 9 {
		t.Fatalf("final mixed run samples=%d no_sample=%d, want 4/9", s.auxSamples, s.auxNoSample)
	}
	if err := s.finish(context.Background()); err != nil {
		t.Fatalf("finish: %v", err)
	}

	summary, raw := readAuxSummary(t, cfg.Output)
	if summary.AuxSamples != 4 || summary.AuxNoSample != 9 {
		t.Fatalf("summary counts samples=%d no_sample=%d, want 4/9", summary.AuxSamples, summary.AuxNoSample)
	}
	if raw["auxiliary_valid_samples"] != float64(4) || raw["auxiliary_no_sample_periods"] != float64(9) {
		t.Fatalf("summary JSON keys changed value: valid=%v no_sample=%v", raw["auxiliary_valid_samples"], raw["auxiliary_no_sample_periods"])
	}
	if summary.Aux.State != AuxCountersMoving {
		t.Fatalf("summary aux state = %q, want %q", summary.Aux.State, AuxCountersMoving)
	}
	want := []string{
		string(AuxSampleReady), string(AuxSampleReady),
		string(AuxHostMode),
		string(AuxNonValidSample), string(AuxNonValidSample),
		string(AuxHookIncomplete),
		string(AuxCountersNoMove),
		string(AuxCountersMoving),
		string(AuxUnknownVersion), string(AuxReadUnknown), string(AuxNoSample),
		string(AuxCountersMoving),
	}
	if got := readAuxEventStates(t, cfg.Output); !equalStrings(got, want) {
		t.Fatalf("logged aux states = %v, want %v", got, want)
	}
}

func readAuxSummary(t *testing.T, dir string) (Summary, map[string]any) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "summary.json"))
	if err != nil {
		t.Fatalf("read summary.json: %v", err)
	}
	var summary Summary
	if err := json.Unmarshal(data, &summary); err != nil {
		t.Fatalf("decode summary.json: %v", err)
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("decode summary.json keys: %v", err)
	}
	return summary, raw
}
