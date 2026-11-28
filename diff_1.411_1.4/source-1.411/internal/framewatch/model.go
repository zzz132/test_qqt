// Package framewatch collects bounded, read-only timing evidence. Counters are
// observations, not a diagnosis of a player's hardware or network connection.
package framewatch

import (
	"encoding/json"
	"fmt"
	"math"
	"time"
)

const Version = "0.2.0"
const MaxDuration = 10 * time.Minute
const Interval = 100 * time.Millisecond

type Counters struct {
	HUDCalls         uint64 `json:"hud_draw_calls"`
	Completed        uint64 `json:"own_positive_dt_updates"`
	Layer            uint64 `json:"layer"`
	Extra            uint64 `json:"extra"`
	Local            uint64 `json:"local"`
	World            uint64 `json:"world"`
	WorldMS          uint64 `json:"world_ms"`
	Zero             uint64 `json:"zero_dt"`
	Fallback         uint64 `json:"fallback"`
	LocalMS          uint64 `json:"local_ms"`
	SchedulerCalls   uint64 `json:"scheduler_calls"`
	SchedulerPassed  uint64 `json:"scheduler_passed"`
	SchedulerSkipped uint64 `json:"scheduler_skipped"`
	SchedulerNative  uint64 `json:"scheduler_native_passthrough"`
}

type Frame struct {
	Enabled            bool    `json:"enabled"`
	Trace              bool    `json:"trace_enabled"`
	Cap                uint32  `json:"resolved_cap"`
	FollowDisplay      bool    `json:"follow_display"`
	DisplayNumerator   uint32  `json:"display_rate_numerator"`
	DisplayDenominator uint32  `json:"display_rate_denominator"`
	Epoch              uint64  `json:"stats_epoch_qpc"`
	Frames             uint32  `json:"frames_in_epoch"`
	MinUS              uint64  `json:"current_epoch_min_us"`
	MaxUS              uint64  `json:"current_epoch_max_us"`
	CallbackCostUS     float64 `json:"recent_operation_callback_peak_us"`
	OperationPolicy    uint32  `json:"operation_policy"`
}

type Actor struct {
	Kind string  `json:"kind"`
	X    float32 `json:"x"`
	Y    float32 `json:"y"`
}

type Window struct {
	Width      int32 `json:"client_width"`
	Height     int32 `json:"client_height"`
	Minimized  bool  `json:"minimized"`
	Foreground bool  `json:"foreground"`
}

type Sample struct {
	Second                  float64  `json:"second"`
	ReadMS                  float64  `json:"collector_read_ms"`
	GapMS                   float64  `json:"sample_gap_ms"`
	ProcessCPUSeconds       float64  `json:"process_cpu_seconds"`
	CollectorCPUSeconds     float64  `json:"collector_cpu_seconds"`
	PrivateBytes            uint64   `json:"private_bytes"`
	WorkingSet              uint64   `json:"working_set"`
	Frame                   Frame    `json:"frame"`
	Counters                Counters `json:"counters"`
	HUDFPS                  uint32   `json:"hud_display_value"`
	OperationMode           uint32   `json:"operation_mode"`
	OperationEnabled        bool     `json:"operation_enabled"`
	OperationHooksInstalled bool     `json:"operation_hooks_reported_installed"`
	HUDHookInstalled        bool     `json:"hud_hook_reported_installed"`
	OwnCounterSupported     bool     `json:"own_counter_supported"`
	WorldCounterSupported   bool     `json:"world_counter_supported"`
	SchedulerFPS            uint32   `json:"scheduler_reported_fps"`
	Game                    bool     `json:"game"`
	Scene                   uint64   `json:"scene_generation"`
	OwnerMatches            bool     `json:"constructed_owner_matches"`
	Map                     uint32   `json:"map"`
	State                   uint32   `json:"state"`
	Clock                   uint32   `json:"scene_clock_ms"`
	Host                    bool     `json:"local_is_host"`
	Player                  *Actor   `json:"player,omitempty"`
	Bosses                  []Actor  `json:"bosses,omitempty"`
	Window                  Window   `json:"window"`
	// Addresses and identity fences remain in memory, never in reports.
	gameAddress  uint32
	actorAddress uint32
}

type Rates struct {
	Seconds float64 `json:"seconds"`
	// MainLoop is not Present/DWM/display refresh. A counter reset discards
	// this entire window rather than inventing frames across the reset.
	MainLoop        *float64 `json:"main_loop_hz,omitempty"`
	HUDDraw         *float64 `json:"hud_draw_call_hz,omitempty"`
	OwnUpdates      *float64 `json:"own_update_hz,omitempty"`
	World           *float64 `json:"world_hz,omitempty"`
	SceneSpeed      *float64 `json:"scene_clock_ratio,omitempty"`
	CPUOneCore      *float64 `json:"cpu_one_core_percent,omitempty"`
	ToolCPUOneCore  *float64 `json:"collector_cpu_one_core_percent,omitempty"`
	SchedulerPassed *float64 `json:"all_actor_scheduler_passed_hz,omitempty"`
	SchedulerNative *float64 `json:"all_actor_scheduler_native_hz,omitempty"`
	Moving          bool     `json:"local_moved_in_window"`
	ValidScene      bool     `json:"same_active_scene"`
}

