package disconnectdiag

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	timelineWindow  = 30 * time.Second
	timelineMax     = 40
	heartbeatPeriod = 60 * time.Second
	unknownLogGap   = 60 * time.Second
	markListMax     = 20
	eventArrayMax   = 32
)

type instance struct {
	id          Identity
	target      Target
	started     time.Time
	ended       time.Time
	exited      bool
	exitCode    uint32
	exitKnown   bool
	exitErr     string
	exitUnknown bool

	connSeen        int
	lastConns       map[string]ConnInfo
	lastConnCount   int
	tcpObserved     bool
	configuredCount int
}

type runState struct {
	cfg      *Config
	deps     Deps
	store    *Store
	statusFn func(Status)
	begin    time.Time
	seq      int64

	instances map[Identity]*instance
	order     []Identity
	admitted  int

	tcp                TCPStats
	iface              IfaceStats
	lastIfaces         *IfaceSnapshot
	tcpUnknown         bool
	tcpUnknownSince    time.Time
	tcpUnknownLogged   time.Time
	ifaceUnknown       bool
	ifaceUnknownSince  time.Time
	ifaceUnknownLogged time.Time
	lastTCPState       string

	aux              AuxObservation
	auxKey           string
	auxSamples       int
	auxNoSample      int
	auxLastLog       time.Time
	auxLastSampleLog time.Time

	marks     []MarkSummary
	markTotal int
	timeline  []TimelineEntry
	lastBeat  time.Time

	stopReason string
	runErr     error
	lastStatus string
	lastAttach string
}

// Run performs one bounded observation session. It never starts, writes to,
// suspends, injects into, or terminates the game. The caller must have called
// Config.Validate (Run validates as a safety net).
func Run(ctx context.Context, cfg *Config, deps Deps, statusFn func(Status)) error {
	if err := platformReady(); err != nil {
		return err
	}
	if err := cfg.Validate(); err != nil {
		return err
	}
	if deps.Now == nil {
		deps.Now = time.Now
	}
	if deps.Aux == nil {
		deps.Aux = noAuxSource{}
	}
	begin := deps.Now()
	store, err := openStore(cfg, begin)
	if err != nil {
		return err
	}
	s := &runState{
		cfg: cfg, deps: deps, store: store, statusFn: statusFn, begin: begin,
		instances: make(map[Identity]*instance), marks: make([]MarkSummary, 0, markListMax),
		lastBeat: begin,
	}
	defer store.Close()
	if err := s.writeSession(); err != nil {
		return err
	}
	if !s.event("start", nil, map[string]any{
		"waiting": true,
		"note":    "只观察确切 Client.exe 与本机网络摘要；TCP 查询失败记为未知，不按 0 条连接处理。",
	}) {
		return s.finish(ctx)
	}
	s.publish(StateWaiting, "未发现确切 Client.exe；启动游戏后会自动等待同安装的新进程。")
	var markCh <-chan struct{}
	if deps.Mark != nil {
		markCh = deps.Mark
	} else {
		localMark := make(chan struct{}, 4)
		markCh = localMark
	}
	for {
		if s.stopReason != "" {
			break
		}
		if ctx.Err() != nil {
			s.stopReason = "operator_stop"
			break
		}
		if elapsed := deps.Now().Sub(begin); elapsed >= cfg.Duration {
			s.stopReason = "duration_limit"
			break
		}
		s.tick(markCh)
		if s.stopReason != "" {
			break
		}
		wait := cfg.Interval
		if rem := cfg.Duration - deps.Now().Sub(begin); rem < wait {
			wait = rem
		}
		if wait <= 0 {
			s.stopReason = "duration_limit"
			break
		}
		if waitNext(ctx, wait, markCh, s.handleMark) {
			s.stopReason = "operator_stop"
			break
		}
	}
	return s.finish(ctx)
}

