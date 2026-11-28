package contests

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"qqtang/internal/game/qbv"
	"qqtang/internal/protocol/game"
)

const nativeTestRunID = "abcdef0123456789abcdef0123456789"

func nativeTestInit() NativeDataStageInit {
	return NativeDataStageInit{Key: NativeDataStageKey{GameID: 41, StageGameID: 42, Epoch: 1, RoomID: 3, MapID: 1601},
		SourceRevision: "3cc02c6c83f4eddfde124f53e13e99fc19559ed2", Resources: []NativeDataResource{{Name: "synthetic.map", SHA256: strings.Repeat("a", 64)}},
		Roster: []NativeDataPlayer{{UIN: 10001, PlayerID: 1, RoleID: 7, TeamID: 1}}, GameBeginWire: []byte{0xfa, 1, 0xff, 0x80}, InitialExtensionsCaptured: true,
		InitialExtensions: []NativeDataExtension{{Schema: 58, Wire: []byte{58, 0, 0xff}}}, StartedAt: time.Date(2026, 10, 24, 1, 0, 0, 0, time.UTC), PerspectiveID: "synthetic-fixture-view"}
}

func nativeTestWire(n uint64) NativeDataAcceptedWire {
	return NativeDataAcceptedWire{ArrivalOrdinal: n, WireBoundary: "full_original_udp_datagram", InputOuterSequence: 0, HasInputOuterSequence: true, ForwardedOuterSequence: 81, HasForwardedOuterSequence: true, HasSingleChildMetadata: true, UIN: 10001, PlayerID: 1, Transport: "udp", PackageTime: 90, PackageIndex: 6, ChildIndex: 2, Wire: []byte{0xfa, 2, 0xff, 0x80, byte(n)}}
}

func nativeTestStage(t *testing.T, options NativeDataOptions) (string, *NativeDataStage) {
	t.Helper()
	root := t.TempDir()
	init := nativeTestInit()
	if options.VerifyNative != nil {
		init.SourceInventoryWitness = []byte("synthetic unit source inventory; not native evidence")
	}
	s, err := NewNativeDataStage(root, nativeTestRunID, init, options)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		s.mu.Lock()
		closing := s.closing
		s.mu.Unlock()
		if !closing {
			_, _ = s.CloseIncomplete(context.Background(), "test_cleanup")
		}
	})
	return root, s
}

func nativeTestRead(t *testing.T, root string, report NativeDataStageReport) NativeDataReadResult {
	t.Helper()
	read, err := ReadNativeDataJournal(filepath.Join(root, "native-data", report.RunID, report.DataFile))
	if err != nil {
		t.Fatal(err)
	}
	return read
}

func TestNativeDataExactCopyRepeatedWireTailKeepsNativeIncomplete(t *testing.T) {
	root, s := nativeTestStage(t, NativeDataOptions{QueueDepth: 1024})
	value := nativeTestWire(1)
	want := append([]byte(nil), value.Wire...)
	for i := 0; i < 100; i++ {
		if err := s.AppendAcceptedWire(value); err != nil {
			t.Fatal(err)
		}
	}
	value.Wire[0] = 0
	if err := s.Flush(t.Context()); err != nil {
		t.Fatal(err)
	}
	report, err := s.SealStage(t.Context(), NativeDataTerminal{Outcome: "victory"})
	if !errors.Is(err, ErrNativeDataIncomplete) || !report.JournalComplete || report.NativeDataComplete || report.AcceptedWireRecords != 100 || report.WrittenRecords != 102 {
		t.Fatalf("loss or false certification %+v %v", report, err)
	}
	if err = VerifyNativeDataStage(root, report); err != nil {
		t.Fatal(err)
	}
	read := nativeTestRead(t, root, report)
	for _, record := range read.Records {
		if record.Lane != "accepted-wire" {
			continue
		}
		var got NativeDataAcceptedWire
		if err = json.Unmarshal(record.Value, &got); err != nil || !bytes.Equal(got.Wire, want) || got.PackageTime != 90 || got.ArrivalOrdinal != 1 || !got.HasInputOuterSequence || got.InputOuterSequence != 0 || !got.HasForwardedOuterSequence || got.ForwardedOuterSequence != 81 || !got.HasSingleChildMetadata || got.WireBoundary != "full_original_udp_datagram" {
			t.Fatal("wire copied, deduplicated or rewritten", got, err)
		}
	}
	again, err := s.SealStage(t.Context(), NativeDataTerminal{Outcome: "victory"})
	if !errors.Is(err, ErrNativeDataIncomplete) || !reflect.DeepEqual(again, report) {
		t.Fatal("repeated seal changed", again, err)
	}
	if _, err = s.SealStage(t.Context(), NativeDataTerminal{Outcome: "loss"}); !errors.Is(err, ErrNativeDataConflict) {
		t.Fatal("conflicting seal accepted", err)
	}
	if err = s.AppendAcceptedWire(value); !errors.Is(err, ErrNativeDataClosed) {
		t.Fatal("append after seal accepted", err)
	}
}

type nativeFaultFile struct {
	*os.File
	writes                            atomic.Int32
	blockAt, failAt                   int32
	entered, release                  chan struct{}
	short                             bool
	writeError, syncError, closeError error
}

