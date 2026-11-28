package probe

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// All tests in this file use synthetic queue records and local temporary
// files/writers only. No Server, socket, login, account, replay or session
// continuation function is executed.

func waitSyntheticWatchDone(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("synthetic observer did not finish")
	}
}

func readSyntheticWatchSamples(path string) []udpWatchSample {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var samples []udpWatchSample
	for _, line := range bytes.Split(data, []byte{'\n'}) {
		var sample udpWatchSample
		if len(line) != 0 && json.Unmarshal(line, &sample) == nil {
			samples = append(samples, sample)
		}
	}
	return samples
}

func TestUDPIngressWatchSyntheticDisabledAndInvalidDirectory(t *testing.T) {
	t.Setenv(udpWatchEnvironment, "")
	t.Setenv(udpWatchDelayEnv, "")
	if watch := startUDPIngressWatch(t.Context(), nil); watch != nil {
		t.Fatal("unset environment enabled the observer")
	}
	for _, dir := range []string{"relative", `C:relative`, `\\invalid\share\folder`, `\\?\C:\folder`} {
		t.Setenv(udpWatchEnvironment, dir)
		if watch := startUDPIngressWatch(t.Context(), nil); watch != nil {
			t.Fatal("non-local/relative syntax enabled observer")
		}
	}
	root := t.TempDir()
	missing := filepath.Join(root, "must-not-be-created")
	t.Setenv(udpWatchEnvironment, missing)
	watch := startUDPIngressWatch(t.Context(), nil)
	if watch == nil {
		t.Fatal("absolute local syntax unexpectedly rejected")
	}
	defer watch.cancel()
	waitSyntheticWatchDone(t, watch.done)
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatal("missing directory was created")
	}
	file, err := openUDPWatchFile(t.Context(), root)
	if err != nil {
		t.Fatalf("existing local directory rejected: %v", err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestUDPIngressWatchSyntheticCancelDuringDelay(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(udpWatchEnvironment, dir)
	for _, invalid := range []string{"-1", "+1", "3601", "1.5", " 1", "invalid"} {
		t.Setenv(udpWatchDelayEnv, invalid)
		if watch := startUDPIngressWatch(t.Context(), nil); watch != nil {
			watch.cancel()
			t.Fatal("invalid delay enabled observer")
		}
	}
	t.Setenv(udpWatchDelayEnv, "3600")
	watch := startUDPIngressWatch(t.Context(), nil)
	if watch == nil || watch.delay != time.Hour {
		t.Fatal("bounded delay did not enable independent observer")
	}
	time.Sleep(20 * time.Millisecond)
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatal("delayed observer opened a file before activation")
	}
	watch.cancel()
	waitSyntheticWatchDone(t, watch.done)
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatal("cancel during delay created a file")
	}
}

func TestUDPIngressWatchSyntheticManualStartAndCancel(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(udpWatchEnvironment, dir)
	t.Setenv(udpWatchDelayEnv, "")
	t.Setenv(udpWatchWaitEnv, "1")
	var slot atomic.Pointer[udpRelayWatchCounters]
	watch := startUDPIngressWatch(t.Context(), nil, &slot)
	if watch == nil {
		t.Fatal("manual-start observer was not armed")
	}
	defer watch.cancel()
	time.Sleep(30 * time.Millisecond)
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 || slot.Load() != nil {
		t.Fatal("manual-start observer captured before the marker")
	}
	marker := filepath.Join(dir, udpWatchStartName)
	if err := os.WriteFile(marker, nil, 0600); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Second)
	for slot.Load() == nil && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if slot.Load() == nil {
		t.Fatal("empty marker did not activate observation")
	}
	watch.cancel()
	waitSyntheticWatchDone(t, watch.done)
	if info, err := os.Stat(marker); err != nil || info.Size() != 0 {
		t.Fatal("observer changed the start marker")
	}

	cancelDir := t.TempDir()
	t.Setenv(udpWatchEnvironment, cancelDir)
	var cancelSlot atomic.Pointer[udpRelayWatchCounters]
	cancelWatch := startUDPIngressWatch(t.Context(), nil, &cancelSlot)
	if cancelWatch == nil {
		t.Fatal("cancel observer setup failed")
	}
	cancelWatch.cancel()
	waitSyntheticWatchDone(t, cancelWatch.done)
	if entries, err := os.ReadDir(cancelDir); err != nil || len(entries) != 0 || cancelSlot.Load() != nil {
		t.Fatal("cancelled manual observer activated or created an output file")
	}
	for _, invalid := range []string{"0", "true", " 1", "2"} {
		t.Setenv(udpWatchWaitEnv, invalid)
		if invalidWatch := startUDPIngressWatch(t.Context(), nil); invalidWatch != nil {
			invalidWatch.cancel()
			t.Fatal("invalid manual-start value enabled observation")
		}
	}
}