func (s *runState) writeSession() error {
	aux := "none"
	if s.cfg.AuxSnapshot != "" {
		aux = "readonly_numeric_snapshot:" + filepath.Base(s.cfg.AuxSnapshot)
	} else {
		aux = "formal_1.31_hash_pinned_native_whitelist"
	}
	return s.store.WriteJSON("session.json", map[string]any{
		"schema":                 SchemaVersion,
		"tool":                   "qqt-disconnect-watch",
		"started_utc":            s.begin.UTC().Format(time.RFC3339Nano),
		"install_root_name":      filepath.Base(s.cfg.RootFinal),
		"exact_executable":       "runtime/client-patched/Client.exe",
		"duration_limit_seconds": s.cfg.Duration.Seconds(),
		"interval_seconds":       s.cfg.Interval.Seconds(),
		"max_instances":          s.cfg.MaxInstances,
		"budget_bytes":           s.cfg.BudgetBytes,
		"configured_server_ip":   s.cfg.Server.Display(),
		"auxiliary_optimization": aux,
		"observation_scope": []string{
			"Only the exact runtime/client-patched/Client.exe identified by PID + creation FILETIME.",
			"Only that process's TCP table rows and local interface up/down counts; no other programs.",
			"TCP query failure is recorded as unknown and is never treated as zero connections.",
			"No account, password, chat, packet payload or player objects are read.",
			"Auxiliary optimization uses only hash-pinned numeric prefixes, mode flags and five hook sites; unknown versions are not read. An explicit numeric snapshot may replace it.",
		},
		"limitations": summaryLimitations(),
	})
}

// event appends one bounded JSONL event. ErrBudget ends the session explicitly.
func (s *runState) event(kind string, id *Identity, info any) bool {
	if s.store == nil {
		return false
	}
	s.seq++
	err := s.store.Event(Record{
		Schema:    SchemaVersion,
		Seq:       s.seq,
		UTC:       s.deps.Now().UTC().Format(time.RFC3339Nano),
		ElapsedMS: s.deps.Now().Sub(s.begin).Milliseconds(),
		Event:     kind,
		Process:   id,
		Info:      info,
	})
	if err != nil {
		if errors.Is(err, ErrBudget) {
			s.stopReason = "disk_budget"
		} else {
			s.stopReason = "error"
			s.runErr = err
		}
		return false
	}
	s.addTimeline(kind, info)
	return true
}

func (s *runState) addTimeline(kind string, info any) {
	detail := ""
	if info != nil {
		if data, err := json.Marshal(info); err == nil {
			detail = string(data)
			if len(detail) > 160 {
				detail = detail[:160] + "…"
			}
		}
	}
	now := s.deps.Now()
	entry := TimelineEntry{UTC: now.UTC().Format(time.RFC3339Nano), ElapsedMS: now.Sub(s.begin).Milliseconds(), Event: kind, Detail: detail}
	s.timeline = append(s.timeline, entry)
	cut := now.Add(-timelineWindow)
	first := 0
	for first < len(s.timeline) {
		t, err := time.Parse(time.RFC3339Nano, s.timeline[first].UTC)
		if err != nil || t.After(cut) {
			break
		}
		first++
	}
	if first > 0 {
		s.timeline = append([]TimelineEntry(nil), s.timeline[first:]...)
	}
	if len(s.timeline) > timelineMax {
		s.timeline = append([]TimelineEntry(nil), s.timeline[len(s.timeline)-timelineMax:]...)
	}
}