func (f *nativeFaultFile) Write(p []byte) (int, error) {
	n := f.writes.Add(1)
	if n == f.blockAt {
		close(f.entered)
		<-f.release
	}
	if n == f.failAt {
		if f.short {
			half := len(p) / 2
			w, err := f.File.Write(p[:half])
			if err != nil {
				return w, err
			}
			return w, nil
		}
		return 0, f.writeError
	}
	return f.File.Write(p)
}
func (f *nativeFaultFile) Sync() error {
	if f.syncError != nil {
		return f.syncError
	}
	return f.File.Sync()
}
func (f *nativeFaultFile) Close() error {
	err := f.File.Close()
	if f.closeError != nil {
		return f.closeError
	}
	return err
}

func nativeFaultOptions(t *testing.T, configure func(*nativeFaultFile)) (NativeDataOptions, **nativeFaultFile) {
	t.Helper()
	var actual *nativeFaultFile
	o := NativeDataOptions{QueueDepth: 1, openFile: func(path string) (nativeDataFile, error) {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return nil, err
		}
		actual = &nativeFaultFile{File: f}
		configure(actual)
		return actual, nil
	}}
	return o, &actual
}

func nativeAwait(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatal("journal barrier timed out")
	}
}

func TestNativeDataQueueOverflowDrainsAlreadyAcceptedTail(t *testing.T) {
	o, actual := nativeFaultOptions(t, func(f *nativeFaultFile) {
		f.blockAt = 2
		f.entered = make(chan struct{})
		f.release = make(chan struct{})
	})
	root, s := nativeTestStage(t, o)
	f := *actual
	nativeAwait(t, f.entered)
	if err := s.AppendAcceptedWire(nativeTestWire(1)); err != nil {
		t.Fatal(err)
	}
	if err := s.AppendAcceptedWire(nativeTestWire(2)); !errors.Is(err, ErrNativeDataCapacity) {
		t.Fatal(err)
	}
	close(f.release)
	report, err := s.SealStage(t.Context(), NativeDataTerminal{Outcome: "disconnect"})
	if !errors.Is(err, ErrNativeDataCapacity) || report.JournalComplete || report.NativeDataComplete || report.RejectedRecords != 1 || report.AcceptedWireRecords != 1 || report.WrittenRecords != 3 {
		t.Fatalf("overflow erased pending bytes or became successful: %+v %v", report, err)
	}
	read := nativeTestRead(t, root, report)
	if read.Records[len(read.Records)-1].Lane != "stage-end" {
		t.Fatal("queued terminal tail lost")
	}
}

func TestNativeDataFirstWriteErrorSurvivesSyncAndCloseFailures(t *testing.T) {
	for _, short := range []bool{false, true} {
		t.Run(fmt.Sprint(short), func(t *testing.T) {
			first := errors.New("first write failure")
			last := errors.New("later close failure")
			o, _ := nativeFaultOptions(t, func(f *nativeFaultFile) {
				f.failAt = 2
				f.short = short
				f.writeError = first
				f.syncError = errors.New("later sync failure")
				f.closeError = last
			})
			root, s := nativeTestStage(t, o)
			report, err := s.SealStage(t.Context(), NativeDataTerminal{Outcome: "disconnect"})
			want := first
			if short {
				want = io.ErrShortWrite
			}
			if !errors.Is(err, want) || report.JournalComplete || report.NativeDataComplete || strings.Contains(report.FirstError, last.Error()) || !strings.Contains(strings.Join(report.LaterErrors, ","), last.Error()) || !strings.Contains(strings.Join(report.LaterErrors, ","), "later sync failure") {
				t.Fatalf("first error overwritten: %+v %v", report, err)
			}
			path := filepath.Join(root, "native-data", report.RunID, report.DataFile)
			if _, err = os.Stat(path); err != nil {
				t.Fatal("partial evidence removed", err)
			}
		})
	}
}

func TestNativeDataFlushFailureAndCancellationRemainIncomplete(t *testing.T) {
	t.Run("sync", func(t *testing.T) {
		fault := errors.New("flush sync failure")
		o, _ := nativeFaultOptions(t, func(f *nativeFaultFile) { f.syncError = fault })
		_, s := nativeTestStage(t, o)
		if err := s.Flush(t.Context()); !errors.Is(err, fault) {
			t.Fatal(err)
		}
		report, err := s.SealStage(t.Context(), NativeDataTerminal{Outcome: "exit"})
		if !errors.Is(err, fault) || report.JournalComplete {
			t.Fatal(report, err)
		}
	})
	t.Run("cancel", func(t *testing.T) {
		o, actual := nativeFaultOptions(t, func(f *nativeFaultFile) {
			f.blockAt = 2
			f.entered = make(chan struct{})
			f.release = make(chan struct{})
		})
		_, s := nativeTestStage(t, o)
		nativeAwait(t, (*actual).entered)
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
		defer cancel()
		if err := s.Flush(ctx); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(err)
		}
		close((*actual).release)
		report, err := s.SealStage(t.Context(), NativeDataTerminal{Outcome: "exit"})
		if !errors.Is(err, context.DeadlineExceeded) || report.NativeDataComplete {
			t.Fatal(report, err)
		}
	})
}

