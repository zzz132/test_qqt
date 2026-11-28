package netdiag

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

var commonCodePattern = regexp.MustCompile(`^[A-Za-z0-9]{0,16}$`)

// Options controls one diagnostic run.
type Options struct {
	Root       string
	RootSource string
	Role       Role
	Stage      Stage
	CommonCode string
	Duration   time.Duration
	OutDirs    []string
	Now        func() time.Time

	Progress   func(remaining time.Duration, marks int)
	OnMark     func(at time.Time)
	PollMarker func() bool

	LaunchRequested bool
	LaunchStarted   bool
	LauncherPID     int
}

// ValidateCommonCode accepts only a short alphanumeric shared code.
func ValidateCommonCode(code string) error {
	if !commonCodePattern.MatchString(code) {
		return errors.New("共同排查编号只能包含字母和数字，长度不超过 16")
	}
	return nil
}

func randomHex(bytes int) string {
	raw := make([]byte, bytes)
	if _, err := rand.Read(raw); err != nil {
		return fmt.Sprintf("%06X", time.Now().UnixNano()&0xFFFFFF)
	}
	return strings.ToUpper(hex.EncodeToString(raw))
}

// Execute runs the complete diagnostic and writes the report. The returned
// error is limited to root resolution, validation and report writing failures;
// network findings are part of the report, not errors.
func Execute(ctx context.Context, opts Options) (*Report, SaveResult, error) {
	if opts.Duration == 0 {
		opts.Duration = DefaultDuration
	}
	if opts.Duration < MinDuration || opts.Duration > MaxDuration {
		return nil, SaveResult{}, fmt.Errorf("采样时长必须在 %s 到 %s 之间", MinDuration, MaxDuration)
	}
	if opts.Role == "" {
		opts.Role = RoleUnspecified
	}
	if opts.Stage == "" {
		opts.Stage = StageUnknown
	}
	if err := ValidateCommonCode(opts.CommonCode); err != nil {
		return nil, SaveResult{}, err
	}
	now := time.Now
	if opts.Now != nil {
		now = opts.Now
	}

	rootPath := opts.Root
	source := opts.RootSource
	if strings.TrimSpace(rootPath) == "" {
		executable, err := os.Executable()
		if err != nil {
			return nil, SaveResult{}, ErrRootNotFound
		}
		detected, detectedSource, ok := DetectRoot(executable)
		if !ok {
			return nil, SaveResult{}, ErrRootNotFound
		}
		rootPath, source = detected, detectedSource
	} else {
		resolved, err := ResolveRoot(rootPath)
		if err != nil {
			return nil, SaveResult{}, err
		}
		rootPath = resolved
		if source == "" {
			source = "命令行或手动输入"
		}
	}

	root, rootFinal, err := OpenInstallRoot(rootPath)
	if err != nil {
		return nil, SaveResult{}, fmt.Errorf("%w: 无法打开安装目录", ErrRootInvalid)
	}
	defer root.Close()

	aliaser, err := NewAliaser()
	if err != nil {
		return nil, SaveResult{}, errors.New("无法初始化报告随机别名")
	}
	loaded := LoadConfig(root, rootFinal)
	resolutions := ResolveEndpoints(ctx, loaded, aliaser)
	loaded.Notes = append(loaded.Notes, CompareChannelAddresses(loaded, resolutions)...)
	plans := SelectProbePlans(loaded, resolutions)
	knownServers := KnownServerDisplays(aliaser, loaded, resolutions)

	start := now()
	report := &Report{
		SchemaVersion:  SchemaVersion,
		ToolVersion:    ToolVersion,
		SourceRevision: SourceRevision,
		RunID:          randomHex(3),
		Role:           string(opts.Role),
		RoleLabel:      RoleLabel(opts.Role),
		Stage:          string(opts.Stage),
		StageLabel:     StageLabel(opts.Stage),
		CommonCode:     opts.CommonCode,
		PlannedSeconds: int(opts.Duration / time.Second),
		Root:           InspectRoot(rootPath),
		ConfigFiles:    loaded.Files,
		ConfigNotes:    loaded.Notes,
		Endpoints:      BuildEndpointReports(loaded, plans, aliaser),
		DNS:            DNSReports(aliaser, resolutions),
		UDP:            CheckLocalUDP(),
		Privacy:        PrivacyStatement,
	}
	report.Root.Source = source
	report.Launch = LaunchEvidence{Mode: "passive", Note: "普通模式：未对游戏子进程设置 QQT_SOCKET_OBSERVE；真实游戏接收计数可能未启用。"}
	if opts.LaunchRequested {
		report.Launch = LaunchEvidence{Mode: "diagnostic", Started: opts.LaunchStarted, LauncherPID: opts.LauncherPID}
		if opts.LaunchStarted {
			report.Launch.Note = "诊断启动：临时请求客户端发布只读接收计数；是否取得有效计数以本报告的接收观察结果为准。"
		} else {
			report.Launch.Note = "请求了诊断启动，但启动未完成。"
		}
	}

	systemCh := make(chan SystemReport, 1)
	modulesCh := make(chan []ModuleFingerprint, 1)
	hashCtx, cancelHash := context.WithTimeout(ctx, 30*time.Second)
	defer cancelHash()
	go func() { systemCh <- CollectSystem(ctx, rootPath) }()
	go func() { modulesCh <- HashModules(hashCtx, root, rootFinal) }()

	nativeCh := make(chan []NativeReceiveReport, 1)
	go func() { nativeCh <- collectNativeWindow(ctx, rootFinal, aliaser, opts.Duration) }()
	sampler := newProcessSampler(aliaser, rootFinal, knownServers)
	sampleCtx, cancelSample := context.WithCancel(ctx)
	var wg sync.WaitGroup
	var probeMu sync.Mutex
	var observations []ProbeObservation
	wg.Add(2)
	go func() {
		defer wg.Done()
		probeLoop(sampleCtx, plans, start, opts.Duration, &observations, &probeMu)
	}()
	go func() {
		defer wg.Done()
		sampler.run(sampleCtx, opts.Duration)
	}()

	deadline := start.Add(opts.Duration)
	markers := make([]ManualMark, 0, 2)
	interrupted := false
	ticker := time.NewTicker(200 * time.Millisecond)
	lastSecond := -1
	if opts.Progress != nil {
		opts.Progress(opts.Duration, 0)
	}
sampling:
	for {
		select {
		case <-ctx.Done():
			interrupted = true
			break sampling
		case tick := <-ticker.C:
			if opts.PollMarker != nil && len(markers) < 20 && opts.PollMarker() {
				offset := int(tick.Sub(start) / time.Second)
				if offset < 0 {
					offset = 0
				}
				markers = append(markers, ManualMark{OffsetSeconds: offset, Clock: tick.Format("15:04:05")})
				if opts.OnMark != nil {
					opts.OnMark(tick)
				}
			}
			remaining := time.Until(deadline)
			if remaining < 0 {
				remaining = 0
			}
			second := int(remaining / time.Second)
			if second != lastSecond {
				lastSecond = second
				if opts.Progress != nil {
					opts.Progress(remaining, len(markers))
				}
			}
			if remaining <= 0 {
				break sampling
			}
		}
	}
	ticker.Stop()
	cancelSample()
	wg.Wait()

	interrupted = interrupted || ctx.Err() != nil
	report.GeneratedAt = now()
	report.ActualSeconds = int(time.Since(start) / time.Second)
	report.Interrupted = interrupted
	report.ManualMarks = markers
	report.Probes = append([]ProbeObservation(nil), observations...)
	report.Process = sampler.build()
	select {
	case report.NativeReceive = <-nativeCh:
	case <-time.After(10 * time.Second):
		report.NativeReceive = []NativeReceiveReport{{Status: NativeStatusUnknown, Unknowns: []NativeUnknown{NativeUnknownContextDone}}}
	}

	select {
	case report.System = <-systemCh:
	case <-time.After(35 * time.Second):
		report.System = SystemReport{Status: "unavailable", StatusNote: "系统摘要未在时限内完成，按未知处理。"}
	}
	select {
	case report.Modules = <-modulesCh:
	case <-time.After(20 * time.Second):
		report.Modules = []ModuleFingerprint{{Component: "模块指纹", Status: ModuleDenied}}
	}
	if report.System.StatusNote == "" && report.System.Status != "ok" {
		report.System.StatusNote = "系统信息不完整；未取得的项目按未知处理。"
	}

	report.Conclusions = BuildConclusions(report)
	report.Unverified = BuildUnverified(report)
	NormalizeReviewOrder(report)

	txt := ScrubSecrets(RenderTXT(report), scrubSecrets(rootPath, rootFinal))
	jsonData, err := RenderJSON(report)
	if err != nil {
		return report, SaveResult{}, errors.New("报告序列化失败")
	}
	jsonData = ScrubSecrets(jsonData, scrubSecrets(rootPath, rootFinal))
	if err := ValidateJSON(jsonData); err != nil {
		return report, SaveResult{}, errors.New("报告脱敏后不是有效 JSON")
	}

	dirs := opts.OutDirs
	if dirs == nil {
		executable, _ := os.Executable()
		dirs = DefaultOutputDirs(executable, "")
	}
	saved, err := SaveReport(report, txt, jsonData, dirs, report.GeneratedAt, nil)
	if err != nil {
		return report, saved, err
	}
	return report, saved, nil
}