func TestUDPIngressWatchSyntheticManualStartRejectsNonemptyMarker(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, udpWatchStartName), []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	if waitUDPWatchStart(t.Context(), dir) {
		t.Fatal("nonempty marker enabled observation")
	}
}

func TestUDPIngressWatchSyntheticQueueSnapshotDoesNotConsume(t *testing.T) {
	queue := newUDPReceiveQueue(4, 128)
	if !queue.push(t.Context(), udpReceivedPacket{data: []byte("synthetic"), length: 9, receivedAt: time.Now().Add(-50 * time.Millisecond)}) {
		t.Fatal("synthetic queue setup failed")
	}
	watch := &udpIngressWatch{origin: time.Now()}
	beforeReport, beforeWait, beforeHandler := queue.report, queue.waitHistogram, queue.handlerHistogram
	ready, space := len(queue.ready), len(queue.space)
	sample := watch.snapshot(queue)
	if sample.QueueObservation != "ok" || sample.QueuePackets != 1 || sample.QueueBytes != 9 || sample.OldestAgeMS < 40 {
		t.Fatalf("unexpected synthetic snapshot: %+v", sample)
	}
	if queue.report != beforeReport || !reflect.DeepEqual(queue.waitHistogram, beforeWait) ||
		!reflect.DeepEqual(queue.handlerHistogram, beforeHandler) || len(queue.ready) != ready || len(queue.space) != space {
		t.Fatal("observer mutated report/histogram/notification state")
	}
	queue.mu.Lock()
	busy := watch.snapshot(queue) // would deadlock if snapshot used Lock
	queue.mu.Unlock()
	if busy.QueueObservation != "queue_lock_busy" || busy.QueuePackets != -1 || busy.QueueBytes != -1 || busy.OldestAgeMS != -1 {
		t.Fatalf("lock contention not reported as unknown: %+v", busy)
	}
	packet, ok := queue.pop()
	if !ok || string(packet.data) != "synthetic" {
		t.Fatal("snapshot consumed or changed packet")
	}
}