func TestNativeDataManifestFailureKeepsDataAndFirstFailure(t *testing.T) {
	root, s := nativeTestStage(t, NativeDataOptions{})
	path := filepath.Join(root, "native-data", nativeTestRunID, nativeDataStageName(s.init.Key)+".seal.json.tmp")
	if err := os.WriteFile(path, []byte("reserved by injected failure"), 0600); err != nil {
		t.Fatal(err)
	}
	report, err := s.SealStage(t.Context(), NativeDataTerminal{Outcome: "victory"})
	if err == nil || report.JournalComplete || report.NativeDataComplete || report.FirstError == "" {
		t.Fatal(report, err)
	}
	if body, _ := os.ReadFile(path); string(body) != "reserved by injected failure" {
		t.Fatal("failed publication clobbered evidence")
	}
	if _, err = os.Stat(filepath.Join(root, "native-data", nativeTestRunID, report.DataFile)); err != nil {
		t.Fatal("journal removed", err)
	}
}

func nativeAppendRecording(t *testing.T, s *NativeDataStage, recording qbv.Recording, edit func(*NativeDataCapture)) {
	t.Helper()
	index := uint64(0)
	applySequence := uint64(0)
	appendCapture := func(c NativeDataCapture) {
		index++
		c.Index = index
		c.CaptureSessionID = "explicit-test-capture-session"
		c.PerspectiveID = s.init.PerspectiveID
		c.UIN = s.init.Roster[0].UIN
		c.PlayerID = s.init.Roster[0].PlayerID
		if s.options.VerifyNative != nil {
			if c.Kind == "event" {
				applySequence++
				c.CaptureID = fmt.Sprintf("synthetic-capture-%d", applySequence)
				c.ApplyID = fmt.Sprintf("synthetic-apply-%d", applySequence)
				c.ApplySequence = applySequence
				c.HasApplySequence = true
				c.ApplyWitness = []byte("synthetic unit apply witness")
			}
			if c.Kind == "end" {
				c.SourceEndWitness = []byte("synthetic unit source end")
				c.ApplyEndWitness = []byte("synthetic unit apply end")
			}
		}
		if edit != nil {
			edit(&c)
		}
		if err := s.AppendNativeCapture(c); err != nil {
			t.Fatal(err)
		}
	}
	header := make([]byte, 16)
	for i, n := range []uint32{recording.Header.Opaque0, recording.Header.LocalUIN, recording.Header.Opaque2, recording.Header.PlayerCount} {
		binary.LittleEndian.PutUint32(header[i*4:], n)
	}
	appendCapture(NativeDataCapture{Kind: "header", Body: header})
	for _, b := range recording.Bootstrap {
		appendCapture(NativeDataCapture{Kind: "bootstrap", Schema: b.Schema, Body: b.Data})
	}
	for _, e := range recording.Events {
		appendCapture(NativeDataCapture{Kind: "event", Schema: uint32(e.Schema), TimeMS: e.TimeMS, Body: e.Data, Sequence: e.Opaque[0], GameTime: e.Opaque[1], Flag: e.Opaque[2]})
	}
	appendCapture(NativeDataCapture{Kind: "end", ObservedRecords: index, CaptureClosed: true})
}

func nativeSyntheticRecording() qbv.Recording {
	return qbv.Recording{Version: 1, Header: qbv.HeaderWords{Opaque0: 0x12345678, LocalUIN: 10001, Opaque2: 0xffffffff, PlayerCount: 1},
		Bootstrap: []qbv.BootstrapRecord{{Schema: 0xfa1, Data: []byte{0xff, 0x80}}, {Schema: 0xfbb, Data: []byte{77, 0, 93}}, {Schema: 0x42a, Data: []byte{1, 2, 3}}},
		Events:    []qbv.Event{{TimeMS: 8, Schema: 0xfa2, Data: []byte{0xff, 0x80, 7}, Opaque: [3]uint32{9, 1, 0xffffffff}}, {TimeMS: 8, Schema: 0xfa2, Data: []byte{4}, Opaque: [3]uint32{0, 0xffffffff, 2}}}}
}

func TestNativeDataCoverageNeverInferredFromQBVStructure(t *testing.T) {
	for _, tc := range []struct {
		name   string
		edit   func(*NativeDataCapture)
		reason string
	}{
		{"no_verifier", nil, "native_preflight_unavailable"},
		{"capture_gap", func(c *NativeDataCapture) {
			if c.Kind == "event" {
				c.Index++
			}
		}, "native_capture_counter_gap"},
		{"ring_loss", func(c *NativeDataCapture) {
			if c.Kind == "end" {
				c.DroppedRecords = 1
			}
		}, "native_capture_tail_or_loss_unverified"},
		{"schema_high_bits", func(c *NativeDataCapture) {
			if c.Kind == "event" {
				c.Schema = 0x10000
			}
		}, "native_event_schema_out_of_range"},
		{"different_source", func(c *NativeDataCapture) {
			if c.Kind == "event" {
				c.UIN++
			}
		}, "native_capture_roster_mismatch"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, s := nativeTestStage(t, NativeDataOptions{QueueDepth: 64})
			nativeAppendRecording(t, s, nativeSyntheticRecording(), tc.edit)
			report, err := s.SealStage(t.Context(), NativeDataTerminal{Outcome: "victory"})
			if !errors.Is(err, ErrNativeDataIncomplete) || !report.JournalComplete || report.NativeDataComplete || !strings.Contains(strings.Join(report.Missing, ","), tc.reason) {
				t.Fatalf("coverage promoted: %+v %v", report, err)
			}
		})
	}
}

