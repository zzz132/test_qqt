package contests

import (
	"bufio"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash"
	"io"
	"os"
	"path/filepath"
)

const nativeDataMagic = "QQTNJ01\n"
const nativeDataReadLimit int64 = 256 * 1024 * 1024
const nativeDataRecordLimit = 4 * 1024 * 1024

type nativeDataHashReader struct {
	r io.Reader
	h hash.Hash
	n int64
}

func (r *nativeDataHashReader) Read(p []byte) (int, error) {
	n, err := r.r.Read(p)
	r.n += int64(n)
	_, _ = r.h.Write(p[:n])
	return n, err
}

func nativeDataDigest(previous [32]byte, data []byte) [32]byte {
	h := sha256.New()
	h.Write(previous[:])
	h.Write(data)
	var sum [32]byte
	copy(sum[:], h.Sum(nil))
	return sum
}

func nativeDataWrite(w io.Writer, data []byte) error {
	n, err := w.Write(data)
	if err == nil && n != len(data) {
		return io.ErrShortWrite
	}
	return err
}

func nativeDataWriteFrame(w io.Writer, body []byte, previous [32]byte) ([32]byte, error) {
	digest := nativeDataDigest(previous, body)
	frame := make([]byte, 4+len(body)+len(digest))
	binary.LittleEndian.PutUint32(frame[:4], uint32(len(body)))
	copy(frame[4:], body)
	copy(frame[4+len(body):], digest[:])
	return digest, nativeDataWrite(w, frame)
}

// ReadNativeDataJournal also returns the validated prefix on truncation or
// corruption. That prefix is forensic evidence, never a complete recording.
func ReadNativeDataJournal(path string) (result NativeDataReadResult, returnedError error) {
	return readNativeDataJournal(path, 1)
}

func readNativeDataJournal(path string, firstOrdinal uint64) (result NativeDataReadResult, returnedError error) {
	f, err := os.Open(path)
	if err != nil {
		return result, err
	}
	defer f.Close()
	stat, err := f.Stat()
	if err != nil || stat.Size() > nativeDataReadLimit {
		return result, fmt.Errorf("native journal file size invalid: %v", err)
	}
	tracked := &nativeDataHashReader{r: io.LimitReader(f, nativeDataReadLimit+1), h: sha256.New()}
	defer func() {
		// Buffered read-ahead has already been hashed. Drain only the remaining
		// raw reader on a malformed file, retaining its actual forensic hash.
		if returnedError != nil {
			_, _ = io.Copy(io.Discard, tracked)
		}
		result.Bytes = tracked.n
		result.SHA256 = hex.EncodeToString(tracked.h.Sum(nil))
	}()
	r := bufio.NewReader(tracked)
	magic := make([]byte, len(nativeDataMagic))
	if _, err = io.ReadFull(r, magic); err != nil || string(magic) != nativeDataMagic {
		return result, fmt.Errorf("native journal magic invalid: %v", err)
	}
	var previous [32]byte
	for {
		var length [4]byte
		n, readErr := io.ReadFull(r, length[:])
		if readErr == io.EOF && n == 0 {
			if tracked.n != stat.Size() || tracked.n > nativeDataReadLimit {
				return result, fmt.Errorf("native journal changed while reading")
			}
			return result, nil
		}
		if readErr != nil {
			return result, fmt.Errorf("native journal record length: %w", readErr)
		}
		size := binary.LittleEndian.Uint32(length[:])
		if size == 0 || size > nativeDataRecordLimit {
			return result, fmt.Errorf("native journal record size %d invalid", size)
		}
		body := make([]byte, int(size))
		var digest [32]byte
		if _, err = io.ReadFull(r, body); err != nil {
			return result, fmt.Errorf("native journal record body: %w", err)
		}
		if _, err = io.ReadFull(r, digest[:]); err != nil {
			return result, fmt.Errorf("native journal record digest: %w", err)
		}
		if nativeDataDigest(previous, body) != digest {
			return result, fmt.Errorf("native journal record hash mismatch")
		}
		var record NativeDataRecord
		if err = json.Unmarshal(body, &record); err != nil || record.Ordinal != uint64(len(result.Records))+firstOrdinal || len(result.Records) >= 500000 {
			return result, fmt.Errorf("native journal ordinal or record invalid: %v", err)
		}
		result.Records = append(result.Records, record)
		previous = digest
		result.LastRecordSHA256 = hex.EncodeToString(digest[:])
	}
}