func (s *runState) tick(markCh <-chan struct{}) {
	now := s.deps.Now()
	discoveryErr := s.discoverAndAttach()
	if s.stopReason != "" {
		return
	}
	s.pollInstances()

	alive := s.aliveIdentities()
	s.observeAux(alive)

	var tcpErr error
	if len(alive) > 0 {
		pids := make([]uint32, 0, len(alive))
		for _, id := range alive {
			pids = append(pids, id.PID)
		}
		var snapshot map[uint32][]ConnInfo
		snapshot, tcpErr = s.deps.ReadTCP(pids)
		if tcpErr != nil {
			s.tcpUnknownPeriod(now, tcpErr)
		} else {
			s.tcpKnownPeriod(now, snapshot)
		}
	} else {
		s.lastTCPState = "无存活客户端，未查询连接表"
	}
	if s.stopReason != "" {
		return
	}

	var ifaceErr error
	var iface IfaceSnapshot
	if s.deps.ReadIfaces != nil {
		iface, ifaceErr = s.deps.ReadIfaces()
	}
	if ifaceErr != nil {
		s.ifaceUnknownPeriod(now, ifaceErr)
	} else {
		s.ifaceKnownPeriod(now, iface)
	}
	if s.stopReason != "" {
		return
	}

	if now.Sub(s.lastBeat) >= heartbeatPeriod {
		s.lastBeat = now
		s.event("observer", nil, map[string]any{
			"status":         "heartbeat",
			"alive_clients":  len(alive),
			"tcp_unknown":    s.tcpUnknown,
			"interfaces_up":  s.iface.LastUp,
			"interfaces_all": s.iface.LastUp + s.iface.LastDown,
			"admitted":       s.admitted,
			"marks":          s.markTotal,
			"written_bytes":  s.store.Written(),
		})
	}
	if mark, ok := drainMark(markCh); ok {
		_ = mark
		s.handleMark()
	}

	state, detail := s.statusText(discoveryErr, tcpErr, ifaceErr, alive)
	s.publishAux()
	s.publish(state, detail)
}

func drainMark(ch <-chan struct{}) (struct{}, bool) {
	select {
	case v := <-ch:
		return v, true
	default:
		return struct{}{}, false
	}
}

func (s *runState) discoverAndAttach() error {
	if s.deps.Discover == nil {
		return nil
	}
	candidates, err := s.deps.Discover()
	if err != nil {
		s.event("discovery_unknown", nil, map[string]any{"reason": err.Error(), "note": "进程枚举失败；不据此判断游戏未运行或网络中断"})
		return err
	}
	existingPID := make(map[uint32]bool, len(s.instances))
	for id, inst := range s.instances {
		if !inst.exited {
			existingPID[id.PID] = true
		}
	}
	denied, mismatch := 0, 0
	for _, candidate := range candidates {
		if existingPID[candidate.PID] {
			continue
		}
		target, err := s.deps.Attach(candidate)
		if err != nil {
			if errors.Is(err, errPathMismatch) {
				mismatch++
			} else {
				denied++
			}
			continue
		}
		if s.admitted >= s.cfg.MaxInstances {
			target.Close()
			s.event("instance_limit", nil, map[string]any{
				"admitted": s.admitted,
				"maximum":  s.cfg.MaxInstances,
				"note":     "达到最多 16 个客户端实例上限，观测明确结束",
			})
			s.stopReason = "instance_limit"
			return nil
		}
		id := target.Identity()
		if _, dup := s.instances[id]; dup {
			target.Close()
			continue
		}
		existingPID[id.PID] = true
		inst := &instance{id: id, target: target, started: s.deps.Now()}
		s.instances[id] = inst
		s.order = append(s.order, id)
		s.admitted++
		s.event("process_start", &id, map[string]any{
			"creation_filetime": id.Created,
			"creation_hex":      id.CreatedHex(),
			"exact_path":        "runtime/client-patched/Client.exe",
			"note":              "进程识别仅使用确切路径与 PID+创建时间；辅机计数另按固定版本白名单只读",
		})
	}
	if denied > 0 || mismatch > 0 {
		msg := fmt.Sprintf("candidates=%d denied=%d mismatch=%d", len(candidates), denied, mismatch)
		if msg != s.lastAttach {
			s.lastAttach = msg
			s.event("attach_summary", nil, map[string]any{
				"candidates":             len(candidates),
				"access_or_query_denied": denied,
				"path_mismatch_ignored":  mismatch,
				"note":                   "只附加确切 Client.exe；其他链名进程或无法查询的句柄被忽略",
			})
		}
	}
	return nil
}