func TestNativeDataRecoveryRejectsChangedFileAndKeepsValidPrefix(t *testing.T) {
	root, s := nativeTestStage(t, NativeDataOptions{})
	if err := s.AppendAcceptedWire(nativeTestWire(1)); err != nil {
		t.Fatal(err)
	}
	report, _ := s.SealStage(t.Context(), NativeDataTerminal{Outcome: "loss"})
	path := filepath.Join(root, "native-data", report.RunID, report.DataFile)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	data[len(data)-1] ^= 1
	if err = os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	read, err := ReadNativeDataJournal(path)
	if err == nil || len(read.Records) != 2 || read.SHA256 == report.DataSHA256 {
		t.Fatal("corruption not detected/prefix lost", read, err)
	}
	if err = VerifyNativeDataStage(root, report); err == nil {
		t.Fatal("changed artifact certified")
	}
}

func TestNativeDataPublishedStageBarrierAndActualWireID(t *testing.T) {
	root := t.TempDir()
	run, err := NewNativeDataRun(root, nativeTestRunID, NativeDataOptions{QueueDepth: 64})
	if err != nil {
		t.Fatal(err)
	}
	first := nativeTestInit()
	if _, err = run.BeginPublishedStage(t.Context(), first); err != nil {
		t.Fatal(err)
	}
	if err = run.AppendAcceptedWire(first.Key, nativeTestWire(1)); err != nil {
		t.Fatal(err)
	}
	second := nativeTestInit()
	second.Key.Epoch = 2
	second.Key.StageGameID = 987
	second.Key.MapID = 1602
	if _, err = run.BeginPublishedStage(t.Context(), second); err != nil {
		t.Fatal(err)
	}
	if err = run.AppendAcceptedWire(second.Key, nativeTestWire(2)); err != nil {
		t.Fatal(err)
	}
	if _, err = run.SealStage(t.Context(), second.Key, NativeDataTerminal{Outcome: "victory"}); !errors.Is(err, ErrNativeDataIncomplete) {
		t.Fatal(err)
	}
	report, err := run.SealRun(t.Context(), "victory", 2)
	if !errors.Is(err, ErrNativeDataIncomplete) || report.NativeDataComplete || len(report.Stages) != 2 || report.Stages[1].Key.StageGameID != 987 || report.Stages[0].AcceptedWireRecords != 1 || !strings.Contains(strings.Join(report.Stages[0].Missing, ","), "stage_transition_without_terminal") {
		t.Fatal("transition lost tail/predicted wire ID", report, err)
	}
	for _, stage := range report.Stages {
		if err = VerifyNativeDataStage(root, stage); err != nil {
			t.Fatal(err)
		}
	}
	again, err := run.SealRun(t.Context(), "victory", 2)
	if !errors.Is(err, ErrNativeDataIncomplete) || !reflect.DeepEqual(again, report) {
		t.Fatal("run repeat changed", again, err)
	}
}

func TestNativeDataTutorialBodiesAreForensicRoundtripNotNativeCertification(t *testing.T) {
	root := os.Getenv("QQT_QBV_TUTORIAL_ROOT")
	if root == "" {
		t.Skip("set QQT_QBV_TUTORIAL_ROOT to run the original read-only tutorial corpus")
	}
	for _, name := range []string{"Tutorial1.qbv", "Tutorial2.qbv", "Tutorial3.qbv"} {
		t.Run(name, func(t *testing.T) {
			original, err := os.ReadFile(filepath.Join(root, name))
			if err != nil {
				t.Fatal(err)
			}
			recording, err := qbv.Decode(bytes.NewReader(original))
			if err != nil {
				t.Fatal(err)
			}
			init := nativeTestInit()
			init.Roster = nil
			for i := uint32(1); i <= recording.Header.PlayerCount; i++ {
				init.Roster = append(init.Roster, NativeDataPlayer{UIN: 10000 + i, PlayerID: uint16(i), RoleID: 7, TeamID: 1})
			}
			dir := t.TempDir()
			s, err := NewNativeDataStage(dir, nativeTestRunID, init, NativeDataOptions{QueueDepth: 16384})
			if err != nil {
				t.Fatal(err)
			}
			nativeAppendRecording(t, s, recording, nil)
			report, err := s.SealStage(t.Context(), NativeDataTerminal{Outcome: "tutorial_fixture"})
			if !errors.Is(err, ErrNativeDataIncomplete) || !report.JournalComplete || report.NativeDataComplete {
				t.Fatal(report, err)
			}
			read := nativeTestRead(t, dir, report)
			restored, missing := nativeDataRecording(init, read.Records)
			allowed := map[string]bool{"native_source_inventory_unverified": true, "native_source_event_identity_missing": true, "native_apply_witness_missing": true, "native_apply_order_unverified": true, "native_source_end_unverified": true, "native_apply_end_unverified": true}
			for _, reason := range missing {
				if !allowed[reason] {
					t.Fatal("unexpected corpus shape failure", missing)
				}
			}
			if !reflect.DeepEqual(restored, recording) {
				t.Fatal("native original fields/order changed", missing)
			}
			var encoded bytes.Buffer
			if err = qbv.Encode(&encoded, restored); err != nil {
				t.Fatal(err)
			}
			unpack := func(data []byte) []byte {
				t.Helper()
				r, e := zlib.NewReader(bytes.NewReader(data))
				if e != nil {
					t.Fatal(e)
				}
				raw, e := io.ReadAll(r)
				closeErr := r.Close()
				if e != nil || closeErr != nil {
					t.Fatal(e, closeErr)
				}
				return raw
			}
			if !bytes.Equal(unpack(original), unpack(encoded.Bytes())) {
				t.Fatal("full decompressed tutorial body changed")
			}
			t.Logf("forensic corpus preserved %d events; native verification intentionally absent", len(restored.Events))
		})
	}
}