func counterRate(a, b uint64, dt, maximum float64) *float64 {
	if dt <= 0 || b < a {
		return nil
	}
	v := float64(b-a) / dt
	if math.IsNaN(v) || math.IsInf(v, 0) || v > maximum {
		return nil
	}
	return &v
}

func Measure(a, b Sample) Rates {
	dt := b.Second - a.Second
	r := Rates{Seconds: dt}
	if dt < .1 || dt > 5 {
		return r
	}
	if b.ProcessCPUSeconds >= a.ProcessCPUSeconds {
		v := (b.ProcessCPUSeconds - a.ProcessCPUSeconds) / dt * 100
		r.CPUOneCore = &v
	}
	if b.CollectorCPUSeconds >= a.CollectorCPUSeconds {
		v := (b.CollectorCPUSeconds - a.CollectorCPUSeconds) / dt * 100
		r.ToolCPUOneCore = &v
	}
	if a.Frame.Enabled && b.Frame.Enabled && a.Frame.Trace && b.Frame.Trace &&
		a.Frame.Epoch != 0 && a.Frame.Epoch == b.Frame.Epoch {
		r.MainLoop = counterRate(uint64(a.Frame.Frames), uint64(b.Frame.Frames), dt, 10000)
	}
	if a.HUDHookInstalled && b.HUDHookInstalled {
		r.HUDDraw = counterRate(a.Counters.HUDCalls, b.Counters.HUDCalls, dt, 10000)
	}
	// No rates bridge a match end, reconstruct, player switch, or clock rewind.
	r.ValidScene = a.Game && b.Game && a.Scene == b.Scene && a.OwnerMatches && b.OwnerMatches &&
		a.Map == b.Map && a.gameAddress == b.gameAddress && a.actorAddress == b.actorAddress &&
		b.Clock >= a.Clock && float64(b.Clock-a.Clock) <= dt*3000 &&
		a.Player != nil && b.Player != nil && a.Player.Kind == b.Player.Kind && (a.State == 1 || a.State == 2) && (b.State == 1 || b.State == 2)
	if !r.ValidScene {
		return r
	}
	if a.OwnCounterSupported && b.OwnCounterSupported {
		r.OwnUpdates = counterRate(a.Counters.Completed, b.Counters.Completed, dt, 10000)
	}
	if a.WorldCounterSupported && b.WorldCounterSupported {
		r.World = counterRate(a.Counters.World, b.Counters.World, dt, 1000)
	}
	r.SchedulerPassed = counterRate(a.Counters.SchedulerPassed, b.Counters.SchedulerPassed, dt, 1000000)
	r.SchedulerNative = counterRate(a.Counters.SchedulerNative, b.Counters.SchedulerNative, dt, 1000000)
	if b.Clock >= a.Clock {
		v := float64(b.Clock-a.Clock) / 1000 / dt
		if v < 3 {
			r.SceneSpeed = &v
		}
	}
	r.Moving = math.Hypot(float64(b.Player.X-a.Player.X), float64(b.Player.Y-a.Player.Y)) > .5
	return r
}

type Distribution struct {
	Count int     `json:"count"`
	Mean  float64 `json:"mean"`
	Min   float64 `json:"min"`
	Max   float64 `json:"max"`
}

func (d *Distribution) Add(v *float64) {
	if v == nil {
		return
	}
	x := *v
	if d.Count == 0 {
		d.Min = x
		d.Max = x
	} else {
		d.Min = math.Min(d.Min, x)
		d.Max = math.Max(d.Max, x)
	}
	d.Count++
	d.Mean += (x - d.Mean) / float64(d.Count)
}

type Group struct {
	Windows int          `json:"windows"`
	Loop    Distribution `json:"main_loop_hz"`
	HUD     Distribution `json:"hud_draw_call_hz"`
	Own     Distribution `json:"own_update_hz"`
	World   Distribution `json:"world_hz"`
	CPU     Distribution `json:"cpu_one_core_percent"`
}

func (g *Group) Add(r Rates) {
	g.Windows++
	g.Loop.Add(r.MainLoop)
	g.HUD.Add(r.HUDDraw)
	g.Own.Add(r.OwnUpdates)
	g.World.Add(r.World)
	g.CPU.Add(r.CPUOneCore)
}

