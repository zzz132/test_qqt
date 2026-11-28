package probe

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"qqtang/internal/game/contests"
)

// Independent decoder for the forensic contract; it does not invoke the
// writer or compare a reimplementation of admission decisions. All fixtures
// are synthetic server observations, not a native verifier or live game.
func nativeRecoveryDecode(t *testing.T, raw []byte) []nativeHookRecoveryMetadata {
	t.Helper()
	r := bytes.NewReader(raw)
	magic := make([]byte, 8)
	if _, err := io.ReadFull(r, magic); err != nil || string(magic) != "QQTHR01\n" {
		t.Fatal("bad recovery magic", err)
	}
	var count uint32
	if err := binary.Read(r, binary.BigEndian, &count); err != nil || count > 4096 {
		t.Fatal("bad count", err, count)
	}
	result := make([]nativeHookRecoveryMetadata, 0, count)
	for range count {
		var size uint32
		if err := binary.Read(r, binary.BigEndian, &size); err != nil || size > 1024*1024 {
			t.Fatal("bad metadata size", err, size)
		}
		body := make([]byte, size)
		if _, err := io.ReadFull(r, body); err != nil {
			t.Fatal(err)
		}
		var meta nativeHookRecoveryMetadata
		if err := json.Unmarshal(body, &meta); err != nil {
			t.Fatal(err)
		}
		var blobs uint16
		if err := binary.Read(r, binary.BigEndian, &blobs); err != nil || int(blobs) != 8+len(meta.Init.InitialExtensions) {
			t.Fatal("bad blob count", err, blobs)
		}
		targets := []*[]byte{&meta.Init.GameBeginWire, &meta.Init.SourceInventoryWitness}
		for i := range meta.Init.InitialExtensions {
			targets = append(targets, &meta.Init.InitialExtensions[i].Wire)
		}
		targets = append(targets, &meta.Wire.Wire, &meta.Capture.Body, &meta.Capture.ApplyWitness, &meta.Capture.SourceEnvelope, &meta.Capture.SourceEndWitness, &meta.Capture.ApplyEndWitness)
		for _, target := range targets {
			var size uint32
			if err := binary.Read(r, binary.BigEndian, &size); err != nil {
				t.Fatal(err)
			}
			if size == ^uint32(0) {
				*target = nil
				continue
			}
			if size > 64*1024 {
				t.Fatal("unbounded blob", size)
			}
			*target = make([]byte, size)
			if _, err := io.ReadFull(r, *target); err != nil {
				t.Fatal(err)
			}
		}
		result = append(result, meta)
	}
	if _, err := io.ReadFull(r, magic); err != nil || string(magic) != "QQTHREND" || r.Len() != 0 {
		t.Fatal("bad footer/trailing bytes", err, r.Len())
	}
	return result
}

func nativeRecoveryFailedQueue(t *testing.T, depth int) (*nativeDataHookQueue, contests.NativeDataStageInit, []byte) {
	t.Helper()
	q, err := newNativeDataHookQueue(depth, func() (*contests.NativeDataRun, error) { return nil, errors.New("synthetic factory fault") })
	if err != nil {
		t.Fatal(err)
	}
	init := nativeIntegrationInit(1701, 2701, 1900, 71, contests.NativeDataPlayer{UIN: 771, PlayerID: 1, RoleID: 2, TeamID: 3})
	init.Key.Epoch = 1
	if err = q.BeginPublishedStage(init); err != nil {
		t.Fatal(err)
	}
	wire := []byte("exact owned raw, not a normalized envelope\x00\xff")
	if err = q.AppendAcceptedWire(init.Key, contests.NativeDataAcceptedWire{UIN: 771, PlayerID: 1, Transport: "udp", WireBoundary: "full_original_udp_datagram", HasInputOuterSequence: true, InputOuterSequence: 0, HasForwardedOuterSequence: true, ForwardedOuterSequence: 42, Wire: wire}); err != nil {
		t.Fatal(err)
	}
	if err = q.SealStage(init.Key, contests.NativeDataTerminal{Outcome: "finished"}); err != nil {
		t.Fatal(err)
	}
	if _, err = q.Close(context.Background(), "finished", 1); err == nil {
		t.Fatal("fault became complete")
	}
	return q, init, wire
}

type nativeRecoveryFailWriter struct{}