func scrubSecrets(rootPath, rootFinal string) []string {
	var secrets []string
	add := func(value string) {
		value = strings.TrimSpace(value)
		if len(value) < 3 {
			return
		}
		secrets = append(secrets, value)
		slashed := filepath.ToSlash(value)
		if slashed != value {
			secrets = append(secrets, slashed)
		}
	}
	add(rootPath)
	add(rootFinal)
	add(`\\?\` + rootFinal)
	if home, err := os.UserHomeDir(); err == nil {
		add(home)
	}
	add(os.Getenv("USERPROFILE"))
	add(os.Getenv("USERNAME"))
	add(os.Getenv("USERDOMAIN") + `\` + os.Getenv("USERNAME"))
	if hostname, err := os.Hostname(); err == nil {
		add(hostname)
	}
	return secrets
}

func probeLoop(ctx context.Context, plans []ProbePlan, start time.Time, duration time.Duration, output *[]ProbeObservation, mu *sync.Mutex) {
	offsets := []time.Duration{0, duration / 4, duration / 2}
	for round, offset := range offsets {
		if !waitUntil(ctx, start.Add(offset)) {
			return
		}
		observations := RunProbeRound(ctx, plans, round, round+1, offset)
		mu.Lock()
		*output = append(*output, observations...)
		mu.Unlock()
	}
}

func waitUntil(ctx context.Context, target time.Time) bool {
	wait := time.Until(target)
	if wait <= 0 {
		return ctx.Err() == nil
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

type trackedInstance struct {
	info     ProcessInstance
	creation uint64
}

type instanceTracker struct {
	aliaser         *Aliaser
	instances       []trackedInstance
	active          map[uint32]int
	previous        map[uint32]string
	serial          int
	restarted       bool
	creationUnknown bool
}

func newInstanceTracker(aliaser *Aliaser) *instanceTracker {
	return &instanceTracker{aliaser: aliaser, active: make(map[uint32]int)}
}

// observe groups processes by PID plus creation time. A reused PID with a
// different creation time becomes a new instance; a process that disappears and
// later reappears also becomes a new instance.
func (tracker *instanceTracker) observe(round int, processes []rawProcess, root string) map[uint32]string {
	aliases := make(map[uint32]string)
	for _, process := range processes {
		if !strings.EqualFold(process.Name, "Client.exe") {
			continue
		}
		if process.ExePath == "" || !clientImageAllowed(root, process.ExePath) {
			continue
		}
		index, ok := tracker.active[process.PID]
		if ok {
			instance := tracker.instances[index]
			if instance.info.CreationTracked != process.CreationKnown ||
				(process.CreationKnown && instance.creation != process.CreationTicks) {
				ok = false
			}
		}
		if !ok {
			tracker.serial++
			alias := tracker.aliaser.Alias("inst", fmt.Sprintf("%d|%d|%d", process.PID, process.CreationTicks, tracker.serial))
			tracker.instances = append(tracker.instances, trackedInstance{
				info: ProcessInstance{
					Instance:        alias,
					PID:             process.PID,
					Component:       "Client.exe",
					CreationTracked: process.CreationKnown,
					CreatedTicks:    process.CreationTicks,
					FirstRound:      round,
				},
				creation: process.CreationTicks,
			})
			index = len(tracker.instances) - 1
			tracker.active[process.PID] = index
			if !process.CreationKnown {
				tracker.creationUnknown = true
			}
			if round > 0 {
				tracker.restarted = true
			}
		}
		instance := &tracker.instances[index]
		instance.info.LastRound = round
		instance.info.Samples++
		aliases[process.PID] = instance.info.Instance
	}
	for pid := range tracker.active {
		if _, ok := aliases[pid]; !ok {
			delete(tracker.active, pid)
		}
	}
	if tracker.previous != nil && !sameAliasSet(tracker.previous, aliases) {
		tracker.restarted = true
	}
	tracker.previous = aliases
	return aliases
}

func sameAliasSet(left, right map[uint32]string) bool {
	if len(left) != len(right) {
		return false
	}
	for pid, alias := range left {
		if right[pid] != alias {
			return false
		}
	}
	return true
}

type processSampler struct {
	aliaser        *Aliaser
	root           string
	knownServers   map[netip.Addr]string
	tracker        *instanceTracker
	tcp            map[string]*ProcessTCPObservation
	tcpOrder       []string
	udp            map[string]*ProcessUDPObservation
	udpOrder       []string
	snapshots      int
	listFailures   int
	tableFailures  int
	tableSuccesses int
	sawUnrelated   bool
	rowsTruncated  bool
}

func newProcessSampler(aliaser *Aliaser, root string, knownServers map[netip.Addr]string) *processSampler {
	return &processSampler{
		aliaser:      aliaser,
		root:         root,
		knownServers: knownServers,
		tracker:      newInstanceTracker(aliaser),
		tcp:          make(map[string]*ProcessTCPObservation),
		udp:          make(map[string]*ProcessUDPObservation),
	}
}

func (sampler *processSampler) run(ctx context.Context, duration time.Duration) {
	sampler.snapshot(0)
	interval := 4 * time.Second
	if duration < interval {
		interval = duration
	}
	if interval < time.Second {
		interval = time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	round := 1
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			sampler.snapshot(round)
			round++
		}
	}
}

func (sampler *processSampler) snapshot(round int) {
	processes, err := listClientProcesses()
	if err != nil {
		sampler.listFailures++
		return
	}
	sampler.snapshots++
	for _, process := range processes {
		if strings.EqualFold(process.Name, "Client.exe") && process.ExePath != "" && !clientImageAllowed(sampler.root, process.ExePath) {
			sampler.sawUnrelated = true
		}
	}
	current := sampler.tracker.observe(round, processes, sampler.root)
	if len(current) == 0 {
		return
	}

	tcpRows, tcpErr := readTCPTable()
	udpRows, udpErr := readUDPTable()
	if tcpErr != nil && udpErr != nil {
		sampler.tableFailures++
	} else {
		sampler.tableSuccesses++
	}
	if tcpErr == nil {
		for _, row := range tcpRows {
			instance, ok := current[row.PID]
			if !ok {
				continue
			}
			if len(sampler.tcp) >= 200 {
				sampler.rowsTruncated = true
				break
			}
			local := sampler.aliaser.Describe(row.LocalAddr, false)
			remote := "—"
			if row.RemoteAddr.IsValid() && !row.RemoteAddr.IsUnspecified() && row.RemotePort != 0 {
				if display, known := sampler.knownServers[row.RemoteAddr]; known {
					remote = display + "（配置目标）"
				} else {
					remote = sampler.aliaser.Describe(row.RemoteAddr, true)
				}
			}
			state := tcpStateCode(row.State)
			key := fmt.Sprintf("%s|%s|%d|%s|%d|%s", instance, local, row.LocalPort, remote, row.RemotePort, state)
			observation, ok := sampler.tcp[key]
			if !ok {
				observation = &ProcessTCPObservation{
					FirstRound:    round,
					Instance:      instance,
					PID:           row.PID,
					LocalAddress:  local,
					LocalPort:     int(row.LocalPort),
					RemoteAddress: remote,
					RemotePort:    int(row.RemotePort),
					State:         state,
					StateLabel:    tcpStateLabel(row.State),
				}
				sampler.tcp[key] = observation
				sampler.tcpOrder = append(sampler.tcpOrder, key)
			}
			observation.LastRound = round
			observation.Samples++
		}
	}
	if udpErr == nil {
		for _, row := range udpRows {
			instance, ok := current[row.PID]
			if !ok {
				continue
			}
			if len(sampler.udp) >= 100 {
				sampler.rowsTruncated = true
				break
			}
			local := sampler.aliaser.Describe(row.LocalAddr, false)
			key := fmt.Sprintf("%s|%s|%d", instance, local, row.LocalPort)
			observation, ok := sampler.udp[key]
			if !ok {
				observation = &ProcessUDPObservation{
					FirstRound:   round,
					Instance:     instance,
					PID:          row.PID,
					LocalAddress: local,
					LocalPort:    int(row.LocalPort),
				}
				sampler.udp[key] = observation
				sampler.udpOrder = append(sampler.udpOrder, key)
			}
			observation.LastRound = round
			observation.Samples++
		}
	}
}

func (sampler *processSampler) build() ProcessReport {
	report := ProcessReport{Restarted: sampler.tracker.restarted}
	for _, instance := range sampler.tracker.instances {
		report.Instances = append(report.Instances, instance.info)
	}
	for _, key := range sampler.tcpOrder {
		report.TCP = append(report.TCP, *sampler.tcp[key])
	}
	for _, key := range sampler.udpOrder {
		report.UDP = append(report.UDP, *sampler.udp[key])
	}
	sort.SliceStable(report.TCP, func(i, j int) bool {
		if report.TCP[i].FirstRound != report.TCP[j].FirstRound {
			return report.TCP[i].FirstRound < report.TCP[j].FirstRound
		}
		if report.TCP[i].LocalPort != report.TCP[j].LocalPort {
			return report.TCP[i].LocalPort < report.TCP[j].LocalPort
		}
		return report.TCP[i].RemotePort < report.TCP[j].RemotePort
	})
	sort.SliceStable(report.UDP, func(i, j int) bool {
		if report.UDP[i].FirstRound != report.UDP[j].FirstRound {
			return report.UDP[i].FirstRound < report.UDP[j].FirstRound
		}
		return report.UDP[i].LocalPort < report.UDP[j].LocalPort
	})

	switch {
	case sampler.snapshots == 0:
		report.Status = ProcessUnavailable
		report.Note = "进程枚举在采样期间失败，游戏连接状态按未知处理；这不代表没有连接。"
	case len(report.Instances) == 0:
		report.Status = ProcessNotObserved
		report.Note = "采样期间未观察到所选安装目录下的 Client.exe；这是未观察，不代表零连接、零流量或网络正常。"
		if sampler.sawUnrelated {
			report.Note += " 观察到同名进程但路径不在所选目录，未采集其连接。"
		}
	default:
		report.Status = ProcessObserved
		report.RootMatched = true
		if len(report.TCP) == 0 && len(report.UDP) == 0 {
			report.Note = "已观察到客户端，但采样窗口内没有采集到对应 TCP 连接或 UDP 绑定；这是未观察，不是零流量。"
		}
	}
	if sampler.listFailures > 0 {
		report.Note += fmt.Sprintf(" 有 %d 次进程枚举失败，相关轮次按未知处理。", sampler.listFailures)
	}
	if sampler.tableFailures > 0 {
		report.Note += fmt.Sprintf(" 有 %d 次连接表读取失败，相关轮次按未知处理。", sampler.tableFailures)
	}
	if sampler.tracker.creationUnknown {
		report.Note += " 部分进程创建时间不可用（权限不足），同 PID 重建的区分能力下降。"
	}
	if sampler.rowsTruncated {
		report.Note += " 连接记录较多，报告只保留前若干条。"
	}
	report.Note = strings.TrimSpace(report.Note)
	return report
}