type Summary struct {
	Version                string       `json:"tool_version"`
	Samples                int          `json:"samples"`
	ReadErrors             int          `json:"read_errors"`
	Elapsed                float64      `json:"elapsed_seconds"`
	Reason                 string       `json:"stop_reason"`
	Marks                  []float64    `json:"manual_marks_seconds"`
	Moving                 Group        `json:"moving"`
	Stationary             Group        `json:"stationary"`
	Other                  Group        `json:"outside_active_scene"`
	ToolCPU                Distribution `json:"collector_cpu_one_core_percent"`
	ReadCost               Distribution `json:"collector_read_ms"`
	MaxGapMS               float64      `json:"maximum_sample_gap_ms"`
	MaxFrameIntervalUS     uint64       `json:"maximum_frame_interval_us_in_observed_epochs"`
	FrameIntervalsObserved bool         `json:"frame_intervals_observed"`
	MaxPrivateBytes        uint64       `json:"maximum_private_bytes"`
	HUDZeroActive          int          `json:"active_scene_samples_with_hud_zero"`
	CompetitiveHUDMissing  int          `json:"competitive_samples_without_own_counter_support"`
	BossSamples            int          `json:"boss_present_samples"`
	Notes                  []string     `json:"notes"`
	SeenMaps               []uint32     `json:"maps"`
}

func (s *Summary) Add(v Sample, r *Rates, unsupported bool) {
	s.Samples++
	s.Elapsed = v.Second
	s.MaxGapMS = math.Max(s.MaxGapMS, v.GapMS)
	s.ReadCost.Add(&v.ReadMS)
	if v.PrivateBytes > s.MaxPrivateBytes {
		s.MaxPrivateBytes = v.PrivateBytes
	}
	if v.Frame.Enabled && v.Frame.Trace && v.Frame.Epoch != 0 {
		s.FrameIntervalsObserved = true
		if v.Frame.MaxUS > s.MaxFrameIntervalUS {
			s.MaxFrameIntervalUS = v.Frame.MaxUS
		}
	}
	if v.Game && v.Player != nil && (v.State == 1 || v.State == 2) && v.HUDFPS == 0 {
		s.HUDZeroActive++
	}
	if unsupported && v.Player != nil && v.Player.Kind == "competitive-player" {
		s.CompetitiveHUDMissing++
	}
	if len(v.Bosses) > 0 {
		s.BossSamples++
	}
	if v.Game {
		found := false
		for _, m := range s.SeenMaps {
			if m == v.Map {
				found = true
			}
		}
		if !found && len(s.SeenMaps) < 64 {
			s.SeenMaps = append(s.SeenMaps, v.Map)
		}
	}
	if r != nil {
		s.ToolCPU.Add(r.ToolCPUOneCore)
		if !r.ValidScene {
			s.Other.Add(*r)
		} else if r.Moving {
			s.Moving.Add(*r)
		} else {
			s.Stationary.Add(*r)
		}
	}
}

func (s Summary) Text() string {
	text := fmt.Sprintf("QQ堂掉帧诊断 %s\r\n采集 %.1f 秒，有效样本 %d，读取失败 %d\r\n结束：%s\r\n\r\n", Version, s.Elapsed, s.Samples, s.ReadErrors, s.Reason)
	for _, x := range []struct {
		name string
		g    Group
	}{{"走动窗口", s.Moving}, {"坐标未变化窗口", s.Stationary}, {"房间外/切换窗口", s.Other}} {
		text += fmt.Sprintf("%s：%d 个\r\n", x.name, x.g.Windows)
		for _, d := range []struct {
			name string
			v    Distribution
		}{{"主循环 Hz", x.g.Loop}, {"HUD绘制调用 Hz", x.g.HUD}, {"本人正dt更新 Hz", x.g.Own}, {"世界更新 Hz", x.g.World}, {"游戏CPU（单核=100%）", x.g.CPU}} {
			if d.v.Count > 0 {
				text += fmt.Sprintf("  %s：平均 %.2f，最低 %.2f，最高 %.2f（%d窗口）\r\n", d.name, d.v.Mean, d.v.Min, d.v.Max, d.v.Count)
			} else {
				text += "  " + d.name + "：未取得有效窗口\r\n"
			}
		}
	}
	text += fmt.Sprintf("\r\n工具读取平均/最高 %.3f/%.3f ms；工具CPU平均 %.2f%%（单核）；最长采样间隔 %.1f ms。\r\n", s.ReadCost.Mean, s.ReadCost.Max, s.ToolCPU.Mean, s.MaxGapMS)
	if s.FrameIntervalsObserved {
		text += fmt.Sprintf("引擎3秒统计桶内观测的最长主循环间隔：%.3f ms（首桶可能含采集前数据）。\r\n", float64(s.MaxFrameIntervalUS)/1000)
	}
	if s.CompetitiveHUDMissing > 0 {
		text += "\r\n此版本竞技角色没有接入本人更新计数：FPS:0不能解释成画面0帧。\r\n"
	}
	for _, n := range s.Notes {
		text += "\r\n" + n + "\r\n"
	}
	return text
}

// EncodeSample deliberately has no memory addresses, process path, UIN,
// nickname, keyboard events, packet contents or arbitrary config text.
func EncodeSample(s Sample, r *Rates) ([]byte, error) {
	return json.Marshal(struct {
		Sample Sample `json:"sample"`
		Rates  *Rates `json:"rates,omitempty"`
	}{s, r})
}