func TestNativeDataInjectedVerifierAndImmutableInitialization(t *testing.T) {
	// This is a synthetic callback test, not a native engine/preflight claim.
	want := nativeSyntheticRecording()
	calls := 0
	root, s := nativeTestStage(t, NativeDataOptions{QueueDepth: 64, VerifyNative: func(ctx context.Context, report NativeDataStageReport, init NativeDataStageInit, got qbv.Recording) error {
		calls++
		if ctx.Err() != nil || !report.JournalComplete || report.DataSHA256 == "" || !reflect.DeepEqual(got, want) {
			return errors.New("synthetic verification failed")
		}
		init.GameBeginWire[0] = 0
		return nil
	}})
	nativeAppendRecording(t, s, want, nil)
	report, err := s.SealStage(t.Context(), NativeDataTerminal{Outcome: "synthetic_verified"})
	if err != nil || calls != 1 || !report.NativeDataComplete || !report.JournalComplete || s.init.GameBeginWire[0] != 0xfa {
		t.Fatal("verifier bypass or mutated owned initialization", report, err)
	}
	if err = VerifyNativeDataStage(root, report); err != nil {
		t.Fatal(err)
	}
	_, err = s.SealStage(t.Context(), NativeDataTerminal{Outcome: "synthetic_verified"})
	if err != nil || calls != 1 {
		t.Fatal("repeated seal reverified or changed", err)
	}
}

func TestNativeDataCloseFailureAndExplicitLimits(t *testing.T) {
	t.Run("close_failure", func(t *testing.T) {
		failure := errors.New("injected close failure")
		o, _ := nativeFaultOptions(t, func(f *nativeFaultFile) { f.closeError = failure })
		root, s := nativeTestStage(t, o)
		report, err := s.SealStage(t.Context(), NativeDataTerminal{Outcome: "exit"})
		if !errors.Is(err, failure) || report.JournalComplete || report.NativeDataComplete {
			t.Fatal(report, err)
		}
		if err = VerifyNativeDataStageEvidence(root, report); err != nil {
			t.Fatal("valid incomplete forensic evidence lost", err)
		}
		path := filepath.Join(root, "native-data", report.RunID, report.DataFile)
		data, _ := os.ReadFile(path)
		data[len(data)-1] ^= 1
		if err = os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		if err = VerifyNativeDataStageEvidence(root, report); err == nil {
			t.Fatal("changed incomplete evidence passed")
		}
	})
	t.Run("record_capacity", func(t *testing.T) {
		_, s := nativeTestStage(t, NativeDataOptions{QueueDepth: 64, MaxRecords: 3})
		if err := s.AppendAcceptedWire(nativeTestWire(1)); err != nil {
			t.Fatal(err)
		}
		if err := s.AppendAcceptedWire(nativeTestWire(2)); !errors.Is(err, ErrNativeDataCapacity) {
			t.Fatal(err)
		}
		report, err := s.SealStage(t.Context(), NativeDataTerminal{Outcome: "capacity"})
		if !errors.Is(err, ErrNativeDataCapacity) || report.WrittenRecords != 3 || report.NativeDataComplete {
			t.Fatal(report, err)
		}
	})
	t.Run("stage_capacity", func(t *testing.T) {
		run, err := NewNativeDataRun(t.TempDir(), nativeTestRunID, NativeDataOptions{MaxStages: 1})
		if err != nil {
			t.Fatal(err)
		}
		init := nativeTestInit()
		if _, err = run.BeginPublishedStage(t.Context(), init); err != nil {
			t.Fatal(err)
		}
		init.Key.Epoch++
		init.Key.StageGameID = 909
		if _, err = run.BeginPublishedStage(t.Context(), init); !errors.Is(err, ErrNativeDataCapacity) {
			t.Fatal(err)
		}
		report, err := run.SealRun(t.Context(), "capacity", 2)
		if !errors.Is(err, ErrNativeDataCapacity) || report.NativeDataComplete || len(report.Stages) != 1 {
			t.Fatal(report, err)
		}
	})
}

