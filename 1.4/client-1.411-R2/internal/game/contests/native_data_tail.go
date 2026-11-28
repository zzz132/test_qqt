package contests

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// A broken main stream cannot safely append more framed records after a
// partial write. Persist its owned, already accepted records in a separate
// hash-bound tail, keeping original global ordinals and the sticky failure.
// This is forensic recovery, never an upgrade to a complete native capture.
func (s *NativeDataStage) persistAcceptedTail(report *NativeDataStageReport) {
	report.PendingRecords = uint64(len(s.pending))
	for _, body := range s.pending {
		report.PendingBytes += int64(len(body))
	}
	if len(s.pending) == 0 {
		return
	}
	var first NativeDataRecord
	if err := json.Unmarshal(s.pending[0], &first); err != nil {
		s.fail(err)
		return
	}
	name := nativeDataStageName(s.init.Key) + ".tail.ndj"
	partial := filepath.Join(s.dir, name+".part")
	f, err := os.OpenFile(partial, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		s.fail(fmt.Errorf("preserve accepted tail: %w", err))
		report.Missing = append(report.Missing, "accepted_tail_not_durable")
		return
	}
	writeErr := nativeDataWrite(f, []byte(nativeDataMagic))
	var previous [32]byte
	for _, body := range s.pending {
		if writeErr != nil {
			break
		}
		previous, writeErr = nativeDataWriteFrame(f, body, previous)
	}
	if writeErr == nil {
		writeErr = f.Sync()
	}
	closeErr := f.Close()
	if writeErr != nil {
		s.fail(fmt.Errorf("preserve accepted tail: %w", writeErr))
	}
	if closeErr != nil {
		s.fail(fmt.Errorf("close accepted tail: %w", closeErr))
	}
	if writeErr != nil || closeErr != nil {
		report.Missing = append(report.Missing, "accepted_tail_not_durable")
		return
	}
	read, err := readNativeDataJournal(partial, first.Ordinal)
	if err != nil || len(read.Records) != len(s.pending) {
		s.fail(fmt.Errorf("verify accepted tail: %v", err))
		report.Missing = append(report.Missing, "accepted_tail_not_durable")
		return
	}
	if err = nativeDataPublishNoReplace(partial, filepath.Join(s.dir, name)); err != nil {
		s.fail(err)
		report.Missing = append(report.Missing, "accepted_tail_not_durable")
		return
	}
	report.TailFile = name
	report.TailSHA256 = read.SHA256
	report.TailBytes = read.Bytes
	report.TailRecords = uint64(len(read.Records))
	report.TailFirstOrdinal = first.Ordinal
	for _, record := range read.Records {
		if record.Lane == "accepted-wire" {
			report.TailWireRecords++
		}
		if record.Lane == "native-capture" {
			report.TailNativeRecords++
		}
	}
	// No accepted data leaves memory until Sync, Close, full parse/hash check,
	// and atomic publication of the independent tail have all succeeded.
	s.pending = nil
	report.PendingRecords = 0
	report.PendingBytes = 0
}

// UnpersistedRecords exposes an owned recovery snapshot only after sealing
// has finished. A failed tail write does not erase these accepted records.
// A caller may create a new auditable recovery artifact; it cannot upgrade or
// overwrite this immutable failed stage.
func (s *NativeDataStage) UnpersistedRecords() ([]NativeDataRecord, error) {
	select {
	case <-s.sealDone:
	default:
		return nil, ErrNativeDataIncomplete
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var result []NativeDataRecord
	for _, raw := range s.pending {
		var record NativeDataRecord
		if err := json.Unmarshal(raw, &record); err != nil {
			return nil, err
		}
		result = append(result, record)
	}
	return result, nil
}