func (nativeRecoveryFailWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

type nativeRecoveryPauseWriter struct {
	once             sync.Once
	entered, release chan struct{}
}

func (w *nativeRecoveryPauseWriter) Write(raw []byte) (int, error) {
	w.once.Do(func() { close(w.entered); <-w.release })
	return len(raw), nil
}

func TestNativeServerHookRecoveryTypedFieldsAndFailureOwnership(t *testing.T) {
	gate := make(chan struct{})
	q, err := newNativeDataHookQueue(8, func() (*contests.NativeDataRun, error) { <-gate; return nil, errors.New("synthetic offline factory") })
	if err != nil {
		t.Fatal(err)
	}
	init := nativeIntegrationInit(11, 22, 1601, 3, contests.NativeDataPlayer{UIN: 71, PlayerID: 2, RoleID: 4, TeamID: 5})
	init.Key.Epoch = 1
	init.PerspectiveID = "perspective"
	init.SourceInventoryWitness = []byte("inventory")
	init.InitialExtensions = []contests.NativeDataExtension{{Schema: 7, Wire: []byte{}}, {Schema: 9, Wire: nil}, {Schema: 11, Wire: []byte("prepared exact prefix")}}
	capture := contests.NativeDataCapture{Kind: "source-evidence", CaptureSessionID: "stream", CaptureID: "source-id", PerspectiveID: "perspective", ApplyID: "apply-id", ApplySequence: 0, HasApplySequence: true, ApplyWitness: []byte("apply"), SourceEnvelope: []byte("source"), UIN: 71, PlayerID: 2, Index: 4, Schema: 8, TimeMS: 9, Sequence: 10, GameTime: 11, Flag: 12, Body: []byte("native-body"), ObservedRecords: 13, DroppedRecords: 14, CaptureClosed: true, SourceEndWitness: []byte("source-end"), ApplyEndWitness: []byte("apply-end")}
	wire := contests.NativeDataAcceptedWire{ArrivalOrdinal: 99, WireBoundary: "full_original_udp_datagram", InputOuterSequence: 0, HasInputOuterSequence: true, ForwardedOuterSequence: 65536, HasForwardedOuterSequence: true, HasSingleChildMetadata: true, UIN: 71, PlayerID: 2, Transport: "udp", PackageTime: 3, PackageIndex: 4, ChildIndex: 5, Wire: []byte("original\x00\xff")}
	if err = q.BeginPublishedStage(init); err != nil {
		t.Fatal(err)
	}
	if err = q.AppendAcceptedWire(init.Key, wire); err != nil {
		t.Fatal(err)
	}
	if err = q.AppendNativeCapture(init.Key, capture); err != nil {
		t.Fatal(err)
	}
	if err = q.SealStage(init.Key, contests.NativeDataTerminal{Outcome: "finished", Missing: []string{"explicit-gap"}}); err != nil {
		t.Fatal(err)
	}
	for _, body := range [][]byte{init.GameBeginWire, init.SourceInventoryWitness, init.InitialExtensions[2].Wire, wire.Wire, capture.Body, capture.ApplyWitness, capture.SourceEnvelope, capture.SourceEndWitness, capture.ApplyEndWitness} {
		body[0] = '!'
	}
	close(gate)
	before, closeErr := q.Close(context.Background(), "finished", 1)
	if closeErr == nil || before.RecoveryRecords != 4 || before.RecoveryFootprintBytes > 8*1024*1024 {
		t.Fatal(before, closeErr)
	}
	if _, err = q.WriteRecovery(context.Background(), nativeRecoveryFailWriter{}); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err = q.WriteRecovery(ctx, io.Discard); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	pause := &nativeRecoveryPauseWriter{entered: make(chan struct{}), release: make(chan struct{})}
	done := make(chan error, 1)
	go func() { _, err := q.WriteRecovery(context.Background(), pause); done <- err }()
	<-pause.entered
	if _, err = q.WriteRecovery(context.Background(), io.Discard); !errors.Is(err, contests.ErrNativeDataConflict) {
		t.Fatal("concurrent exporter used second scratch", err)
	}
	close(pause.release)
	if err = <-done; err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	receipt, err := q.WriteRecovery(context.Background(), &out)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(out.Bytes())
	if receipt.SHA256 != hex.EncodeToString(digest[:]) || receipt.Bytes != int64(out.Len()) || receipt.Records != 4 {
		t.Fatal(receipt)
	}
	got := nativeRecoveryDecode(t, out.Bytes())
	for i, row := range got {
		if row.Ordinal != uint64(i+1) || row.Kind != byte(i+1) || row.Key != init.Key {
			t.Fatal("request identity/order", row)
		}
	}
	if string(got[0].Init.GameBeginWire) != "explicit synthetic registry fixture, not native evidence" || string(got[0].Init.SourceInventoryWitness) != "inventory" || got[0].Init.InitialExtensions[0].Wire == nil || got[0].Init.InitialExtensions[1].Wire != nil || string(got[0].Init.InitialExtensions[2].Wire) != "prepared exact prefix" || !reflect.DeepEqual(got[0].Init.Roster, init.Roster) {
		t.Fatal("initialization witness lost", got[0])
	}
	wire.Wire = []byte("original\x00\xff")
	if !reflect.DeepEqual(got[1].Wire, wire) {
		t.Fatal("original sequence/bytes changed", got[1].Wire, wire)
	}
	capture.Body = []byte("native-body")
	capture.ApplyWitness = []byte("apply")
	capture.SourceEnvelope = []byte("source")
	capture.SourceEndWitness = []byte("source-end")
	capture.ApplyEndWitness = []byte("apply-end")
	if !reflect.DeepEqual(got[2].Capture, capture) {
		t.Fatal("capture witness fields lost", got[2].Capture, capture)
	}
	after := q.recoveryReport()
	if after.RecoveryFootprintBytes != before.RecoveryFootprintBytes || after.RecoveryRecords != 4 || after.CaptureComplete || q.ownedRequests != 4 {
		t.Fatal("export/failure released ownership", after)
	}
}

func TestNativeServerHookRecoveryRetainedSlotsCountAfterDrain(t *testing.T) {
	q, err := newNativeDataHookQueue(3, func() (*contests.NativeDataRun, error) { return nil, errors.New("synthetic factory fault") })
	if err != nil {
		t.Fatal(err)
	}
	init := nativeIntegrationInit(11, 22, 1601, 3)
	init.Key.Epoch = 1
	if err = q.BeginPublishedStage(init); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err = q.AppendAcceptedWire(init.Key, contests.NativeDataAcceptedWire{Wire: []byte("bounded")}); err != nil {
			t.Fatal(err)
		}
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		q.mu.Lock()
		drained := len(q.recovery) == 3
		q.mu.Unlock()
		if drained {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("worker did not drain")
		}
		time.Sleep(time.Millisecond)
	}
	if len(q.requests) != 0 {
		t.Fatal("not testing drained channel")
	}
	if err = q.AppendAcceptedWire(init.Key, contests.NativeDataAcceptedWire{Wire: []byte("must-not-own-fourth")}); !errors.Is(err, contests.ErrNativeDataCapacity) {
		t.Fatal("retained slots escaped depth", err)
	}
	report, _ := q.Close(context.Background(), "closed", 1)
	if report.AcceptedHooks != 3 || report.RejectedHooks != 1 || q.ownedRequests != 3 || report.RecoveryRecords != 3 || report.RecoveryFootprintBytes > nativeDataHookMaxQueuedBytes {
		t.Fatal(report)
	}
}

