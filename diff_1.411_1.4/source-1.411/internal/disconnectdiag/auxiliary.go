package disconnectdiag

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// This file defines the independent auxiliary-optimization observation seam.
// The production source is the fixed-whitelist native reader in native*.go.
// The optional file adapter below exists only for a future authorized numeric
// snapshot writer; it never touches game memory or process functions.

const (
	auxSnapshotLimit = int64(64 << 10)
	auxMaxValues     = 64
	auxFreshness     = 10 * time.Second
)

var auxKeyPattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}$`)

var errNoAuxSource = errors.New("未配置只读数值快照来源")
var errNoAuxSample = errors.New("尚未取得只读数值快照")

// AuxState is independent from the game TCP status.
type AuxState string

const (
	AuxNoSample       AuxState = "no_sample"
	AuxHostMode       AuxState = "host_mode"
	AuxUnknownVersion AuxState = "unknown_version"
	AuxSampleReady    AuxState = "sample_ready"
	AuxHookIncomplete AuxState = "hook_incomplete"
	AuxNonValidSample AuxState = "non_valid_sample"
	AuxCountersMoving AuxState = "counters_updating"
	AuxCountersNoMove AuxState = "counters_no_growth"
	AuxReadUnknown    AuxState = "read_unknown"
)

// AuxSnapshot is a numeric-only, read-only snapshot for the optional file
// adapter. It must be produced by a separate authorized adapter.
type AuxSnapshot struct {
	Schema       int
	PID          uint32
	Created      uint64
	Observed     time.Time
	Mode         string // host, assistant, unknown
	VersionKnown bool
	Values       map[string]float64
}

// AuxObservation is the GUI/summary-facing evaluation. Detail deliberately
// avoids claiming that the optimization is enabled, normal or failed.
type AuxObservation struct {
	State       AuxState           `json:"state"`
	Detail      string             `json:"detail"`
	Values      map[string]float64 `json:"values,omitempty"`
	ObservedUTC string             `json:"observed_utc,omitempty"`
	SamplePID   uint32             `json:"sample_pid,omitempty"`
	Native      *NativeSample      `json:"native,omitempty"`
}

// NativeCounters are the only six State counters plus routeRevision and
// sceneTick that may leave the reader. The scene pointer and commitWindow are
// never logged.
type NativeCounters struct {
	Accepted      uint32 `json:"accepted"`
	Bypassed      uint32 `json:"bypassed"`
	Draws         uint32 `json:"draws"`
	Predicted     uint32 `json:"predicted"`
	Corrected     uint32 `json:"corrected"`
	PathFailures  uint32 `json:"path_failures"`
	RouteRevision uint32 `json:"route_revision"`
	SceneTick     uint32 `json:"scene_tick"`
}

// TrajectoryDiagnostics is the current unified PVE trajectory header. Only
// these eight u32 values are read; later records and entity addresses are not.
type TrajectoryDiagnostics struct {
	Published      uint32 `json:"published"`
	Ticks          uint32 `json:"ticks"`
	Draws          uint32 `json:"draws"`
	Cuts           uint32 `json:"cuts"`
	UnknownCommits uint32 `json:"unknown_commits"`
	CornerCuts     uint32 `json:"corner_cuts"`
	Extrapolations uint32 `json:"extrapolations"`
	Limited        uint32 `json:"limited"`
}

// AutonomyDiagnostics is the currently active strict-30px autonomy header.
// Only these eight u32 values are read here; records are sampled separately
// through fixed 16-byte head and 64-byte body slices that skip pointers.
type AutonomyDiagnostics struct {
	Published   uint32 `json:"published"`
	Ticks       uint32 `json:"ticks"`
	Draws       uint32 `json:"draws"`
	Entered     uint32 `json:"entered"`
	Released    uint32 `json:"released"`
	Blocked     uint32 `json:"blocked"`
	Unsupported uint32 `json:"unsupported"`
	Resets      uint32 `json:"resets"`
}

// AutonomyRecordSample is the latest bounded window of AutonomyRecord entries.
// It contains no pointers, entity data or addresses. nativeX/nativeY are the
// record's 1/Q-truncated values, so pixel deltas are estimates.
type AutonomyRecordSample struct {
	Status             string     `json:"status"`
	Generation         uint32     `json:"generation"`
	Published          uint32     `json:"published"`
	Examined           int        `json:"examined"`
	Valid              int        `json:"valid"`
	Unknown            int        `json:"unknown"`
	Filtered           int        `json:"filtered"`
	Kind0              int        `json:"kind0"`
	Kind1              int        `json:"kind1"`
	Kind1ZeroOffset    int        `json:"kind1_zero_offset"`
	Kind1NonZeroOffset int        `json:"kind1_nonzero_offset"`
	MaxAbsDX           int        `json:"max_abs_dx"`
	MaxAbsDY           int        `json:"max_abs_dy"`
	ReasonCounts       [12]uint32 `json:"reason_counts"`
	ReasonOutOfRange   int        `json:"reason_out_of_range"`
	LatestTick         uint32     `json:"latest_tick"`
	SceneStartTick     uint32     `json:"scene_start_tick"`
	CurrentSceneTick   uint32     `json:"current_scene_tick"`
}

// NativeSample is the fixed-whitelist, read-only auxiliary observation.
// Addresses, the scene pointer and commitWindow are intentionally absent.
type NativeSample struct {
	Installed            bool                  `json:"installed"`
	MovementHooks        int                   `json:"movement_hooks"`
	DrawHooks            int                   `json:"draw_hooks"`
	HookComplete         bool                  `json:"hook_complete"`
	HostMode             bool                  `json:"host_mode"`
	PracticeMode         bool                  `json:"practice_mode"`
	GamePresent          bool                  `json:"game_present"`
	SceneBound           bool                  `json:"scene_bound"`
	Counters             NativeCounters        `json:"counters"`
	Trajectory           TrajectoryDiagnostics `json:"trajectory"`
	Autonomy             AutonomyDiagnostics   `json:"autonomy"`
	Records              AutonomyRecordSample  `json:"autonomy_records"`
	Generation           uint32                `json:"generation"`
	Growth               string                `json:"growth"`
	WindowSeconds        int                   `json:"window_seconds"`
	AcceptedDelta        uint32                `json:"accepted_delta"`
	PredictedDelta       uint32                `json:"predicted_delta"`
	DrawsDelta           uint32                `json:"draws_delta"`
	TrajectoryTicksDelta uint32                `json:"trajectory_ticks_delta"`
	TrajectoryDrawsDelta uint32                `json:"trajectory_draws_delta"`
	AutonomyTicksDelta   uint32                `json:"autonomy_ticks_delta"`
	AutonomyDrawsDelta   uint32                `json:"autonomy_draws_delta"`
	LegacyDrawsDelta     uint32                `json:"legacy_draws_delta"`
	TwoReadsStable       bool                  `json:"two_reads_stable"`
	CounterGrowthSeen    bool                  `json:"counter_growth_seen"`
	SamplePID            uint32                `json:"sample_pid,omitempty"`
}

// ValuesCount is a stable key for GUI status deduplication.
func (o AuxObservation) ValuesCount() int {
	n := len(o.Values)
	if o.Native != nil {
		n += 16
	}
	return n
}

// AuxSource is the extension point. Observe is called about once per second.
// Implementations must be strictly read-only, must not inspect game memory
// outside their own fixed whitelist, and must not invoke game-process
// functions.
type AuxSource interface {
	Observe(alive []Identity, now time.Time) AuxObservation
}

type noAuxSource struct{}

func (noAuxSource) Observe([]Identity, time.Time) AuxObservation {
	return AuxObservation{State: AuxNoSample, Detail: "尚无有效辅机样本（未取得只读数值；不判失效）"}
}

type fileAuxSource struct {
	root      *os.Root
	rootFinal string
	rel       string
}

// newAuxSource returns the explicit snapshot-file adapter, or nil when no file
// was configured. It never scans directories or other configuration files.
func newAuxSource(root *os.Root, rootFinal, input string) (AuxSource, error) {
	if strings.TrimSpace(input) == "" {
		return nil, nil
	}
	_, rel, err := resolveAuxSnapshot(rootFinal, input)
	if err != nil {
		return nil, err
	}
	return &fileAuxSource{root: root, rootFinal: rootFinal, rel: rel}, nil
}

func resolveAuxSnapshot(rootFinal, input string) (string, string, error) {
	input = strings.Trim(strings.TrimSpace(input), `"'`)
	var abs string
	if filepath.IsAbs(input) {
		abs = filepath.Clean(input)
	} else {
		abs = filepath.Join(rootFinal, input)
	}
	future, err := canonicalFuture(abs)
	if err != nil {
		return "", "", fmt.Errorf("辅机快照路径: %w", err)
	}
	if !within(rootFinal, future) {
		return "", "", errors.New("辅机快照必须位于安装根内，拒绝目录逃逸")
	}
	if within(filepath.Join(rootFinal, clientDirRel), future) {
		return "", "", errors.New("辅机快照不能位于 runtime/client-patched")
	}
	if err = rejectReparseAlong(rootFinal, future); err != nil {
		return "", "", fmt.Errorf("辅机快照路径: %w", err)
	}
	rel, err := filepath.Rel(rootFinal, future)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return "", "", errors.New("辅机快照必须位于安装根内")
	}
	return future, rel, nil
}