func (s *runState) pollInstances() {
	now := s.deps.Now()
	for _, id := range s.order {
		inst := s.instances[id]
		if inst == nil || inst.exited {
			continue
		}
		exited, code, err := inst.target.Poll()
		if err != nil {
			if !inst.exitUnknown {
				inst.exitUnknown = true
				s.event("process_exit_unknown", &id, map[string]any{
					"reason": err.Error(),
					"note":   "无法查询退出状态；不把未知当作退出码 0",
				})
			}
			if errors.Is(err, errHandleInvalid) {
				inst.exited = true
				inst.ended = now
				inst.exitErr = err.Error()
				inst.target.Close()
			}
			continue
		}
		if !exited {
			continue
		}
		inst.exited = true
		inst.ended = now
		inst.exitCode = code
		inst.exitKnown = true
		inst.target.Close()
		s.event("process_exit", &id, map[string]any{
			"exit_code_raw":   code,
			"exit_code_dec":   code,
			"exit_code_hex":   fmt.Sprintf("0x%08X", code),
			"exit_code_known": true,
			"classification":  classifyExit(code),
			"note":            "仅记录操作系统报告的退出码；退出码 0 不能代表会话正常结束",
		})
		s.lastTCPState = fmt.Sprintf("PID %d 已退出，停止观察其连接", id.PID)
		inst.lastConns = nil
		inst.lastConnCount = 0
	}
}

func classifyExit(code uint32) string {
	switch {
	case code == 0:
		return "observed_zero"
	case code >= 0x80000000:
		return "observed_error_or_ntstatus"
	default:
		return "observed_nonzero"
	}
}

func (s *runState) aliveIdentities() []Identity {
	var alive []Identity
	for _, id := range s.order {
		if inst := s.instances[id]; inst != nil && !inst.exited {
			alive = append(alive, id)
		}
	}
	return alive
}

func (s *runState) tcpUnknownPeriod(now time.Time, err error) {
	if !s.tcpUnknown {
		s.tcpUnknown = true
		s.tcpUnknownSince = now
		s.tcp.UnknownPeriods++
		s.event("tcp_query", nil, map[string]any{
			"status": "unknown",
			"reason": err.Error(),
			"note":   "TCP 查询失败记为未知；不按连接数 0 处理",
		})
		s.tcpUnknownLogged = now
		return
	}
	if now.Sub(s.tcpUnknownLogged) >= unknownLogGap {
		s.tcpUnknownLogged = now
		s.event("tcp_query", nil, map[string]any{"status": "unknown", "reason": err.Error()})
	}
}

func (s *runState) tcpKnownPeriod(now time.Time, snapshot map[uint32][]ConnInfo) {
	if s.tcpUnknown {
		seconds := int64(now.Sub(s.tcpUnknownSince) / time.Second)
		s.tcp.UnknownSeconds += seconds
		s.tcpUnknown = false
		s.event("tcp_query", nil, map[string]any{
			"status":          "ok",
			"unknown_seconds": seconds,
			"note":            "查询恢复；未知时段不按 0 条连接处理",
		})
	}
	for _, id := range s.order {
		inst := s.instances[id]
		if inst == nil || inst.exited {
			continue
		}
		current := make(map[string]ConnInfo)
		for _, conn := range snapshot[id.PID] {
			remote, err := netip.ParseAddr(conn.RemoteIP)
			conn.Configured = err == nil && s.cfg.Server.HasIP && remote.Unmap() == s.cfg.Server.IP.Unmap()
			current[connKey(conn)] = conn
		}
		if !inst.tcpObserved {
			inst.tcpObserved = true
			configured := configuredCount(current)
			s.event("tcp_observed", &id, map[string]any{
				"count":      len(current),
				"configured": configured,
				"note":       "TCP 表查询成功；0 条也是成功的 0，不是查询失败",
			})
		}
		added, removed, changed := diffConnections(inst.lastConns, current)
		oldConfigured := configuredCount(inst.lastConns)
		newConfigured := configuredCount(current)
		if oldConfigured > 0 && newConfigured == 0 {
			s.tcp.ConfiguredZeroTransitions++
		}
		if len(added) > 0 || len(removed) > 0 || len(changed) > 0 {
			s.tcp.Added += len(added)
			s.tcp.Removed += len(removed)
			s.tcp.StateChanged += len(changed)
			s.tcp.ConfiguredAdded += configuredIn(added)
			s.tcp.ConfiguredRemoved += configuredIn(removed)
			s.event("tcp_change", &id, map[string]any{
				"added":            capConns(added),
				"removed":          capConns(removed),
				"changed":          capChanges(changed),
				"added_total":      len(added),
				"removed_total":    len(removed),
				"changed_total":    len(changed),
				"configured_total": newConfigured,
				"note":             "仅本机 TCP 表观察事实；新建/消失/归零不判断服务器踢人或互联网中断",
			})
		}

		inst.connSeen += len(added)
		inst.lastConns = current
		inst.lastConnCount = len(current)
		inst.configuredCount = newConfigured
	}
	s.lastTCPState = fmt.Sprintf("TCP 查询成功；存活客户端连接共 %d 条", totalConnections(s.instances, s.order))
	s.tcp.LastState = s.lastTCPState
}