func TestNativeServerHookRecoveryRegistryRetainsAfterCloseWithoutReservation(t *testing.T) {
	root := filepath.Join(t.TempDir(), "owned")
	s := &Server{config: Config{NativeDataHooks: NativeDataHookConfig{Enabled: true, Directory: root, DiskLimitMB: 1, QueueDepth: 8, MaxActive: 1}}, logWriter: io.Discard}
	s.initNativeDataHooks()
	r := s.nativeDataHooks
	if r == nil {
		t.Fatal("no recorder")
	}
	defer r.onShutdown() // only disposable fixture's lock
	id := strings.Repeat("a", 32)
	init := nativeIntegrationInit(11, 22, 1601, 3, contests.NativeDataPlayer{UIN: 71, PlayerID: 2})
	if err := r.BeginPublishedStage(id, init); err != nil {
		t.Fatal(err)
	}
	needle := []byte("registry must own this after real Close")
	if err := r.AppendAcceptedWire(3, 22, contests.NativeDataAcceptedWire{UIN: 71, PlayerID: 2, Wire: needle}); err != nil {
		t.Fatal(err)
	}
	closed, err := r.CloseMatch(11, 3, "finished", 1)
	if err != nil {
		t.Fatal(err)
	}
	<-closed
	if err = r.BeginPublishedStage(strings.Repeat("b", 32), nativeIntegrationInit(12, 23, 1602, 3)); !errors.Is(err, contests.ErrNativeDataCapacity) {
		t.Fatal("pending run did not retain active budget", err)
	}
	if err = r.Close(context.Background()); !errors.Is(err, ErrNativeHookRecoveryPending) {
		t.Fatal("Close discarded sole recovery holder", err)
	}
	q, err := r.RecoveryRun(11, id)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.active) != 1 || r.active[11].queue != q || q.recoveryReport().RecoveryFootprintBytes > 8*1024*1024 {
		t.Fatal("owner/budget missing")
	}
	var out bytes.Buffer
	if _, err = r.ExportRecovery(context.Background(), 11, id, &out); err != nil {
		t.Fatal(err)
	}
	rows := nativeRecoveryDecode(t, out.Bytes())
	found := false
	for _, row := range rows {
		found = found || bytes.Equal(row.Wire.Wire, needle)
	}
	if !found {
		t.Fatal("actual registry API cannot recover wire")
	}
	if _, err = r.RecoveryRun(11, strings.Repeat("c", 32)); err == nil {
		t.Fatal("cross-run recovery accepted")
	}
	if _, err = os.Stat(filepath.Join(root, nativeHookProcessLock)); err != nil {
		t.Fatal("pending Close released lock", err)
	}
	if _, err = os.Stat(filepath.Join(root, "native-data", id, nativeHookRecoveryFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("unreserved writer bypassed disk quota", err)
	}
}