func TestUDPIngressWatchSyntheticUnfinishedHandlerAgeGrows(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(udpWatchEnvironment, dir)
	t.Setenv(udpWatchDelayEnv, "")
	queue := newUDPReceiveQueue(2, 64)
	if !queue.push(t.Context(), udpReceivedPacket{data: []byte("synthetic"), length: 9, receivedAt: time.Now()}) {
		t.Fatal("synthetic enqueue failed")
	}
	watch := startUDPIngressWatch(t.Context(), queue)
	if watch == nil {
		t.Fatal("existing local diagnostic directory was not enabled")
	}
	defer watch.cancel()
	entered, release, handlerDone := make(chan struct{}), make(chan struct{}), make(chan struct{})
	go func() {
		watch.begin(udpWatchHandler)
		close(entered)
		<-release // no actual handler, network, session or log function
		watch.idle()
		close(handlerDone)
	}()
	<-entered
	defer func() { close(release); <-handlerDone }()
	path := filepath.Join(dir, "udp-watch-001.jsonl")
	var samples []udpWatchSample
	deadline := time.Now().Add(3500 * time.Millisecond)
	for time.Now().Before(deadline) {
		samples = readSyntheticWatchSamples(path)
		if len(samples) >= 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(samples) < 2 {
		t.Fatal("independent 1s observer did not record unfinished synthetic handler")
	}
	first, last := samples[0], samples[len(samples)-1]
	if _, err := time.Parse(time.RFC3339Nano, first.TimeUTC); err != nil {
		t.Fatal("snapshot UTC timestamp missing or malformed")
	}
	if first.Phase != "handler" || last.Phase != "handler" || last.PhaseAgeMS <= first.PhaseAgeMS+500 || last.OldestAgeMS <= first.OldestAgeMS+500 {
		t.Fatalf("unfinished handler/queue age did not grow: first=%+v last=%+v", first, last)
	}
	select {
	case <-handlerDone:
		t.Fatal("handler completed before observations")
	default:
	}
	t.Logf("unfinished handler sampled at %.1fms and %.1fms; queue oldest %.1fms -> %.1fms", first.PhaseAgeMS, last.PhaseAgeMS, first.OldestAgeMS, last.OldestAgeMS)
	watch.cancel()
	waitSyntheticWatchDone(t, watch.done)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{dir, "127.0.0.1", "synthetic", "account", "remote", "credential", "payload"} {
		if bytes.Contains(data, []byte(forbidden)) {
			t.Fatal("diagnostic content leaked a source/path/payload field")
		}
	}
}

func TestUDPIngressWatchSyntheticPhasesAreCoherentAndAllocationFree(t *testing.T) {
	watch := &udpIngressWatch{origin: time.Now().Add(-time.Second)}
	for _, item := range []struct {
		phase udpWatchPhase
		name  string
	}{{udpWatchHandler, "handler"}, {udpWatchHealth, "health"}, {udpWatchSummaryLog, "summary_log"}} {
		watch.begin(item.phase)
		sample := watch.snapshot(nil)
		if sample.Phase != item.name || sample.PhaseAgeMS < 0 || sample.PhaseAgeMS > 100 || sample.ElapsedMS < 900 {
			t.Fatalf("incoherent phase/start pair: %+v", sample)
		}
	}
	if allocations := testing.AllocsPerRun(1000, func() { watch.begin(udpWatchHandler); watch.idle() }); allocations != 0 {
		t.Fatalf("enabled consumer phase pair allocated: %v", allocations)
	}
	watch.idle()
	if sample := watch.snapshot(nil); sample.Phase != "idle" || sample.PhaseAgeMS != 0 {
		t.Fatal("idle retained an old phase age")
	}
}

type syntheticBlockedUDPWatchWriter struct {
	entered chan struct{}
	release chan struct{}
}

func (writer *syntheticBlockedUDPWatchWriter) Write(data []byte) (int, error) {
	close(writer.entered)
	<-writer.release
	return len(data), nil
}

func TestUDPIngressWatchSyntheticCancelDoesNotJoinBlockedWriter(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	watch := &udpIngressWatch{origin: time.Now(), cancel: cancel}
	queue := newUDPReceiveQueue(2, 64)
	writer := &syntheticBlockedUDPWatchWriter{entered: make(chan struct{}), release: make(chan struct{})}
	done := make(chan struct{})
	go func() {
		watch.run(ctx, queue, writer, time.Now(), time.Millisecond, time.Second, udpWatchMaxBytes)
		close(done)
	}()
	select {
	case <-writer.entered:
	case <-time.After(time.Second):
		t.Fatal("synthetic writer not entered")
	}
	// Sampling released queue.mu before Write. Consumer work stays possible.
	if !queue.push(t.Context(), udpReceivedPacket{data: []byte("x"), length: 1}) {
		t.Fatal("diagnostic writer blocked synthetic consumer queue")
	}
	if _, ok := queue.pop(); !ok {
		t.Fatal("diagnostic writer consumed synthetic queue")
	}
	watch.begin(udpWatchHealth)
	watch.idle()
	start := time.Now()
	watch.cancel() // exact non-joining operation used by the listener defer
	if time.Since(start) > 100*time.Millisecond {
		t.Fatal("cancel waited for diagnostic write")
	}
	select {
	case <-done:
		t.Fatal("test writer unexpectedly interruptible; missing blocked-write coverage")
	default:
	}
	close(writer.release)
	waitSyntheticWatchDone(t, done)
}

func TestUDPIngressWatchSyntheticSizeLifetimeAndExclusiveFiles(t *testing.T) {
	watch := &udpIngressWatch{origin: time.Now()}
	var output bytes.Buffer
	watch.run(t.Context(), nil, &output, time.Now(), time.Millisecond, 50*time.Millisecond, 700)
	if output.Len() == 0 || output.Len() > 700 || len(bytes.Split(bytes.TrimSpace(output.Bytes()), []byte{'\n'})) < 2 {
		t.Fatalf("bounded diagnostic output wrong: %d bytes", output.Len())
	}
	watch = &udpIngressWatch{origin: time.Now().Add(-time.Second)}
	var expired bytes.Buffer
	watch.run(t.Context(), nil, &expired, time.Now().Add(-time.Second), time.Millisecond, 10*time.Millisecond, udpWatchMaxBytes)
	if expired.Len() != 0 {
		t.Fatal("expired observer wrote a sample")
	}
	// A listener may already be an hour old when its capture window starts.
	// Capture lifetime must not reuse that immutable phase origin.
	watch = &udpIngressWatch{origin: time.Now().Add(-time.Hour)}
	done := make(chan struct{})
	var delayedCapture bytes.Buffer
	go func() {
		watch.run(t.Context(), nil, &delayedCapture, time.Now(), 5*time.Millisecond, 20*time.Millisecond, udpWatchMaxBytes)
		close(done)
	}()
	waitSyntheticWatchDone(t, done)
	if delayedCapture.Len() == 0 {
		t.Fatal("capture lifetime incorrectly expired with old phase origin")
	}
	dir := t.TempDir()
	sentinel := filepath.Join(dir, "udp-watch-001.jsonl")
	if err := os.WriteFile(sentinel, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	file, err := openUDPWatchFile(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(file.Name()) != "udp-watch-002.jsonl" {
		t.Fatal("exclusive anonymous slot not selected")
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(sentinel)
	if err != nil || string(data) != "keep" {
		t.Fatal("existing diagnostic entry overwritten")
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 2 {
		t.Fatal("unexpected diagnostic file count")
	}
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), "udp-watch-") {
			t.Fatal("unexpected nonanonymous file name")
		}
	}
}