func (s *runState) ifaceUnknownPeriod(now time.Time, err error) {
	if !s.ifaceUnknown {
		s.ifaceUnknown = true
		s.ifaceUnknownSince = now
		s.iface.UnknownPeriods++
		s.event("iface_query", nil, map[string]any{"status": "unknown", "reason": err.Error(), "note": "接口状态未知，不当作断网"})
		s.ifaceUnknownLogged = now
		return
	}
	if now.Sub(s.ifaceUnknownLogged) >= unknownLogGap {
		s.ifaceUnknownLogged = now
		s.event("iface_query", nil, map[string]any{"status": "unknown", "reason": err.Error()})
	}
}

func (s *runState) ifaceKnownPeriod(now time.Time, current IfaceSnapshot) {
	if s.ifaceUnknown {
		seconds := int64(now.Sub(s.ifaceUnknownSince) / time.Second)
		s.iface.UnknownSeconds += seconds
		s.ifaceUnknown = false
		s.event("iface_query", nil, map[string]any{"status": "ok", "unknown_seconds": seconds})
	}
	s.iface.LastUp = current.Up
	s.iface.LastDown = current.Total - current.Up
	s.iface.LastObserved = now.UTC().Format(time.RFC3339Nano)
	if s.lastIfaces == nil {
		s.event("iface_observed", nil, map[string]any{"up": current.Up, "down": current.Total - current.Up, "note": "非回环接口 up/down 数量；不含地址"})
		s.lastIfaces = &current
		return
	}
	changes := diffInterfaces(*s.lastIfaces, current)
	if len(changes) > 0 {
		s.iface.Changes += len(changes)
		s.event("iface_change", nil, map[string]any{"changes": changes, "up": current.Up, "down": current.Total - current.Up, "note": "仅接口 up/down 事实；不能证明服务器可达性"})
	}
	s.lastIfaces = &current
}

// auxCountsAsSample reports whether an auxiliary observation is a verified
// secondary-client counter observation, and may therefore be counted as a valid
// sample. Growth and no-growth are equally genuine observations: neither one
// means the display is smooth or that any defect is fixed.
//
// The legacy numeric-snapshot adapter reports AuxSampleReady only after the
// PID/creation match, freshness, mode and version checks in evaluateFileAux
// pass. The pinned native reader reports AuxCountersMoving/AuxCountersNoMove
// only after the hash/pin, module layout, five hook sites, actual role,
// practice and scene checks in evalNative (native.go) pass. Host, practice,
// unknown-version and hook-gap observations keep their own states. A raced
// two-read sample can still be labelled counters_no_growth as a fresh
// generation, so stability must be checked explicitly before counting it.
func auxCountsAsSample(o AuxObservation) bool {
	switch o.State {
	case AuxSampleReady:
		return true
	case AuxCountersMoving, AuxCountersNoMove:
		n := o.Native
		return n != nil && n.TwoReadsStable && n.HookComplete && !n.HostMode && !n.PracticeMode && n.GamePresent && n.SceneBound
	default:
		return false
	}
}

