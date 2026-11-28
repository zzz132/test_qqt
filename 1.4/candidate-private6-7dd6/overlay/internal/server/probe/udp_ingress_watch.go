package probe

// This diagnostic candidate targets the deployed Windows/amd64 server. The
// Windows volume check rejects network mappings as well as UNC paths. Nothing
// here reads identities, payloads, addresses, or product/runtime logs.
import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"time"

	"golang.org/x/sys/windows"
)

const (
	udpWatchEnvironment = "QQT_UDP_WATCH_DIR"
	udpWatchDelayEnv    = "QQT_UDP_WATCH_DELAY_SECONDS"
	udpWatchWaitEnv     = "QQT_UDP_WATCH_WAIT_FOR_START"
	udpWatchStartName   = "start.capture"
	udpWatchMaxWait     = time.Hour
	udpWatchInterval    = time.Second
	udpWatchLifetime    = 120 * time.Second
	udpWatchMaxBytes    = 4 << 20
	udpWatchFileSlots   = 256
	udpWatchPhaseShift  = 56
	udpWatchTimeMask    = uint64(1<<udpWatchPhaseShift) - 1
)

type udpWatchPhase uint8

const (
	udpWatchIdle udpWatchPhase = iota
	udpWatchHandler
	udpWatchHealth
	udpWatchSummaryLog
)

// Only the listener consumer writes phase. A single atomic word makes phase
// and its monotonic start coherent to the independent observer. An idle word
// is zero; idle age is deliberately not presented as handler work.
type udpIngressWatch struct {
	relaySlot     *atomic.Pointer[udpRelayWatchCounters]
	relayCounters *udpRelayWatchCounters // written/read only by this observer
	origin        time.Time
	delay         time.Duration
	waitForStart  bool
	phase         atomic.Uint64
	cancel        context.CancelFunc
	done          chan struct{} // observer completion, never joined by listener teardown
}

type udpWatchSample struct {
	RelayGlobalCumulative *udpRelayWatchSnapshot `json:"relay_global_cumulative,omitempty"`
	Version               int                    `json:"version"`
	TimeUTC               string                 `json:"time_utc"`
	ElapsedMS             int64                  `json:"elapsed_ms"`
	Phase                 string                 `json:"phase"`
	PhaseAgeMS            float64                `json:"phase_age_ms"`
	QueueObservation      string                 `json:"queue_observation"`
	QueuePackets          int                    `json:"queue_packets"`
	QueueBytes            int                    `json:"queue_bytes"`
	OldestAgeMS           float64                `json:"oldest_age_ms"`
}

// No enabled environment => no allocation, file operation, clock, atomic,
// goroutine or cancellation object. Call sites only branch on the nil result.
// All potentially slow directory/file work is done by the one observer, never
// by the consumer or while holding queue.mu.
func startUDPIngressWatch(parent context.Context, queue *udpReceiveQueue, relaySlots ...*atomic.Pointer[udpRelayWatchCounters]) *udpIngressWatch {
	dir := os.Getenv(udpWatchEnvironment)
	if dir == "" || !udpWatchAbsoluteLocalSyntax(dir) {
		return nil
	}
	delayText := os.Getenv(udpWatchDelayEnv)
	var delaySeconds uint64
	if delayText != "" {
		for _, digit := range delayText {
			if digit < '0' || digit > '9' {
				return nil
			}
		}
		var err error
		delaySeconds, err = strconv.ParseUint(delayText, 10, 32)
		if err != nil || delaySeconds > 3600 {
			return nil
		}
	}
	waitText := os.Getenv(udpWatchWaitEnv)
	if waitText != "" && waitText != "1" {
		return nil
	}
	ctx, cancel := context.WithCancel(parent)
	watch := &udpIngressWatch{origin: time.Now(), delay: time.Duration(delaySeconds) * time.Second, waitForStart: waitText == "1", cancel: cancel, done: make(chan struct{})}
	if len(relaySlots) != 0 {
		watch.relaySlot = relaySlots[0]
	}
	go watch.runFile(ctx, queue, dir)
	return watch
}