func (s *fileAuxSource) Observe(alive []Identity, now time.Time) AuxObservation {
	snapshot, err := s.read()
	if err != nil {
		detail := "尚无有效辅机样本（未取得只读数值快照；不判失效）"
		if errors.Is(err, errNoAuxSample) {
			detail = "尚无有效辅机样本（尚未生成只读数值快照；不判失效）"
		}
		return AuxObservation{State: AuxNoSample, Detail: detail}
	}
	return evaluateFileAux(snapshot, alive, now)
}

func (s *fileAuxSource) read() (AuxSnapshot, error) {
	info, err := s.root.Lstat(s.rel)
	if err != nil {
		if os.IsNotExist(err) {
			return AuxSnapshot{}, errNoAuxSample
		}
		return AuxSnapshot{}, err
	}
	if !info.Mode().IsRegular() {
		return AuxSnapshot{}, errors.New("辅机快照不是普通文件")
	}
	if info.Size() > auxSnapshotLimit || info.Size() == 0 {
		return AuxSnapshot{}, errors.New("辅机快照大小无效")
	}
	if reparse, err := reparsePoint(filepath.Join(s.rootFinal, s.rel)); err != nil || reparse {
		return AuxSnapshot{}, errors.New("辅机快照是重解析点/目录联接")
	}
	f, err := s.root.Open(s.rel)
	if err != nil {
		return AuxSnapshot{}, err
	}
	defer f.Close()
	final, ok := finalPathOfFile(f)
	if !ok || !within(s.rootFinal, final) {
		return AuxSnapshot{}, errors.New("辅机快照句柄逃逸安装根")
	}
	data, err := io.ReadAll(io.LimitReader(f, auxSnapshotLimit+1))
	if err != nil {
		return AuxSnapshot{}, err
	}
	if int64(len(data)) > auxSnapshotLimit {
		return AuxSnapshot{}, errors.New("辅机快照超过读取上限")
	}
	return parseAuxSnapshot(data)
}