// observeAux counts every valid observation as a sample, including a repeated
// one; the heartbeat only throttles writing the event, never the count. Other
// states keep their own detail and are counted once per distinct state/detail
// transition, unchanged from the earlier behaviour.
func (s *runState) observeAux(alive []Identity) {
	observation := s.deps.Aux.Observe(alive, s.deps.Now())
	s.aux = observation
	key := string(observation.State) + "|" + observation.Detail
	now := s.deps.Now()
	changed := key != s.auxKey
	s.auxKey = key
	if auxCountsAsSample(observation) {
		s.auxSamples++
		if !changed && now.Sub(s.auxLastSampleLog) < heartbeatPeriod {
			return
		}
		s.auxLastSampleLog = now
	} else {
		if !changed {
			return
		}
		s.auxNoSample++
		s.auxLastLog = now
	}
	s.event("aux_observation", nil, observation)
}

func (s *runState) handleMark() {
	now := s.deps.Now()
	alive := s.aliveIdentities()
	configured := 0
	for _, id := range alive {
		if inst := s.instances[id]; inst != nil {
			configured += inst.configuredCount
		}
	}
	mark := MarkSummary{
		UTC: now.UTC().Format(time.RFC3339Nano), ElapsedMS: now.Sub(s.begin).Milliseconds(),
		Alive: len(alive), Configured: configured, TCPUnknown: s.tcpUnknown, TimelineLen: len(s.timeline),
	}
	s.markTotal++
	s.marks = append(s.marks, mark)
	if len(s.marks) > markListMax {
		s.marks = append([]MarkSummary(nil), s.marks[len(s.marks)-markListMax:]...)
	}
	s.event("mark", nil, map[string]any{
		"label":                         "disconnect",
		"note":                          "用户标记刚刚掉线；保留标记前 30 秒时间线，后续事件继续记录",
		"alive_clients":                 mark.Alive,
		"configured_server_connections": mark.Configured,
		"tcp_unknown":                   mark.TCPUnknown,
		"timeline_before":               append([]TimelineEntry(nil), s.timeline...),
	})
	s.publishAux()
	state, detail := s.statusText(nil, nil, nil, s.aliveIdentities())
	s.publish(state, detail)
}

func (s *runState) statusText(discoveryErr, tcpErr, ifaceErr error, alive []Identity) (string, string) {
	if discoveryErr == nil && tcpErr == nil && ifaceErr == nil {
		if s.tcpUnknown {
			tcpErr = errors.New("tcp unknown")
		}
		if s.ifaceUnknown {
			ifaceErr = errors.New("interface unknown")
		}
	}
	if discoveryErr != nil || tcpErr != nil || ifaceErr != nil {
		var parts []string
		if discoveryErr != nil {
			parts = append(parts, "进程枚举未知")
		}
		if tcpErr != nil {
			parts = append(parts, "TCP 查询未知（不按 0 条连接处理）")
		}
		if ifaceErr != nil {
			parts = append(parts, "接口查询未知（不当作断网）")
		}
		return StateQueryFailed, strings.Join(parts, "；") + "。"
	}
	if len(alive) == 0 {
		return StateWaiting, "未发现确切 Client.exe；启动游戏后会自动等待同安装的新进程。"
	}
	connections := 0
	configured := 0
	for _, id := range alive {
		if inst := s.instances[id]; inst != nil {
			connections += inst.lastConnCount
			configured += inst.configuredCount
		}
	}
	return StateMonitoring, fmt.Sprintf("客户端 %d 个；TCP 连接 %d 条（配置服务器 %d 条）。TCP 存活不代表会话正常或辅机优化正常。", len(alive), connections, configured)
}