func udpWatchAbsoluteLocalSyntax(dir string) bool {
	volume := filepath.VolumeName(dir)
	return filepath.IsAbs(dir) && len(volume) == 2 && volume[1] == ':' &&
		(volume[0] >= 'A' && volume[0] <= 'Z' || volume[0] >= 'a' && volume[0] <= 'z')
}

func udpWatchLocalDirectory(dir string) (string, error) {
	if !udpWatchAbsoluteLocalSyntax(dir) {
		return "", fmt.Errorf("invalid diagnostic directory")
	}
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil || !udpWatchAbsoluteLocalSyntax(resolved) {
		return "", fmt.Errorf("invalid diagnostic directory")
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf("invalid diagnostic directory")
	}
	path, err := windows.UTF16PtrFromString(resolved)
	if err != nil {
		return "", fmt.Errorf("invalid diagnostic directory")
	}
	volume := make([]uint16, 32768)
	if err := windows.GetVolumePathName(path, &volume[0], uint32(len(volume))); err != nil {
		return "", fmt.Errorf("invalid diagnostic directory")
	}
	switch windows.GetDriveType(&volume[0]) {
	case windows.DRIVE_FIXED, windows.DRIVE_REMOVABLE, windows.DRIVE_RAMDISK:
		return resolved, nil
	default:
		return "", fmt.Errorf("diagnostic directory is not on a local disk")
	}
}