func ReadNativeDataTail(root string, report NativeDataStageReport) (NativeDataReadResult, error) {
	if !ValidID(report.RunID) || report.TailFile != nativeDataStageName(report.Key)+".tail.ndj" || report.TailFirstOrdinal == 0 {
		return NativeDataReadResult{}, ErrNativeDataConflict
	}
	read, err := readNativeDataJournal(filepath.Join(root, "native-data", report.RunID, report.TailFile), report.TailFirstOrdinal)
	if err != nil {
		return read, err
	}
	if read.SHA256 != report.TailSHA256 || read.Bytes != report.TailBytes || uint64(len(read.Records)) != report.TailRecords {
		return read, fmt.Errorf("native accepted tail metadata mismatch")
	}
	var wires, native uint64
	for _, record := range read.Records {
		if record.Lane == "accepted-wire" {
			wires++
		}
		if record.Lane == "native-capture" {
			native++
		}
	}
	if wires != report.TailWireRecords || native != report.TailNativeRecords {
		return read, fmt.Errorf("native accepted tail lane count mismatch")
	}
	return read, nil
}

func nativeDataAtomicJSON(path string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if len(data) > 2*1024*1024 {
		return ErrNativeDataCapacity
	}
	f, err := os.OpenFile(path+".tmp", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	writeErr := nativeDataWrite(f, data)
	if writeErr == nil {
		writeErr = f.Sync()
	}
	closeErr := f.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	return nativeDataPublishNoReplace(path+".tmp", path)
}

// Link publishes a fully closed, synced same-directory file atomically without
// replacing an existing name. Keep the owned partial as a recovery alias; never
// remove an old destination or a new failed attempt to make publication work.
// Filesystems without hard links fail closed rather than falling back to Rename.
func nativeDataPublishNoReplace(partial, final string) error {
	if err := os.Link(partial, final); err != nil {
		if os.IsExist(err) {
			return fmt.Errorf("%w: %s", ErrNativeDataConflict, final)
		}
		return err
	}
	return nil
}

func nativeDataStageName(key NativeDataStageKey) string {
	return fmt.Sprintf("stage-%d-%d", key.Epoch, key.StageGameID)
}

// VerifyNativeDataStage binds metadata to the actual file and validates every
// record, including the terminal tail. It does not promote native coverage.
func VerifyNativeDataStage(root string, report NativeDataStageReport) error {
	if err := VerifyNativeDataStageEvidence(root, report); err != nil {
		return err
	}
	if !report.JournalComplete {
		return ErrNativeDataIncomplete
	}
	return nil
}

// Incomplete evidence is also hash-bound. A known partial file may have a
// validated prefix and parse error; neither missing bytes nor changed bytes
// can be silently accepted as the previously saved evidence.
func VerifyNativeDataStageEvidence(root string, report NativeDataStageReport) error {
	name := nativeDataStageName(report.Key) + ".ndj"
	if !ValidID(report.RunID) || report.Format != NativeDataFormat || (report.DataFile != name && report.DataFile != name+".part") {
		return fmt.Errorf("native journal report identity invalid")
	}
	path := filepath.Join(root, "native-data", report.RunID, report.DataFile)
	read, err := ReadNativeDataJournal(path)
	if err != nil && report.JournalComplete {
		return err
	}
	if report.DataSHA256 == "" || read.Bytes != report.DataBytes || read.SHA256 != report.DataSHA256 || read.LastRecordSHA256 != report.LastRecordSHA256 || uint64(len(read.Records)) != report.WrittenRecords {
		return fmt.Errorf("native journal report/file mismatch")
	}
	var accepted, native uint64
	for _, record := range read.Records {
		if record.Lane == "accepted-wire" {
			accepted++
		}
		if record.Lane == "native-capture" {
			native++
		}
	}
	if accepted != report.AcceptedWireRecords || native != report.NativeRecords {
		return fmt.Errorf("native journal lane counts mismatch")
	}
	if !report.JournalComplete {
		if report.NativeDataComplete || report.FirstError == "" || report.WrittenRecords > report.AcceptedRecords {
			return ErrNativeDataConflict
		}
		if report.TailFile != "" {
			if _, err := ReadNativeDataTail(root, report); err != nil {
				return err
			}
		}
		return nil
	}
	if report.AcceptedRecords != report.WrittenRecords || report.RejectedRecords != 0 {
		return ErrNativeDataConflict
	}
	if report.TailFile != "" || report.PendingRecords != 0 || report.TailRecords != 0 {
		return ErrNativeDataConflict
	}
	if len(read.Records) < 2 || read.Records[0].Lane != "stage-init" || read.Records[len(read.Records)-1].Lane != "stage-end" {
		return fmt.Errorf("native journal initialization or terminal tail missing")
	}
	var init NativeDataStageInit
	if err = json.Unmarshal(read.Records[0].Value, &init); err != nil || init.Key != report.Key {
		return fmt.Errorf("native journal stage binding mismatch: %v", err)
	}
	var terminal NativeDataTerminal
	if err = json.Unmarshal(read.Records[len(read.Records)-1].Value, &terminal); err != nil || terminal.Outcome != report.Outcome {
		return fmt.Errorf("native journal terminal binding mismatch")
	}
	return nil
}

// ReadNativeDataRun verifies the immutable run manifest against its actual
// stage files. Partial/broken stages remain explicit forensic metadata.
func ReadNativeDataRun(root, id string) (NativeDataRunReport, error) {
	var report NativeDataRunReport
	if !ValidID(id) {
		return report, ErrNativeDataConflict
	}
	// A seal attempt invalidated by a concurrent loss signal is forensic only.
	// Even a failed/partial invalidation must never expose the older positive
	// snapshot as a valid immutable run. Registration requires a new artifact.
	dir := filepath.Join(root, "native-data", id)
	if err := nativeDataRunPublicationError(dir); err != nil {
		return report, err
	}
	f, err := os.Open(filepath.Join(dir, "run.seal.json"))
	if err != nil {
		return report, err
	}
	data, readErr := io.ReadAll(io.LimitReader(f, 2*1024*1024+1))
	closeErr := f.Close()
	if readErr != nil {
		return report, readErr
	}
	if closeErr != nil {
		return report, closeErr
	}
	if len(data) > 2*1024*1024 {
		return report, fmt.Errorf("native run manifest too large")
	}
	if err = json.Unmarshal(data, &report); err != nil {
		return report, err
	}
	if report.RunID != id || report.Format != NativeDataFormat || len(report.Stages) > 4096 {
		return report, ErrNativeDataConflict
	}
	complete := len(report.Stages) > 0 && report.ExpectedStages == uint32(len(report.Stages)) && report.FirstError == "" && len(report.Missing) == 0
	var previous NativeDataStageKey
	for i, stage := range report.Stages {
		if stage.RunID != id || stage.Key.GameID == 0 || stage.Key.StageGameID == 0 || stage.Key.Epoch == 0 || stage.Key.RoomID == 0 || stage.Key.MapID == 0 {
			return report, ErrNativeDataConflict
		}
		if i > 0 && (stage.Key.Epoch <= previous.Epoch || stage.Key.GameID != previous.GameID || stage.Key.RoomID != previous.RoomID) {
			return report, ErrNativeDataConflict
		}
		previous = stage.Key
		if err = VerifyNativeDataStageEvidence(root, stage); err != nil {
			return report, err
		}
		if stage.NativeDataComplete && (!stage.JournalComplete || stage.State != "sealed" || stage.FirstError != "" || stage.NativeVerificationError != "" || len(stage.Missing) > 0) {
			return report, ErrNativeDataConflict
		}
		complete = complete && stage.NativeDataComplete
	}
	if report.NativeDataComplete != complete {
		return report, fmt.Errorf("native run completeness disagrees with stages")
	}
	if err := nativeDataRunPublicationError(dir); err != nil {
		return report, err
	}
	digest := sha256.Sum256(data)
	report.ManifestSHA256 = hex.EncodeToString(digest[:])
	return report, nil
}

func nativeDataRunPublicationError(dir string) error {
	for _, name := range []string{
		"run.seal.invalid.json", "run.seal.invalid.json.tmp",
		"run.seal.invalid.details.json", "run.seal.invalid.details.json.tmp",
	} {
		if _, err := os.Lstat(filepath.Join(dir, name)); err == nil {
			return fmt.Errorf("%w: native run publication invalidated", ErrNativeDataIncomplete)
		} else if !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}
