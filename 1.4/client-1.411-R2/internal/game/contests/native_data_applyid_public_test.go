package contests_test

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"qqtang/internal/game/contests"
	"qqtang/internal/game/qbv"
)

// These are structural-gate tests through exported APIs. The verifier always
// rejects with a sentinel: synthetic witnesses must not claim native playback.
func TestM08ApplyIDReceiptsBindOriginalConsumerOrder(t *testing.T) {
	for _, tc := range []struct {
		name          string
		first         func(*contests.NativeDataCapture)
		receipts      []func(*contests.NativeDataCapture)
		exactEnvelope bool
		missing       []string
	}{
		{name: "exact_envelope_retry", exactEnvelope: true},
		{name: "new_envelope_same_apply_after_other_apply"},
		{name: "metadata_supplement_reaches_independent_verifier", receipts: []func(*contests.NativeDataCapture){func(c *contests.NativeDataCapture) {
			c.SourceEnvelope = []byte("additional synthetic source evidence")
			c.ApplyWitness = []byte("additional synthetic apply evidence")
		}}},
		{name: "conflicting_known_sequence", receipts: []func(*contests.NativeDataCapture){func(c *contests.NativeDataCapture) {
			c.ApplySequence = 2
		}}, missing: []string{"native_apply_identity_conflict", "native_apply_order_unverified"}},
		{name: "sequence_presence_lost", receipts: []func(*contests.NativeDataCapture){func(c *contests.NativeDataCapture) {
			c.HasApplySequence = false
		}}, missing: []string{"native_apply_order_unverified"}},
		{name: "previously_absent_sequence_can_be_supplemented_but_not_erase_gap", first: func(c *contests.NativeDataCapture) {
			c.HasApplySequence = false
			c.ApplySequence = 0
		}, receipts: []func(*contests.NativeDataCapture){func(c *contests.NativeDataCapture) {
			c.HasApplySequence = true
			c.ApplySequence = 1
		}}, missing: []string{"native_apply_order_unverified"}},
		{name: "supplemented_sequence_is_bound_for_later_receipts", first: func(c *contests.NativeDataCapture) {
			c.HasApplySequence = false
			c.ApplySequence = 0
		}, receipts: []func(*contests.NativeDataCapture){func(c *contests.NativeDataCapture) {
			c.HasApplySequence = true
			c.ApplySequence = 1
		}, func(c *contests.NativeDataCapture) {
			c.HasApplySequence = true
			c.ApplySequence = 2
		}}, missing: []string{"native_apply_identity_conflict", "native_apply_order_unverified"}},
		{name: "known_wrong_sequence_cannot_be_repaired_by_retry", first: func(c *contests.NativeDataCapture) {
			c.ApplySequence = 99
		}, receipts: []func(*contests.NativeDataCapture){func(c *contests.NativeDataCapture) {
			c.ApplySequence = 1
		}}, missing: []string{"native_apply_identity_conflict", "native_apply_order_unverified"}},
		{name: "different_source_identity_still_conflicts", receipts: []func(*contests.NativeDataCapture){func(c *contests.NativeDataCapture) {
			c.CaptureID = "different-source"
		}}, missing: []string{"native_apply_identity_conflict"}},
		{name: "different_logical_body_still_conflicts", receipts: []func(*contests.NativeDataCapture){func(c *contests.NativeDataCapture) {
			c.Body = []byte{0xfe, 0x80, 7}
		}}, missing: []string{"native_source_event_content_conflict", "native_apply_identity_conflict"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			const runID = "abcdef0123456789abcdef0123456789"
			const perspective = "m08-apply-order-synthetic-view"
			init := contests.NativeDataStageInit{
				Key: contests.NativeDataStageKey{GameID: 41, StageGameID: 42, Epoch: 1, RoomID: 3, MapID: 1601},
				SourceRevision: strings.Repeat("a", 40), Resources: []contests.NativeDataResource{{Name: "synthetic.map", SHA256: strings.Repeat("b", 64)}},
				Roster: []contests.NativeDataPlayer{{UIN: 10001, PlayerID: 1, RoleID: 7, TeamID: 1}},
				GameBeginWire: []byte{0xfa, 1, 0xff, 0x80}, InitialExtensionsCaptured: true,
				PerspectiveID: perspective, SourceInventoryWitness: []byte("synthetic source inventory"),
			}
			verifierSentinel := errors.New("synthetic callback only: native playback unverified")
			var verifierCalls int
			var callbackRecording qbv.Recording
			stage, err := contests.NewNativeDataStage(root, runID, init, contests.NativeDataOptions{
				QueueDepth: 64,
				VerifyNative: func(_ context.Context, _ contests.NativeDataStageReport, _ contests.NativeDataStageInit, recording qbv.Recording) error {
					verifierCalls++
					callbackRecording = recording
					return verifierSentinel
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _, _ = stage.CloseIncomplete(context.Background(), "test_cleanup") })
			want := qbv.Recording{
				Version: qbv.FormatVersion,
				Header:  qbv.HeaderWords{Opaque0: 0x12345678, LocalUIN: 10001, Opaque2: 0xffffffff, PlayerCount: 1},
				Bootstrap: []qbv.BootstrapRecord{
					{Schema: 0xfa1, Data: []byte{0xff, 0x80}},
					{Schema: 0xfbb, Data: []byte{77, 0, 93}},
					{Schema: 0x42a, Data: []byte{1, 2, 3}},
				},
				Events: []qbv.Event{
					{TimeMS: 8, Schema: 0xfa2, Data: []byte{0xff, 0x80, 7}, Opaque: [3]uint32{9, 1, 0xffffffff}},
					{TimeMS: 8, Schema: 0xfa2, Data: []byte{4}, Opaque: [3]uint32{0, 0xffffffff, 2}},
				},
			}
			bind := func(c contests.NativeDataCapture, index uint64) contests.NativeDataCapture {
				c.Index = index
				c.CaptureSessionID = "m08-apply-order-session"
				c.PerspectiveID = perspective
				c.UIN, c.PlayerID = 10001, 1
				return c
			}
			header := make([]byte, 16)
			for i, word := range []uint32{want.Header.Opaque0, want.Header.LocalUIN, want.Header.Opaque2, want.Header.PlayerCount} {
				binary.LittleEndian.PutUint32(header[i*4:], word)
			}
			captures := []contests.NativeDataCapture{bind(contests.NativeDataCapture{Kind: "header", Body: header}, 1)}
			for _, b := range want.Bootstrap {
				captures = append(captures, bind(contests.NativeDataCapture{Kind: "bootstrap", Schema: b.Schema, Body: b.Data}, uint64(len(captures)+1)))
			}
			for i, e := range want.Events {
				c := contests.NativeDataCapture{
					Kind: "event", CaptureID: []string{"source-a", "source-b"}[i], ApplyID: []string{"apply-a", "apply-b"}[i],
					HasApplySequence: true, ApplySequence: uint64(i + 1), ApplyWitness: []byte("synthetic apply witness"),
					Schema: uint32(e.Schema), TimeMS: e.TimeMS, Body: e.Data, Sequence: e.Opaque[0], GameTime: e.Opaque[1], Flag: e.Opaque[2],
				}
				captures = append(captures, bind(c, uint64(len(captures)+1)))
			}
			if tc.first != nil {
				tc.first(&captures[4])
			}
			lastUniqueIndex := uint64(len(captures))
			receipts := tc.receipts
			if len(receipts) == 0 {
				receipts = []func(*contests.NativeDataCapture){nil}
			}
			for _, edit := range receipts {
				duplicate := captures[4]
				if !tc.exactEnvelope {
					lastUniqueIndex++
					duplicate.Index = lastUniqueIndex
				}
				if edit != nil {
					edit(&duplicate)
				}
				captures = append(captures, duplicate)
			}
			captures = append(captures, bind(contests.NativeDataCapture{
				Kind: "end", ObservedRecords: lastUniqueIndex, CaptureClosed: true,
				SourceEndWitness: []byte("synthetic source end"), ApplyEndWitness: []byte("synthetic apply end"),
			}, lastUniqueIndex+1))
			for _, capture := range captures {
				if err = stage.AppendNativeCapture(capture); err != nil {
					t.Fatal(err)
				}
			}
			report, sealErr := stage.SealStage(ctx, contests.NativeDataTerminal{Outcome: "synthetic_fixture"})
			if !report.JournalComplete || report.NativeDataComplete || report.FirstError != "" || report.NativeRecords != uint64(len(captures)) {
				t.Fatalf("journal lost or synthetic witness certified native coverage: %+v err=%v", report, sealErr)
			}
			if report.WrittenRecords != uint64(len(captures)+2) || report.AcceptedRecords != report.WrittenRecords {
				t.Fatalf("duplicate receipt was erased from journal: %+v", report)
			}
			wantMissing := append([]string(nil), tc.missing...)
			if len(tc.missing) == 0 {
				wantMissing = append(wantMissing, "native_preflight_failed")
				if verifierCalls != 1 || !errors.Is(sealErr, verifierSentinel) || report.NativeVerificationError != verifierSentinel.Error() || !reflect.DeepEqual(callbackRecording, want) {
					t.Fatalf("valid retry duplicated/reordered applies or bypassed verifier: calls=%d recording=%+v report=%+v err=%v", verifierCalls, callbackRecording, report, sealErr)
				}
			} else if verifierCalls != 0 || !errors.Is(sealErr, contests.ErrNativeDataIncomplete) || report.NativeVerificationError != "" {
				t.Fatalf("ambiguous apply reached verifier: calls=%d report=%+v err=%v", verifierCalls, report, sealErr)
			}
			gotMissing := append([]string(nil), report.Missing...)
			sort.Strings(wantMissing)
			sort.Strings(gotMissing)
			if !reflect.DeepEqual(gotMissing, wantMissing) {
				t.Fatalf("missing reasons got=%v want=%v", gotMissing, wantMissing)
			}
			if err = contests.VerifyNativeDataStage(root, report); err != nil {
				t.Fatal("forensic journal was invalidated by native rejection", err)
			}
			read, err := contests.ReadNativeDataJournal(filepath.Join(root, "native-data", runID, report.DataFile))
			if err != nil {
				t.Fatal(err)
			}
			var persisted []contests.NativeDataCapture
			for _, record := range read.Records {
				if record.Lane == "native-capture" {
					var c contests.NativeDataCapture
					if err = json.Unmarshal(record.Value, &c); err != nil {
						t.Fatal(err)
					}
					persisted = append(persisted, c)
				}
			}
			if !reflect.DeepEqual(persisted, captures) {
				t.Fatal("receipt metadata changed or disappeared on disk")
			}
		})
	}
}