func parseAuxSnapshot(data []byte) (AuxSnapshot, error) {
	var raw struct {
		Schema       *int                       `json:"schema_version"`
		PID          *uint32                    `json:"pid"`
		Created      *uint64                    `json:"process_created_filetime"`
		Observed     *string                    `json:"observed_utc"`
		Mode         *string                    `json:"mode"`
		VersionKnown *bool                      `json:"version_known"`
		Values       map[string]json.RawMessage `json:"values"`
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&raw); err != nil {
		return AuxSnapshot{}, fmt.Errorf("辅机快照 JSON: %w", err)
	}
	if raw.Schema == nil || *raw.Schema != 1 {
		return AuxSnapshot{}, errors.New("辅机快照 schema_version 必须为 1")
	}
	if raw.PID == nil || *raw.PID == 0 || raw.Created == nil || *raw.Created == 0 {
		return AuxSnapshot{}, errors.New("辅机快照缺少 PID/创建时间")
	}
	if raw.Observed == nil || raw.Mode == nil || raw.VersionKnown == nil {
		return AuxSnapshot{}, errors.New("辅机快照缺少时间/模式/版本字段")
	}
	observed, err := time.Parse(time.RFC3339Nano, *raw.Observed)
	if err != nil {
		return AuxSnapshot{}, errors.New("辅机快照 observed_utc 无法解析")
	}
	mode := strings.ToLower(strings.TrimSpace(*raw.Mode))
	if mode != "host" && mode != "assistant" && mode != "unknown" {
		return AuxSnapshot{}, errors.New("辅机快照 mode 无效")
	}
	if len(raw.Values) > auxMaxValues {
		return AuxSnapshot{}, errors.New("辅机快照数值项过多")
	}
	values := make(map[string]float64, len(raw.Values))
	for key, value := range raw.Values {
		if !auxKeyPattern.MatchString(key) {
			return AuxSnapshot{}, errors.New("辅机快照包含非白名单数值键")
		}
		var number float64
		if err := json.Unmarshal(value, &number); err != nil {
			return AuxSnapshot{}, errors.New("辅机快照仅接受数值")
		}
		if math.IsNaN(number) || math.IsInf(number, 0) {
			return AuxSnapshot{}, errors.New("辅机快照数值不是有限数")
		}
		values[key] = number
	}
	return AuxSnapshot{Schema: 1, PID: *raw.PID, Created: *raw.Created, Observed: observed, Mode: mode, VersionKnown: *raw.VersionKnown, Values: values}, nil
}

