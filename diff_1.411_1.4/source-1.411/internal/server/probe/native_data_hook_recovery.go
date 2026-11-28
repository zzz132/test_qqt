package probe

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"

	"qqtang/internal/game/contests"
)

// Reserved inside the same 8MiB owned budget for background metadata streaming.
// A record's capped strings encode to less than 1MiB after raw blobs are split
// out; no whole-queue or whole-payload clone is needed for forensic export.
const nativeHookRecoveryScratchBytes = 3 * 1024 * 1024
const nativeHookRecoveryMetadataBytes = 1024 * 1024
const nativeHookRecoveryMagic = "QQTHR01\n"
const nativeHookRecoveryEnd = "QQTHREND"

var ErrNativeHookRecoveryPending = errors.New("native server witness owns unpersisted recovery; not restart durable")

// A forensic export records the server-accepted requests that a downstream
// recorder did not durably accept. This format is NOT a playable native stream,
// a verifier receipt, a source-coverage claim, or permission to publish a score.
// Wire format (big endian, no padding): magic[8], count:u32, then per request
// metadata_length:u32, metadata JSON, blob_count:u16, (length:u32, raw bytes)*,
// ending with QQTHREND[8]. 0xffffffff is nil; 0 is a non-nil empty blob.
// Metadata keeps all scalar fields. Raw fields are nil in that JSON and occur
// in a fixed order: Init.GameBegin, Init.SourceInventory, each Init.Extension,
// Wire.Wire, Capture.Body/Apply/Source/SourceEnd/ApplyEnd. Kind picks the lane;
// the remaining zero-value lanes are preserved, never fabricated from an event.
type nativeHookRecoveryMetadata struct {
	Ordinal  uint64
	Kind     byte
	Key      contests.NativeDataStageKey
	Init     contests.NativeDataStageInit
	Wire     contests.NativeDataAcceptedWire
	Capture  contests.NativeDataCapture
	Terminal contests.NativeDataTerminal
}

type nativeHookRecoveryReceipt struct {
	Records uint64
	Bytes   int64
	SHA256  string
}

type nativeHookRecoveryWriter struct {
	ctx   context.Context
	out   io.Writer
	bytes int64
}

func (w *nativeHookRecoveryWriter) write(raw []byte) error {
	if err := w.ctx.Err(); err != nil {
		return err
	}
	n, err := w.out.Write(raw)
	w.bytes += int64(n)
	if err == nil && n != len(raw) {
		return io.ErrShortWrite
	}
	return err
}

// WriteRecovery streams immutable, owned request bytes only after the worker
// stopped. At most one exporter may use the counted 3MiB metadata scratch at a
// time. No whole-queue/payload clone, per-event I/O, or room/run lock is involved.
// It NEVER releases ownership, even if the caller reports a hash or success.
func (q *nativeDataHookQueue) WriteRecovery(ctx context.Context, out io.Writer) (nativeHookRecoveryReceipt, error) {
	select {
	case <-q.done:
	default:
		return nativeHookRecoveryReceipt{}, contests.ErrNativeDataIncomplete
	}
	if out == nil {
		return nativeHookRecoveryReceipt{}, contests.ErrNativeDataConflict
	}
	q.mu.Lock()
	if q.recoveryExporting {
		q.mu.Unlock()
		return nativeHookRecoveryReceipt{}, contests.ErrNativeDataConflict
	}
	q.recoveryExporting = true
	requests := q.recovery // immutable until this exporter ends; no payload clone
	q.mu.Unlock()
	defer func() { q.mu.Lock(); q.recoveryExporting = false; q.mu.Unlock() }()
	hash := sha256.New()
	w := &nativeHookRecoveryWriter{ctx: ctx, out: io.MultiWriter(out, hash)}
	var number [4]byte
	binary.BigEndian.PutUint32(number[:], uint32(len(requests)))
	if err := w.write([]byte(nativeHookRecoveryMagic)); err != nil {
		return nativeHookRecoveryReceipt{}, err
	}
	if err := w.write(number[:]); err != nil {
		return nativeHookRecoveryReceipt{}, err
	}
	for _, request := range requests {
		meta := nativeHookRecoveryMetadata{Ordinal: request.ordinal, Kind: request.kind, Key: request.key,
			Init: request.init, Wire: request.wire, Capture: request.capture, Terminal: request.terminal}
		// Fixed arrays are stack metadata; their slice headers reference owned
		// blobs, while the JSON encoder sees nil instead of base64 expansion.
		var extensions [32]contests.NativeDataExtension
		var blobs [40][]byte
		n := 0
		add := func(blob []byte) { blobs[n] = blob; n++ }
		add(meta.Init.GameBeginWire)
		meta.Init.GameBeginWire = nil
		add(meta.Init.SourceInventoryWitness)
		meta.Init.SourceInventoryWitness = nil
		if meta.Init.InitialExtensions != nil {
			copy(extensions[:], meta.Init.InitialExtensions)
			meta.Init.InitialExtensions = extensions[:len(meta.Init.InitialExtensions)]
		}
		for i := range meta.Init.InitialExtensions {
			add(meta.Init.InitialExtensions[i].Wire)
			meta.Init.InitialExtensions[i].Wire = nil
		}
		add(meta.Wire.Wire)
		meta.Wire.Wire = nil
		add(meta.Capture.Body)
		meta.Capture.Body = nil
		add(meta.Capture.ApplyWitness)
		meta.Capture.ApplyWitness = nil
		add(meta.Capture.SourceEnvelope)
		meta.Capture.SourceEnvelope = nil
		add(meta.Capture.SourceEndWitness)
		meta.Capture.SourceEndWitness = nil
		add(meta.Capture.ApplyEndWitness)
		meta.Capture.ApplyEndWitness = nil
		raw, err := json.Marshal(meta)
		if err != nil {
			return nativeHookRecoveryReceipt{}, err
		}
		if len(raw) > nativeHookRecoveryMetadataBytes {
			return nativeHookRecoveryReceipt{}, contests.ErrNativeDataCapacity
		}
		binary.BigEndian.PutUint32(number[:], uint32(len(raw)))
		if err = w.write(number[:]); err != nil {
			return nativeHookRecoveryReceipt{}, err
		}
		if err = w.write(raw); err != nil {
			return nativeHookRecoveryReceipt{}, err
		}
		var count [2]byte
		binary.BigEndian.PutUint16(count[:], uint16(n))
		if err = w.write(count[:]); err != nil {
			return nativeHookRecoveryReceipt{}, err
		}
		for _, blob := range blobs[:n] {
			length := uint32(len(blob))
			if blob == nil {
				length = ^uint32(0)
			}
			binary.BigEndian.PutUint32(number[:], length)
			if err = w.write(number[:]); err != nil {
				return nativeHookRecoveryReceipt{}, err
			}
			if err = w.write(blob); err != nil {
				return nativeHookRecoveryReceipt{}, err
			}
		}
	}
	if err := w.write([]byte(nativeHookRecoveryEnd)); err != nil {
		return nativeHookRecoveryReceipt{}, err
	}
	return nativeHookRecoveryReceipt{Records: uint64(len(requests)), Bytes: w.bytes, SHA256: hex.EncodeToString(hash.Sum(nil))}, nil
}