func (s *runState) publishAux() {}

func (s *runState) publish(state, detail string) {
	if s.statusFn == nil || s.cfg == nil {
		return
	}
	aux := s.aux
	key := state + "|" + detail + "|" + string(aux.State) + "|" + aux.Detail + fmt.Sprintf("|%d", aux.ValuesCount())
	if key == s.lastStatus {
		return
	}
	s.lastStatus = key
	s.statusFn(Status{
		State:      state,
		Detail:     detail,
		Aux:        aux,
		Alive:      len(s.aliveIdentities()),
		SessionDir: s.cfg.OutputRel,
		Reason:     s.stopReason,
	})
}

func (s *runState) finish(ctx context.Context) error {
	if s.store == nil {
		return s.runErr
	}
	now := s.deps.Now()
	if s.stopReason == "" {
		if ctx.Err() != nil {
			s.stopReason = "operator_stop"
		} else {
			s.stopReason = "duration_limit"
		}
	}
	if s.tcpUnknown {
		s.tcp.UnknownSeconds += int64(now.Sub(s.tcpUnknownSince) / time.Second)
	}
	if s.ifaceUnknown {
		s.iface.UnknownSeconds += int64(now.Sub(s.ifaceUnknownSince) / time.Second)
	}
	for _, id := range s.order {
		if inst := s.instances[id]; inst != nil && !inst.exited {
			inst.target.Close()
		}
	}
	alive := s.aliveIdentities()
	s.aux = s.deps.Aux.Observe(alive, now)
	endInfo := map[string]any{"reason": s.stopReason, "elapsed_ms": now.Sub(s.begin).Milliseconds(), "instances": s.admitted, "marks": s.markTotal, "written_bytes": s.store.Written()}
	s.event("end", nil, endInfo)

	summary := Summary{
		Schema: SchemaVersion, Reason: s.stopReason,
		StartedUTC: s.begin.UTC().Format(time.RFC3339Nano), EndedUTC: now.UTC().Format(time.RFC3339Nano),
		ElapsedMS: now.Sub(s.begin).Milliseconds(), DurationLimitMS: s.cfg.Duration.Milliseconds(), IntervalMS: s.cfg.Interval.Milliseconds(),
		MaxInstances: s.cfg.MaxInstances, BudgetBytes: s.cfg.BudgetBytes, WrittenBytes: s.store.Written(),
		ConfiguredServer: s.cfg.Server.Display(), Interfaces: s.iface,
		Marks: append([]MarkSummary(nil), s.marks...), MarkTotal: s.markTotal,
		Aux: s.aux, AuxSamples: s.auxSamples, AuxNoSample: s.auxNoSample,
		Limitations: summaryLimitations(),
	}
	for _, id := range s.order {
		inst := s.instances[id]
		if inst == nil {
			continue
		}
		item := InstanceSummary{
			Identity: inst.id, StartedUTC: inst.started.UTC().Format(time.RFC3339Nano),
			Exited: inst.exited, ExitCodeKnown: inst.exitKnown, ExitError: inst.exitErr,
			ConnectionSeen: inst.connSeen, LastConnections: inst.lastConnCount,
		}
		if inst.exited {
			item.EndedUTC = inst.ended.UTC().Format(time.RFC3339Nano)
		}
		if inst.exitKnown {
			item.ExitCodeRaw = inst.exitCode
			item.ExitCodeHex = fmt.Sprintf("0x%08X", inst.exitCode)
		}
		summary.Instances = append(summary.Instances, item)
	}
	if s.tcp.LastState == "" {
		s.tcp.LastState = s.lastTCPState
	}
	summary.TCP = s.tcp
	text := renderSummaryText(summary)
	if err := s.store.WriteJSON("summary.json", summary); err != nil {
		if s.runErr == nil {
			s.runErr = fmt.Errorf("写入 summary.json: %w", err)
		}
	}
	if err := s.store.WriteText("摘要.txt", text); err != nil {
		if s.runErr == nil {
			s.runErr = fmt.Errorf("写入中文摘要: %w", err)
		}
	}
	_ = s.store.Close()
	if s.statusFn != nil {
		detail := "观测已结束：" + reasonText(s.stopReason)
		if s.runErr != nil {
			detail += "（摘要写入错误：" + s.runErr.Error() + "）"
		}
		s.statusFn(Status{State: StateEnded, Detail: detail, Aux: s.aux, Alive: len(s.aliveIdentities()), SessionDir: s.cfg.OutputRel, Reason: s.stopReason})
	}
	return s.runErr
}