func evaluateFileAux(snapshot AuxSnapshot, alive []Identity, now time.Time) AuxObservation {
	matched := false
	for _, id := range alive {
		if id.PID == snapshot.PID && id.Created == snapshot.Created {
			matched = true
			break
		}
	}
	if !matched {
		return AuxObservation{State: AuxNoSample, Detail: "尚无有效辅机样本（快照与当前 Client.exe 的 PID/创建时间不匹配；不判失效）"}
	}
	age := now.Sub(snapshot.Observed)
	if age < -auxFreshness || age > auxFreshness {
		return AuxObservation{State: AuxNoSample, Detail: "尚无有效辅机样本（只读快照已过期或时间不可信；不判失效）"}
	}
	switch snapshot.Mode {
	case "host":
		return AuxObservation{State: AuxHostMode, Detail: "主机模式：辅机优化不适用（不判失效）", ObservedUTC: snapshot.Observed.UTC().Format(time.RFC3339Nano), SamplePID: snapshot.PID}
	case "unknown":
		return AuxObservation{State: AuxNoSample, Detail: "尚无有效辅机样本（游戏模式未知；不判失效）", ObservedUTC: snapshot.Observed.UTC().Format(time.RFC3339Nano), SamplePID: snapshot.PID}
	}
	if !snapshot.VersionKnown {
		return AuxObservation{State: AuxUnknownVersion, Detail: "版本未知：尚无有效辅机样本（不判失效）", ObservedUTC: snapshot.Observed.UTC().Format(time.RFC3339Nano), SamplePID: snapshot.PID}
	}
	return AuxObservation{
		State:       AuxSampleReady,
		Detail:      "已取得只读数值样本；本工具未内置判定规则，不宣称启用、正常或失效",
		Values:      snapshot.Values,
		ObservedUTC: snapshot.Observed.UTC().Format(time.RFC3339Nano),
		SamplePID:   snapshot.PID,
	}
}