func (q *nativeDataHookQueue) recoveryReport() nativeDataHookReport {
	q.mu.Lock()
	defer q.mu.Unlock()
	return cloneNativeDataHookReport(q.report)
}

func (q *nativeDataHookQueue) recoveryFailed(err error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if err != nil {
		q.report.RecoveryError = err.Error()
		if len(q.report.RecoveryError) > 512 {
			q.report.RecoveryError = q.report.RecoveryError[:512]
		}
	}
}

// Only the owned-disk writer can construct this after Sync, no-replace publish
// and actual file hash/size readback. There is deliberately no public ACK/bool
// or caller-supplied hash API that may release the last recovery holder.
type nativeHookDurableRecovery struct {
	queue   *nativeDataHookQueue
	name    string
	receipt nativeHookRecoveryReceipt
}

func (q *nativeDataHookQueue) commitDurableRecovery(proof nativeHookDurableRecovery) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if proof.queue != q || q.recoveryExporting || proof.receipt.Records != uint64(len(q.recovery)) || proof.name == "" || len(proof.receipt.SHA256) != 64 || proof.receipt.Bytes < 20 {
		return contests.ErrNativeDataConflict
	}
	for i := range q.recovery {
		q.queuedBytes -= q.recovery[i].bytes
		q.ownedRequests--
		q.recovery[i] = nativeDataHookRequest{} // release raw backing, not just len
	}
	q.recovery = q.recovery[:0]
	q.report.RecoveredRecords = proof.receipt.Records
	q.report.RecoveryRecords = 0
	q.report.RecoveryPayloadBytes = q.queuedBytes - q.fixedBytes
	q.report.RecoveryFootprintBytes = q.queuedBytes
	q.report.RecoveryFile = proof.name
	q.report.RecoverySHA256 = proof.receipt.SHA256
	q.report.RecoveryFileBytes = proof.receipt.Bytes
	q.report.RecoveryError = ""
	// FirstError, rejected counts, core pending and native completeness do not
	// change. A durable forensic tail cannot certify a failed native recording.
	return nil
}

func (q *nativeDataHookQueue) retainRecovery(request nativeDataHookRequest) {
	q.mu.Lock()
	defer q.mu.Unlock()
	// Admission counts queued, in-flight and retained ownership together. The
	// fixed recovery capacity is sufficient for every already-accepted request.
	q.failLocked(ErrNativeHookRecoveryPending)
	q.recovery = append(q.recovery, request)
}

func (q *nativeDataHookQueue) releaseAcceptedRequest(request nativeDataHookRequest) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.queuedBytes -= request.bytes
	q.ownedRequests--
}

func (q *nativeDataHookQueue) keepRecoveryStage(stage *contests.NativeDataStage) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for i := 0; i < q.recoveryStageCount; i++ {
		if q.recoveryStages[i] == stage {
			return
		}
	}
	if q.recoveryStageCount < len(q.recoveryStages) {
		q.recoveryStages[q.recoveryStageCount] = stage
		q.recoveryStageCount++
	} else {
		q.failLocked(contests.ErrNativeDataCapacity)
	}
}

func (q *nativeDataHookQueue) HasRecovery() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.recovery) != 0 || q.report.CorePendingRecords != 0
}

// RecoveryStage returns an owned core handle, including failed initialization.
// It is only available after Close has finished. Its UnpersistedRecords method
// remains the core's bounded typed recovery API, never a complete-proof flag.
func (q *nativeDataHookQueue) RecoveryStage(index int) (*contests.NativeDataStage, error) {
	select {
	case <-q.done:
	default:
		return nil, contests.ErrNativeDataIncomplete
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if index < 0 || index >= q.recoveryStageCount {
		return nil, contests.ErrNativeDataConflict
	}
	return q.recoveryStages[index], nil
}