func TestNativeDataConcurrentSealRejectsNewAppendAndRetainsTail(t *testing.T) {
	o, actual := nativeFaultOptions(t, func(f *nativeFaultFile) {
		f.blockAt = 2
		f.entered = make(chan struct{})
		f.release = make(chan struct{})
	})
	root, s := nativeTestStage(t, o)
	nativeAwait(t, (*actual).entered)
	if err := s.AppendAcceptedWire(nativeTestWire(1)); err != nil {
		t.Fatal(err)
	}
	finished := make(chan struct{})
	var report NativeDataStageReport
	var sealErr error
	go func() {
		report, sealErr = s.SealStage(t.Context(), NativeDataTerminal{Outcome: "exit"})
		close(finished)
	}()
	deadline := time.Now().Add(5 * time.Second)
	for {
		s.mu.Lock()
		closing := s.closing
		s.mu.Unlock()
		if closing {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("seal never began")
		}
		time.Sleep(time.Millisecond)
	}
	if err := s.AppendAcceptedWire(nativeTestWire(2)); !errors.Is(err, ErrNativeDataClosed) {
		t.Fatal("append entered a closing queue", err)
	}
	close((*actual).release)
	nativeAwait(t, finished)
	if !errors.Is(sealErr, ErrNativeDataIncomplete) || !report.JournalComplete || report.AcceptedWireRecords != 1 || report.WrittenRecords != 3 {
		t.Fatal(report, sealErr)
	}
	if err := VerifyNativeDataStage(root, report); err != nil {
		t.Fatal(err)
	}
}

func TestNativeDataUpstreamLossSignalDoesNotWaitForDiskOrStageMutex(t *testing.T) {
	firstFile := atomic.Bool{}
	options, actual := nativeFaultOptions(t, func(f *nativeFaultFile) {
		if !firstFile.Swap(true) {
			f.blockAt = 2
			f.entered = make(chan struct{})
			f.release = make(chan struct{})
		}
	})
	run, err := NewNativeDataRun(t.TempDir(), nativeTestRunID, options)
	if err != nil {
		t.Fatal(err)
	}
	init := nativeTestInit()
	stage, err := run.BeginPublishedStage(t.Context(), init)
	if err != nil {
		t.Fatal(err)
	}
	oldFile := *actual
	nativeAwait(t, oldFile.entered)
	second := init
	second.Key.Epoch++
	second.Key.StageGameID = 987
	second.Key.MapID = 1602
	beginDone := make(chan struct{})
	var beginErr error
	go func() { _, beginErr = run.BeginPublishedStage(t.Context(), second); close(beginDone) }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		stage.mu.Lock()
		closing := stage.closing
		stage.mu.Unlock()
		if closing {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("transition did not begin")
		}
		time.Sleep(time.Millisecond)
	}
	marked := make(chan struct{})
	go func() { run.MarkIncomplete("outer_observer_queue_overflow"); close(marked) }()
	nativeAwait(t, marked)
	close(oldFile.release)
	nativeAwait(t, beginDone)
	if beginErr != nil {
		t.Fatal(beginErr)
	}
	_, _ = run.SealStage(t.Context(), second.Key, NativeDataTerminal{Outcome: "exit"})
	report, err := run.SealRun(t.Context(), "exit", 2)
	if err == nil || report.NativeDataComplete || report.FirstError != "outer_observer_queue_overflow" {
		t.Fatal("upstream loss was blocked or overwritten", report, err)
	}
}

func TestNativeDataVerifierFailureDoesNotEraseValidForensicJournal(t *testing.T) {
	failure := errors.New("strict TDR callback rejected synthetic body")
	root, s := nativeTestStage(t, NativeDataOptions{QueueDepth: 64, VerifyNative: func(context.Context, NativeDataStageReport, NativeDataStageInit, qbv.Recording) error { return failure }})
	nativeAppendRecording(t, s, nativeSyntheticRecording(), nil)
	report, err := s.SealStage(t.Context(), NativeDataTerminal{Outcome: "fixture"})
	if !errors.Is(err, failure) || !report.JournalComplete || report.NativeDataComplete || report.FirstError != "" || report.NativeVerificationError != failure.Error() {
		t.Fatal("native rejection was confused with journal loss", report, err)
	}
	if err = VerifyNativeDataStage(root, report); err != nil {
		t.Fatal("native rejection erased full forensic proof", err)
	}
}

func TestNativeDataSourceClosureCannotBeInferredFromReceivedCount(t *testing.T) {
	calls := 0
	_, s := nativeTestStage(t, NativeDataOptions{QueueDepth: 64, VerifyNative: func(context.Context, NativeDataStageReport, NativeDataStageInit, qbv.Recording) error {
		calls++
		return nil
	}})
	nativeAppendRecording(t, s, nativeSyntheticRecording(), func(c *NativeDataCapture) {
		if c.Kind == "end" {
			c.SourceEndWitness = nil
			c.ApplyEndWitness = nil
		}
	})
	report, err := s.SealStage(t.Context(), NativeDataTerminal{Outcome: "synthetic"})
	if !errors.Is(err, ErrNativeDataIncomplete) || !report.JournalComplete || report.NativeDataComplete || calls != 0 || !strings.Contains(strings.Join(report.Missing, ","), "native_source_end_unverified") {
		t.Fatal("received1..N/complete=true replaced independent closure", report, err)
	}
}