func TestNativeServerHookRecoveryAutomaticDurableHandoff(t *testing.T) {
	for _, fault := range []string{"factory", "begin", "append"} {
		t.Run(fault, func(t *testing.T) {
			d, err := newNativeHookDiskBudget(NativeDataHookConfig{Directory: filepath.Join(t.TempDir(), "owned")})
			if err != nil {
				t.Fatal(err)
			}
			defer d.closeOwnedLock()
			gate := make(chan struct{})
			id := strings.Repeat("1", 32)
			var blocker string
			r, err := newNativeDataHookRegistry(8, 1, func(id string) (*contests.NativeDataRun, error) {
				<-gate
				if err := d.reserve(id); err != nil {
					return nil, err
				}
				if fault == "factory" {
					return nil, errors.New("controlled factory failure after reservation")
				}
				opts := contests.NativeDataOptions{}
				if fault == "append" {
					opts.MaxRecords = 2
				}
				run, err := contests.NewNativeDataRun(d.root, id, opts)
				if err == nil && fault == "begin" {
					blocker = filepath.Join(d.root, "native-data", id, "stage-1-22.ndj.part")
					err = os.WriteFile(blocker, []byte("existing core partial must survive"), 0600)
				}
				return run, err
			}, func(id string, report nativeDataHookReport, _ error) { d.finish(id, report) })
			if err != nil {
				t.Fatal(err)
			}
			r.onRecovery = d.persistRecovery
			r.onShutdown = d.closeOwnedLock
			init := nativeIntegrationInit(11, 22, 1601, 3, contests.NativeDataPlayer{UIN: 71, PlayerID: 2})
			if err = r.BeginPublishedStage(id, init); err != nil {
				t.Fatal(err)
			}
			q := r.active[11].queue
			needle := []byte("durable exact original " + fault)
			if err = r.AppendAcceptedWire(3, 22, contests.NativeDataAcceptedWire{UIN: 71, PlayerID: 2, Wire: needle}); err != nil {
				t.Fatal(err)
			}
			closed, err := r.CloseMatch(11, 3, "finished", 1)
			if err != nil {
				t.Fatal(err)
			}
			close(gate)
			<-closed
			if err = r.Close(context.Background()); err != nil {
				t.Fatal(err)
			}
			report := q.recoveryReport()
			if report.RecoveredRecords == 0 || report.RecoveryRecords != 0 || report.RecoverySHA256 == "" || report.RecoveryFileBytes == 0 || report.CaptureComplete || report.Run.NativeDataComplete || report.FirstError == "" {
				t.Fatal("durable recovery promoted or lost error", report)
			}
			raw, err := os.ReadFile(report.RecoveryFile)
			if err != nil {
				t.Fatal(err)
			}
			digest := sha256.Sum256(raw)
			if report.RecoverySHA256 != hex.EncodeToString(digest[:]) || report.RecoveryFileBytes != int64(len(raw)) {
				t.Fatal("receipt not actual bytes")
			}
			rows := nativeRecoveryDecode(t, raw)
			found := false
			for _, row := range rows {
				found = found || bytes.Equal(row.Wire.Wire, needle)
			}
			if !found {
				t.Fatal("durable file lacks accepted wire")
			}
			if len(r.active) != 0 || q.ownedRequests != 0 || q.queuedBytes != q.fixedBytes || len(q.recovery) != 0 {
				t.Fatal("durable release escaped accounting")
			}
			for _, request := range q.recovery[:cap(q.recovery)] {
				if !reflect.DeepEqual(request, nativeDataHookRequest{}) {
					t.Fatal("released backing still holds payload")
				}
			}
			if d.reserved != 0 || len(d.active) != 0 || d.firstErr != nil {
				t.Fatal("disk reservation not reconciled", d.reserved, d.firstErr)
			}
			if size, err := nativeHookDiskSize(d.root); err != nil || size != d.used || size > d.limit {
				t.Fatal("actual disk budget", size, d.used, err)
			}
			if _, err = os.Stat(report.RecoveryFile + ".part"); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("owned successful partial not unlinked", err)
			}
			if blocker != "" {
				raw, err := os.ReadFile(blocker)
				if err != nil || string(raw) != "existing core partial must survive" {
					t.Fatal("core collision overwritten", err)
				}
			}
			if _, err = os.Stat(filepath.Join(d.root, nativeHookProcessLock)); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("completed recovery did not release process lock", err)
			}
		})
	}
}

