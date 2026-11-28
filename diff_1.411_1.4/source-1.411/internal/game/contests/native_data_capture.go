package contests

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"strings"

	"qqtang/internal/game/qbv"
)

func nativeDataHex(value string, lengths ...int) bool {
	for _, length := range lengths {
		if len(value) == length {
			_, err := hex.DecodeString(value)
			return err == nil
		}
	}
	return false
}

// This builder preserves native data and does only structural/binding checks.
// An independent native verifier is still mandatory before coverage is true.
func nativeDataRecording(init NativeDataStageInit, records []NativeDataRecord) (qbv.Recording, []string) {
	recording := qbv.Recording{Version: qbv.FormatVersion}
	var missing []string
	seen := map[string]bool{}
	mark := func(reason string) {
		if !seen[reason] {
			seen[reason] = true
			missing = append(missing, reason)
		}
	}
	if len(init.GameBeginWire) == 0 {
		mark("sent_game_begin_missing")
	}
	if init.PerspectiveID == "" {
		mark("native_perspective_unbound")
	}
	if len(init.SourceInventoryWitness) == 0 {
		mark("native_source_inventory_unverified")
	}
	if !init.InitialExtensionsCaptured {
		mark("sent_initial_extensions_unobserved")
	}
	if !nativeDataHex(init.SourceRevision, 40, 64) {
		mark("source_revision_unpinned")
	}
	if len(init.Resources) == 0 {
		mark("resources_unpinned")
	}
	resourceNames := map[string]bool{}
	for _, pin := range init.Resources {
		if strings.TrimSpace(pin.Name) == "" || resourceNames[pin.Name] || !nativeDataHex(pin.SHA256, 64) {
			mark("resource_pin_invalid")
		}
		resourceNames[pin.Name] = true
	}
	players := map[uint16]uint32{}
	for _, player := range init.Roster {
		if player.PlayerID == 0 || player.UIN == 0 || players[player.PlayerID] != 0 {
			mark("roster_invalid")
		}
		players[player.PlayerID] = player.UIN
	}
	if len(players) == 0 || len(players) > qbv.MaxPlayers {
		mark("roster_invalid")
	}
	var headers, ends, count uint64
	var captureSessionID string
	streamRecords := map[uint64][32]byte{}
	sourceEvents := map[string][32]byte{}
	type applyFact struct {
		captureID   string
		digest      [32]byte
		ordinal     uint64
		sequence    uint64
		hasSequence bool
	}
	applyFacts := map[string]applyFact{}
	var applyCount uint64
	ended := false
	for _, record := range records {
		if record.Lane == "accepted-wire" {
			var wire NativeDataAcceptedWire
			if json.Unmarshal(record.Value, &wire) != nil || len(wire.Wire) == 0 || wire.WireBoundary == "" || wire.Transport == "" || wire.ArrivalOrdinal == 0 || wire.UIN == 0 || players[wire.PlayerID] != wire.UIN {
				mark("accepted_wire_origin_or_boundary_unknown")
			}
		}
		if record.Lane != "native-capture" {
			continue
		}
		var capture NativeDataCapture
		if json.Unmarshal(record.Value, &capture) != nil {
			mark("native_record_invalid")
			continue
		}
		digest := sha256.Sum256(record.Value)
		if previous, ok := streamRecords[capture.Index]; ok && capture.Index != 0 {
			if previous != digest {
				mark("native_envelope_identity_conflict")
			}
			continue // retain both receipts on disk; exact retry is not another apply
		}
		streamRecords[capture.Index] = digest
		count++
		if capture.Index != count {
			mark("native_capture_counter_gap")
		}
		if capture.CaptureSessionID == "" {
			mark("native_capture_identity_missing")
		} else if captureSessionID == "" {
			captureSessionID = capture.CaptureSessionID
		} else if captureSessionID != capture.CaptureSessionID {
			mark("native_capture_identity_changed")
		}
		if capture.PerspectiveID == "" || capture.PerspectiveID != init.PerspectiveID {
			mark("native_perspective_unbound")
		}
		if capture.UIN == 0 || players[capture.PlayerID] != capture.UIN {
			mark("native_capture_roster_mismatch")
		}
		if ended {
			mark("native_capture_after_end")
		}
		switch capture.Kind {
		case "header":
			headers++
			if count != 1 {
				mark("native_initialization_order_invalid")
			}
			if len(capture.Body) != 16 {
				mark("native_header_missing_or_invalid")
				continue
			}
			recording.Header = qbv.HeaderWords{Opaque0: binary.LittleEndian.Uint32(capture.Body[:4]), LocalUIN: binary.LittleEndian.Uint32(capture.Body[4:8]), Opaque2: binary.LittleEndian.Uint32(capture.Body[8:12]), PlayerCount: binary.LittleEndian.Uint32(capture.Body[12:16])}
		case "bootstrap":
			if headers != 1 || len(recording.Events) != 0 {
				mark("native_initialization_order_invalid")
			}
			recording.Bootstrap = append(recording.Bootstrap, qbv.BootstrapRecord{Schema: capture.Schema, Data: append([]byte(nil), capture.Body...)})
		case "event":
			if headers != 1 || len(recording.Bootstrap) != len(init.Roster)+2 {
				mark("native_initialization_order_invalid")
			}
			if capture.Schema > 0xffff {
				mark("native_event_schema_out_of_range")
				continue
			}
			logical, _ := json.Marshal(struct {
				Schema, Time uint32
				Body         []byte
				Opaque       [3]uint32
			}{capture.Schema, capture.TimeMS, capture.Body, [3]uint32{capture.Sequence, capture.GameTime, capture.Flag}})
			logicalDigest := sha256.Sum256(logical)
			if capture.CaptureID == "" {
				mark("native_source_event_identity_missing")
			} else {
				if previous, ok := sourceEvents[capture.CaptureID]; ok && previous != logicalDigest {
					mark("native_source_event_content_conflict")
				}
				sourceEvents[capture.CaptureID] = logicalDigest
			}
			if capture.ApplyID == "" || len(capture.ApplyWitness) == 0 {
				mark("native_apply_witness_missing")
			}
			if capture.ApplyID != "" {
				fact := applyFact{captureID: capture.CaptureID, digest: logicalDigest,
					ordinal: applyCount + 1, sequence: capture.ApplySequence, hasSequence: capture.HasApplySequence}
				if previous, ok := applyFacts[capture.ApplyID]; ok {
					sameLogical := previous.captureID == fact.captureID && previous.digest == fact.digest
					if !sameLogical || (previous.hasSequence && fact.hasSequence && previous.sequence != fact.sequence) {
						mark("native_apply_identity_conflict")
					}
					// Bind retries to this apply's original ordinal, even after
					// other applies have advanced the consumer stream.
					if !fact.hasSequence || fact.sequence != previous.ordinal {
						mark("native_apply_order_unverified")
					}
					// Metadata can supplement an unknown sequence, but no prior
					// missing reason is cleared. Bind it for subsequent retries.
					if sameLogical && !previous.hasSequence && fact.hasSequence {
						previous.sequence, previous.hasSequence = fact.sequence, true
						applyFacts[capture.ApplyID] = previous
					}
					continue // a second receipt of one apply is not a second consumption
				}
				applyFacts[capture.ApplyID] = fact
			}
			applyCount++
			if !capture.HasApplySequence || capture.ApplySequence != applyCount {
				mark("native_apply_order_unverified")
			}
			recording.Events = append(recording.Events, qbv.Event{TimeMS: capture.TimeMS, Schema: uint16(capture.Schema), Data: append([]byte(nil), capture.Body...), Opaque: [3]uint32{capture.Sequence, capture.GameTime, capture.Flag}})
		case "source-evidence", "not-applied":
			if len(capture.SourceEnvelope) == 0 {
				mark("native_source_disposition_unverified")
			}
		case "end":
			ended = true
			ends++
			if !capture.CaptureClosed || capture.DroppedRecords != 0 || capture.ObservedRecords != count-1 {
				mark("native_capture_tail_or_loss_unverified")
			}
			if len(capture.SourceEndWitness) == 0 {
				mark("native_source_end_unverified")
			}
			if len(capture.ApplyEndWitness) == 0 {
				mark("native_apply_end_unverified")
			}
		default:
			mark("native_record_kind_unknown")
		}
	}
	if headers != 1 {
		mark("native_header_missing_or_invalid")
	}
	if recording.Header.PlayerCount != uint32(len(init.Roster)) {
		mark("native_header_roster_count_mismatch")
	}
	if ends != 1 {
		mark("native_capture_end_missing")
	}
	if qbv.ValidateNativeLimits(recording) != nil {
		mark("native_structural_limits")
	}
	return recording, missing
}