func TestNativeDataArchiveRetryAndRepeatedActualConsumptionHaveDifferentIdentity(t *testing.T) {
	// Synthetic witnesses exercise identity logic only, never native acceptance.
	for _, mode := range []string{"archive_retry", "same_source_two_applies", "different_sources_same_bytes"} {
		t.Run(mode, func(t *testing.T) {
			want := nativeSyntheticRecording()
			if mode != "archive_retry" {
				want.Events = append(want.Events, want.Events[0])
			}
			_, s := nativeTestStage(t, NativeDataOptions{QueueDepth: 64, VerifyNative: func(_ context.Context, _ NativeDataStageReport, _ NativeDataStageInit, got qbv.Recording) error {
				if !reflect.DeepEqual(want, got) {
					return errors.New("source/apply identity changed native event count")
				}
				return nil
			}})
			var first NativeDataCapture
			nativeAppendRecording(t, s, nativeSyntheticRecording(), func(c *NativeDataCapture) {
				if c.Kind == "event" && first.Kind == "" {
					first = *c
				}
				if c.Kind == "end" {
					extra := first
					if mode != "archive_retry" {
						extra.Index = c.Index
						extra.ApplyID = "synthetic-apply-3"
						extra.ApplySequence = 3
						if mode == "different_sources_same_bytes" {
							extra.CaptureID = "different-capture-id-same-body"
						}
						c.Index++
						c.ObservedRecords++
					}
					if err := s.AppendNativeCapture(extra); err != nil {
						t.Fatal(err)
					}
				}
			})
			report, err := s.SealStage(t.Context(), NativeDataTerminal{Outcome: "synthetic"})
			if err != nil || !report.NativeDataComplete || report.NativeRecords != 8 {
				t.Fatal("archive dedup merged actual consumption or duplicated a retry", report, err)
			}
		})
	}
}

func TestNativeDataWriteFailurePersistsEveryPreviouslyAcceptedRecordInTail(t *testing.T) {
	failure := errors.New("main writer failed after accepting queued wire")
	options, actual := nativeFaultOptions(t, func(f *nativeFaultFile) {
		f.blockAt = 2
		f.failAt = 2
		f.writeError = failure
		f.entered = make(chan struct{})
		f.release = make(chan struct{})
	})
	root, stage := nativeTestStage(t, options)
	f := *actual
	nativeAwait(t, f.entered)
	if err := stage.AppendAcceptedWire(nativeTestWire(1)); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	var report NativeDataStageReport
	var err error
	go func() {
		report, err = stage.SealStage(t.Context(), NativeDataTerminal{Outcome: "io_failure"})
		close(done)
	}()
	close(f.release)
	nativeAwait(t, done)
	if !errors.Is(err, failure) || report.NativeDataComplete || report.JournalComplete {
		t.Fatal(report, err)
	}
	tail := filepath.Join(root, "native-data", nativeTestRunID, nativeDataStageName(stage.init.Key)+".tail.ndj")
	recovered, readErr := ReadNativeDataJournal(tail)
	if readErr != nil || len(recovered.Records) != 3 || recovered.Records[1].Lane != "accepted-wire" || recovered.Records[2].Lane != "stage-end" {
		t.Fatal("already accepted tail disappeared after first I/O error", len(recovered.Records), readErr)
	}
}