func TestNativeServerHookRecoveryCollisionAndBudgetKeepOwnedBytes(t *testing.T) {
	for _, fault := range []string{"partial", "published", "encoded_budget"} {
		t.Run(fault, func(t *testing.T) {
			q, _, needle := nativeRecoveryFailedQueue(t, 8)
			before := q.recoveryReport()
			d, err := newNativeHookDiskBudget(NativeDataHookConfig{Directory: filepath.Join(t.TempDir(), "owned")})
			if err != nil {
				t.Fatal(err)
			}
			defer d.closeOwnedLock()
			id := strings.Repeat("2", 32)
			if err = d.reserve(id); err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(d.root, "native-data", id)
			if err = os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, nativeHookRecoveryFile)
			if fault == "partial" {
				path += ".part"
			}
			if fault == "encoded_budget" {
				expected, e := q.WriteRecovery(context.Background(), io.Discard)
				if e != nil {
					t.Fatal(e)
				}
				path = filepath.Join(dir, "retained-sparse-budget-input")
				file, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
				if e != nil {
					t.Fatal(e)
				}
				e = file.Truncate(nativeHookRunReservation - nativeHookReportHeadroom - expected.Bytes)
				closeErr := file.Close()
				if e != nil || closeErr != nil {
					t.Fatal(e, closeErr)
				}
			} else if err = os.WriteFile(path, []byte("must never overwrite"), 0600); err != nil {
				t.Fatal(err)
			}
			if err = d.persistRecovery(context.Background(), id, q); err == nil {
				t.Fatal("failure bypassed")
			}
			after := q.recoveryReport()
			if after.RecoveryFootprintBytes != before.RecoveryFootprintBytes || after.RecoveryRecords != before.RecoveryRecords || !q.HasRecovery() {
				t.Fatal("failure released ownership", after)
			}
			var out bytes.Buffer
			if _, err = q.WriteRecovery(context.Background(), &out); err != nil || !bytes.Contains(out.Bytes(), needle) {
				t.Fatal("failure lost raw bytes", err)
			}
			if fault != "encoded_budget" {
				raw, e := os.ReadFile(path)
				if e != nil || string(raw) != "must never overwrite" {
					t.Fatal("collision changed", e)
				}
			} else if _, e := os.Stat(filepath.Join(dir, nativeHookRecoveryFile+".part")); !errors.Is(e, os.ErrNotExist) {
				t.Fatal("encoded budget checked only after write", e)
			}
			if d.reserved != nativeHookRunReservation || !d.active[id] {
				t.Fatal("failure released reservation")
			}
		})
	}
}