// Anonymous names contain no port, IP, PID, account, listener or source path.
// The finite namespace also bounds repeated runs to 256 * 4 MiB in one dir.
// Existing entries, including links, are never overwritten or removed.
func openUDPWatchFile(ctx context.Context, dir string) (*os.File, error) {
	resolved, err := udpWatchLocalDirectory(dir)
	if err != nil {
		return nil, err
	}
	for ordinal := 1; ordinal <= udpWatchFileSlots; ordinal++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		name := fmt.Sprintf("udp-watch-%03d.jsonl", ordinal)
		file, err := os.OpenFile(filepath.Join(resolved, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if os.IsExist(err) {
			continue
		}
		return file, err
	}
	return nil, fmt.Errorf("diagnostic file slots exhausted")
}

func (watch *udpIngressWatch) begin(phase udpWatchPhase) {
	nanos := uint64(time.Since(watch.origin)) & udpWatchTimeMask
	watch.phase.Store(uint64(phase)<<udpWatchPhaseShift | nanos)
}

func (watch *udpIngressWatch) idle() { watch.phase.Store(0) }

func (watch *udpIngressWatch) snapshot(queue *udpReceiveQueue) udpWatchSample {
	packed := watch.phase.Load()
	now := time.Now()
	elapsed := now.Sub(watch.origin)
	sample := udpWatchSample{Version: 3, TimeUTC: now.UTC().Format(time.RFC3339Nano), ElapsedMS: elapsed.Milliseconds(), Phase: "idle", QueueObservation: "not_queued"}
	phase := udpWatchPhase(packed >> udpWatchPhaseShift)
	if phase != udpWatchIdle {
		age := elapsed - time.Duration(packed&udpWatchTimeMask)
		if age < 0 {
			age = 0
		}
		sample.PhaseAgeMS = float64(age) / float64(time.Millisecond)
		switch phase {
		case udpWatchHandler:
			sample.Phase = "handler"
		case udpWatchHealth:
			sample.Phase = "health"
		case udpWatchSummaryLog:
			sample.Phase = "summary_log"
		default:
			sample.Phase = "unknown"
		}
	}
	if watch.relayCounters != nil {
		relay := watch.relayCounters.snapshot()
		sample.RelayGlobalCumulative = &relay
	}
	if queue == nil {
		return sample
	}
	if !queue.mu.TryLock() {
		sample.QueueObservation = "queue_lock_busy"
		sample.QueuePackets, sample.QueueBytes, sample.OldestAgeMS = -1, -1, -1
		return sample
	}
	sample.QueueObservation = "ok"
	sample.QueuePackets, sample.QueueBytes = queue.count, queue.bytes
	var oldest time.Time
	if queue.count != 0 {
		oldest = queue.packets[queue.head].receivedAt
	}
	queue.mu.Unlock()
	if !oldest.IsZero() {
		sample.OldestAgeMS = max(0, float64(now.Sub(oldest))/float64(time.Millisecond))
	}
	return sample
}

func (watch *udpIngressWatch) runFile(ctx context.Context, queue *udpReceiveQueue, dir string) {
	defer close(watch.done)
	if ctx.Err() != nil {
		return
	}
	if watch.delay > 0 {
		timer := time.NewTimer(watch.delay)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
	}
	if ctx.Err() != nil {
		return
	}
	if watch.waitForStart && !waitUDPWatchStart(ctx, dir) {
		return
	}
	// Separate capture clock: delayed activation never resets the immutable
	// consumer phase origin. Slow file setup counts against the 120s window.
	captureStart := time.Now()
	file, err := openUDPWatchFile(ctx, dir)
	if err != nil {
		return // no server.log dependency; diagnostic failures never stop UDP
	}
	defer file.Close()
	if ctx.Err() != nil || time.Since(captureStart) >= udpWatchLifetime {
		return // slow setup must not activate counters after this capture ends
	}
	if watch.relaySlot != nil {
		watch.relayCounters = installUDPRelayWatchCounters(watch.relaySlot)
	}
	watch.run(ctx, queue, file, captureStart, udpWatchInterval, udpWatchLifetime, udpWatchMaxBytes)
}

// Only the independent observer polls this empty marker, on a validated local
// volume. A fresh directory per test prevents a previous run's marker from
// starting a new capture. No marker content is read and no directory is made.
func waitUDPWatchStart(ctx context.Context, dir string) bool {
	resolved, err := udpWatchLocalDirectory(dir)
	if err != nil || ctx.Err() != nil {
		return false
	}
	path := filepath.Join(resolved, udpWatchStartName)
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.NewTimer(udpWatchMaxWait)
	defer deadline.Stop()
	for {
		info, err := os.Lstat(path)
		if err == nil {
			return info.Mode().IsRegular() && info.Size() == 0 && ctx.Err() == nil
		}
		if !os.IsNotExist(err) {
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-deadline.C:
			return false
		case <-ticker.C:
		}
	}
}

// The observer owns serialization and writes; the consumer only publishes its
// phase word. There is intentionally no second writer goroutine or join. Local
// filesystem calls, Write and Close cannot in general be interrupted: one
// observer can outlive cancel/120s while inside such a call, but UDP teardown
// does not wait for it. Limits prevent *new* samples/writes after it returns.
func (watch *udpIngressWatch) run(ctx context.Context, queue *udpReceiveQueue, writer io.Writer, captureStart time.Time, interval, lifetime time.Duration, maxBytes int) {
	remaining := lifetime - time.Since(captureStart)
	if remaining <= 0 || ctx.Err() != nil {
		return
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	deadline := time.NewTimer(remaining)
	defer deadline.Stop()
	written := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-deadline.C:
			return
		case <-ticker.C:
			if ctx.Err() != nil || time.Since(captureStart) >= lifetime {
				return
			}
			sample := watch.snapshot(queue)
			data, err := json.Marshal(sample)
			if err != nil || len(data)+1 > maxBytes-written {
				return
			}
			data = append(data, '\n')
			if ctx.Err() != nil || time.Since(captureStart) >= lifetime {
				return
			}
			n, err := writer.Write(data)
			written += n
			if err != nil || n != len(data) {
				return
			}
		}
	}
}