func TestNativeDataTailWriteFailureRetainsOwnedPendingRecords(t *testing.T) {
	failure := errors.New("main writer failure")
	options, actual := nativeFaultOptions(t, func(f *nativeFaultFile) {
		f.blockAt = 2
		f.failAt = 2
		f.writeError = failure
		f.entered = make(chan struct{})
		f.release = make(chan struct{})
	})
	root, stage := nativeTestStage(t, options)
	f := *actual
	nativeAwait(t, f.entered)
	if err := stage.AppendAcceptedWire(nativeTestWire(1)); err != nil {
		t.Fatal(err)
	}
	blocked := filepath.Join(root, "native-data", nativeTestRunID, nativeDataStageName(stage.init.Key)+".tail.ndj.part")
	if err := os.WriteFile(blocked, []byte("reserved by tail fault fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	var report NativeDataStageReport
	var sealErr error
	go func() {
		report, sealErr = stage.SealStage(t.Context(), NativeDataTerminal{Outcome: "io_failure"})
		close(done)
	}()
	close(f.release)
	nativeAwait(t, done)
	if !errors.Is(sealErr, failure) || report.PendingRecords != 3 || report.PendingBytes == 0 || report.TailFile != "" || report.NativeDataComplete {
		t.Fatal("unwritten accepted records erased", report, sealErr)
	}
	pending, err := stage.UnpersistedRecords()
	if err != nil || len(pending) != 3 || pending[1].Lane != "accepted-wire" {
		t.Fatal(pending, err)
	}
	pending[1].Value[0] ^= 1
	again, err := stage.UnpersistedRecords()
	if err != nil || bytes.Equal(again[1].Value, pending[1].Value) {
		t.Fatal("recovery caller mutated owned pending bytes", err)
	}
	if data, _ := os.ReadFile(blocked); string(data) != "reserved by tail fault fixture" {
		t.Fatal("failed tail path clobbered")
	}
}

func TestNativeDataShortWriteAfterPrefixHasHashBoundGlobalOrdinalTail(t *testing.T) {
	options, actual := nativeFaultOptions(t, func(f *nativeFaultFile) {
		f.blockAt = 3
		f.failAt = 3
		f.short = true
		f.entered = make(chan struct{})
		f.release = make(chan struct{})
	})
	root, stage := nativeTestStage(t, options)
	f := *actual
	if err := stage.Flush(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := stage.AppendAcceptedWire(nativeTestWire(1)); err != nil {
		t.Fatal(err)
	}
	nativeAwait(t, f.entered)
	if err := stage.AppendAcceptedWire(nativeTestWire(2)); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	var report NativeDataStageReport
	var sealErr error
	go func() {
		report, sealErr = stage.SealStage(t.Context(), NativeDataTerminal{Outcome: "short_write"})
		close(done)
	}()
	close(f.release)
	nativeAwait(t, done)
	if !errors.Is(sealErr, io.ErrShortWrite) || report.WrittenRecords != 1 || report.TailFirstOrdinal != 2 || report.TailRecords != 3 || report.TailWireRecords != 2 || report.PendingRecords != 0 || report.NativeDataComplete {
		t.Fatal("accepted tail lost or renamed to success", report, sealErr)
	}
	recovered, err := ReadNativeDataTail(root, report)
	if err != nil || len(recovered.Records) != 3 || recovered.Records[0].Ordinal != 2 || recovered.Records[2].Ordinal != 4 {
		t.Fatal(recovered, err)
	}
	if err = VerifyNativeDataStageEvidence(root, report); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "native-data", report.RunID, report.TailFile)
	data, _ := os.ReadFile(path)
	data[len(data)-1] ^= 1
	if err = os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err = VerifyNativeDataStageEvidence(root, report); err == nil {
		t.Fatal("changed tail remained trusted")
	}
}

func TestNativeDataInitializationWriteFailureKeepsObservedGameBegin(t *testing.T) {
	failure := errors.New("magic write failure")
	options, _ := nativeFaultOptions(t, func(f *nativeFaultFile) { f.failAt = 1; f.writeError = failure })
	root := t.TempDir()
	init := nativeTestInit()
	stage, err := NewNativeDataStage(root, nativeTestRunID, init, options)
	if stage == nil || !errors.Is(err, failure) {
		t.Fatal(stage, err)
	}
	tail := filepath.Join(root, "native-data", nativeTestRunID, nativeDataStageName(init.Key)+".tail.ndj")
	read, err := ReadNativeDataJournal(tail)
	if err != nil || len(read.Records) != 2 || read.Records[0].Lane != "stage-init" {
		t.Fatal("observed init vanished with header failure", read, err)
	}
	var got NativeDataStageInit
	if err = json.Unmarshal(read.Records[0].Value, &got); err != nil || !bytes.Equal(got.GameBeginWire, init.GameBeginWire) {
		t.Fatal(got, err)
	}
}

func TestNativeDataAllNewWitnessAndCombatBytesAreOwned(t *testing.T) {
	options, actual := nativeFaultOptions(t, func(f *nativeFaultFile) {
		f.blockAt = 2
		f.entered = make(chan struct{})
		f.release = make(chan struct{})
	})
	options.QueueDepth = 64
	root := t.TempDir()
	init := nativeTestInit()
	init.SourceInventoryWitness = []byte("inventory")
	init.ServerCombat = []game.AdventureCombatSelection{{UIN: 10001, PlayerID: 1, SelectedHP: 500}}
	stage, err := NewNativeDataStage(root, nativeTestRunID, init, options)
	if err != nil {
		t.Fatal(err)
	}
	f := *actual
	nativeAwait(t, f.entered)
	value := NativeDataCapture{Kind: "source-evidence", CaptureSessionID: "view-session", PerspectiveID: init.PerspectiveID, UIN: 10001, PlayerID: 1, Index: 1, Body: []byte("body"), ApplyWitness: []byte("apply"), SourceEnvelope: []byte("envelope"), SourceEndWitness: []byte("source-end"), ApplyEndWitness: []byte("apply-end")}
	if err = stage.AppendNativeCapture(value); err != nil {
		t.Fatal(err)
	}
	init.SourceInventoryWitness[0] = 0
	init.ServerCombat[0].SelectedHP = 0
	init.InitialExtensions[0].Wire[0] = 0
	for _, b := range [][]byte{value.Body, value.ApplyWitness, value.SourceEnvelope, value.SourceEndWitness, value.ApplyEndWitness} {
		b[0] = 0
	}
	close(f.release)
	report, err := stage.SealStage(t.Context(), NativeDataTerminal{Outcome: "forensic_fixture"})
	if !errors.Is(err, ErrNativeDataIncomplete) || !report.JournalComplete {
		t.Fatal(report, err)
	}
	read := nativeTestRead(t, root, report)
	var gotInit NativeDataStageInit
	var got NativeDataCapture
	if err = json.Unmarshal(read.Records[0].Value, &gotInit); err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(read.Records[1].Value, &got); err != nil {
		t.Fatal(err)
	}
	if string(gotInit.SourceInventoryWitness) != "inventory" || gotInit.ServerCombat[0].SelectedHP != 500 || gotInit.InitialExtensions[0].Wire[0] != 58 {
		t.Fatal("shared init witness/selected HP modified queued data")
	}
	if string(got.Body) != "body" || string(got.ApplyWitness) != "apply" || string(got.SourceEnvelope) != "envelope" || string(got.SourceEndWitness) != "source-end" || string(got.ApplyEndWitness) != "apply-end" {
		t.Fatal("caller modified queued witness bytes", got)
	}
}