func TestNativeServerHookRecoveryRetryAndConcurrentClose(t *testing.T) {
	d, err := newNativeHookDiskBudget(NativeDataHookConfig{Directory: filepath.Join(t.TempDir(), "owned")})
	if err != nil {
		t.Fatal(err)
	}
	defer d.closeOwnedLock()
	blocker := filepath.Join(d.root, "native-data")
	if err = os.WriteFile(blocker, []byte("owned synthetic storage obstruction"), 0600); err != nil {
		t.Fatal(err)
	}
	id := strings.Repeat("3", 32)
	r, err := newNativeDataHookRegistry(8, 1, func(id string) (*contests.NativeDataRun, error) {
		if err := d.reserve(id); err != nil {
			return nil, err
		}
		return nil, errors.New("synthetic factory fault")
	}, func(id string, report nativeDataHookReport, _ error) { d.finish(id, report) })
	if err != nil {
		t.Fatal(err)
	}
	r.onRecovery = d.persistRecovery
	r.onShutdown = d.closeOwnedLock
	if err = r.BeginPublishedStage(id, nativeIntegrationInit(11, 22, 1601, 3)); err != nil {
		t.Fatal(err)
	}
	closed, err := r.CloseMatch(11, 3, "finished", 1)
	if err != nil {
		t.Fatal(err)
	}
	<-closed
	if err = r.Close(context.Background()); !errors.Is(err, ErrNativeHookRecoveryPending) {
		t.Fatal(err)
	}
	if err = os.Remove(blocker); err != nil {
		t.Fatal(err)
	} // exact own disposable blocker, not an evidence/user file
	entered, release := make(chan struct{}), make(chan struct{})
	r.onClosed = func(id string, report nativeDataHookReport, _ error) { close(entered); <-release; d.finish(id, report) }
	ret := make(chan error, 1)
	go func() { ret <- r.RetryRecovery(context.Background(), 11, id) }()
	<-entered
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	err = r.Close(ctx)
	cancel()
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("Close did not wait for retry receipt/budget", err)
	}
	if _, err = os.Stat(filepath.Join(d.root, nativeHookProcessLock)); err != nil {
		t.Fatal("concurrent Close released active recovery lock", err)
	}
	close(release)
	if err = <-ret; err != nil {
		t.Fatal(err)
	}
	if err = r.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(r.active) != 0 || d.reserved != 0 || d.firstErr != nil {
		t.Fatal("retry did not finish durable transfer", len(r.active), d.reserved, d.firstErr)
	}
	if _, err = os.Stat(filepath.Join(d.root, "native-data", id, nativeHookRecoveryFile)); err != nil {
		t.Fatal("retry did not persist real file", err)
	}
	t.Logf("bounded retry reconciled %d actual bytes, no native-complete promotion", d.used)
}

func TestNativeServerHookRecoveryEscapedMetadataIsCountedBeforeDisk(t *testing.T) {
	q, err := newNativeDataHookQueue(4, func() (*contests.NativeDataRun, error) { return nil, errors.New("synthetic unavailable recorder") })
	if err != nil {
		t.Fatal(err)
	}
	init := nativeIntegrationInit(11, 22, 1601, 3)
	init.Key.Epoch = 1
	init.Resources = make([]contests.NativeDataResource, 256)
	for i := range init.Resources {
		init.Resources[i] = contests.NativeDataResource{Name: strings.Repeat("\x00", 512), SHA256: strings.Repeat("\x00", 64)}
	}
	if err = q.BeginPublishedStage(init); err != nil {
		t.Fatal(err)
	}
	terminal := contests.NativeDataTerminal{Outcome: "incomplete", Missing: make([]string, 128)}
	for i := range terminal.Missing {
		terminal.Missing[i] = strings.Repeat("\x00", 512)
	}
	if err = q.SealStage(init.Key, terminal); err != nil {
		t.Fatal(err)
	}
	report, _ := q.Close(context.Background(), "incomplete", 1)
	receipt, err := q.WriteRecovery(context.Background(), io.Discard)
	if err != nil {
		t.Fatal("per-record scratch rejected capped metadata", err)
	}
	if receipt.Bytes <= int64(report.RecoveryPayloadBytes)*4 || report.RecoveryFootprintBytes > 8*1024*1024 {
		t.Fatal("encoded bytes conflated with owned byte budget", receipt, report)
	}
	t.Logf("exact escaped encoding=%d owned backing=%d counted queue+scratch=%d", receipt.Bytes, report.RecoveryPayloadBytes, report.RecoveryFootprintBytes)
}