func waitNext(ctx context.Context, d time.Duration, markCh <-chan struct{}, onMark func()) bool {
	deadline := time.Now().Add(d)
	for {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return false
		}
		timer := time.NewTimer(remaining)
		select {
		case <-ctx.Done():
			timer.Stop()
			return true
		case <-timer.C:
			return false
		case <-markCh:
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			if onMark != nil {
				onMark()
			}
		}
	}
}

func connKey(c ConnInfo) string {
	return fmt.Sprintf("%s|%d|%s|%d", c.Proto, c.LocalPort, c.RemoteIP, c.RemotePort)
}

func configuredCount(conns map[string]ConnInfo) int {
	n := 0
	for _, c := range conns {
		if c.Configured {
			n++
		}
	}
	return n
}

func configuredIn(conns []ConnInfo) int {
	n := 0
	for _, c := range conns {
		if c.Configured {
			n++
		}
	}
	return n
}

func totalConnections(instances map[Identity]*instance, order []Identity) int {
	total := 0
	for _, id := range order {
		if inst := instances[id]; inst != nil && !inst.exited {
			total += inst.lastConnCount
		}
	}
	return total
}

type ConnChange struct {
	Before ConnInfo `json:"before"`
	After  ConnInfo `json:"after"`
}

func diffConnections(old, current map[string]ConnInfo) (added, removed []ConnInfo, changed []ConnChange) {
	keys := make([]string, 0, len(current))
	for key := range current {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		conn := current[key]
		previous, ok := old[key]
		if !ok {
			added = append(added, conn)
		} else if previous.State != conn.State {
			changed = append(changed, ConnChange{Before: previous, After: conn})
		}
	}
	oldKeys := make([]string, 0, len(old))
	for key := range old {
		oldKeys = append(oldKeys, key)
	}
	sort.Strings(oldKeys)
	for _, key := range oldKeys {
		if _, ok := current[key]; !ok {
			removed = append(removed, old[key])
		}
	}
	return added, removed, changed
}

func capChanges(changes []ConnChange) []ConnChange {
	if len(changes) <= eventArrayMax {
		return changes
	}
	return changes[:eventArrayMax]
}

func capConns(conns []ConnInfo) []ConnInfo {
	if len(conns) <= eventArrayMax {
		return conns
	}
	return conns[:eventArrayMax]
}

func diffInterfaces(old, current IfaceSnapshot) []IfaceChange {
	var changes []IfaceChange
	keys := make([]uint32, 0, len(current.State))
	for key := range current.State {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
	for _, key := range keys {
		was, existed := old.State[key]
		now := current.State[key]
		name := current.Names[key]
		if name == "" {
			name = fmt.Sprintf("接口%d", key)
		}
		if !existed || was != now {
			changes = append(changes, IfaceChange{Name: name, Change: boolText(now, "up", "down")})
		}
	}
	oldKeys := make([]uint32, 0, len(old.State))
	for key := range old.State {
		oldKeys = append(oldKeys, key)
	}
	sort.Slice(oldKeys, func(i, j int) bool { return oldKeys[i] < oldKeys[j] })
	for _, key := range oldKeys {
		if _, ok := current.State[key]; !ok {
			name := old.Names[key]
			if name == "" {
				name = fmt.Sprintf("接口%d", key)
			}
			changes = append(changes, IfaceChange{Name: name, Change: "down"})
		}
	}
	return changes
}
