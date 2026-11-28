package probe

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"qqtang/internal/game/contests"
)

const nativeHookRecoveryFile = "server-hook-recovery.hkr"
const nativeHookReportHeadroom int64 = 1024 * 1024

// This runs only on a background closing/retry worker. The original run
// reservation covers all bytes, including the transient hardlink alias. A
// failed reserve/open never permits an unbudgeted emergency file elsewhere.
func (d *nativeHookDiskBudget) persistRecovery(ctx context.Context, id string, q *nativeDataHookQueue) error {
	d.mu.Lock()
	owned := d.active[id]
	d.mu.Unlock()
	if !owned || !contests.ValidID(id) {
		return ErrNativeHookRecoveryPending
	}
	report := q.recoveryReport()
	if report.RecoveryRecords == 0 {
		if report.CorePendingRecords != 0 {
			return ErrNativeHookRecoveryPending
		}
		return nil
	}
	// Exact encoded size is known before any recovery file is created. The
	// counting pass is streaming too; controlled strings may expand in JSON.
	expected, err := q.WriteRecovery(ctx, io.Discard)
	if err != nil {
		return err
	}
	parent := filepath.Join(d.root, "native-data")
	dir := filepath.Join(parent, id)
	resolved, err := filepath.EvalSymlinks(d.root)
	if err != nil || !strings.EqualFold(filepath.Clean(resolved), d.root) {
		return fmt.Errorf("native recovery root changed")
	}
	if err = ensureNativeHookPlainDirectory(parent); err != nil {
		return err
	}
	if err = ensureNativeHookPlainDirectory(dir); err != nil {
		return err
	}
	actual, err := nativeHookDiskSize(dir)
	if err != nil {
		return err
	}
	// Link publication temporarily counts both directory names. Retain one
	// report allowance and never rely on a post-write over-budget discovery.
	if expected.Bytes < 20 || expected.Bytes > (nativeHookRunReservation-nativeHookReportHeadroom-actual)/2 {
		return contests.ErrNativeDataCapacity
	}
	partial := filepath.Join(dir, nativeHookRecoveryFile+".part")
	final := filepath.Join(dir, nativeHookRecoveryFile)
	file, err := os.OpenFile(partial, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	ownedInfo, statErr := file.Stat()
	if statErr != nil {
		_ = file.Close()
		return statErr
	}
	written, writeErr := q.WriteRecovery(ctx, file)
	if writeErr == nil {
		writeErr = file.Sync()
	}
	closeErr := file.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	if written != expected {
		return fmt.Errorf("native recovery source changed between count and write")
	}
	read, err := nativeHookHashFile(ctx, partial, expected.Bytes)
	if err != nil || read.Bytes != expected.Bytes || read.SHA256 != expected.SHA256 {
		return fmt.Errorf("native recovery partial readback mismatch: %w", err)
	}
	current, err := os.Lstat(partial)
	if err != nil || !os.SameFile(current, ownedInfo) {
		return fmt.Errorf("native recovery partial identity changed")
	}
	// Unlike Rename, Link cannot overwrite an existing destination on either
	// Windows or Unix. Unsupported filesystems fail closed with owned memory.
	if err = os.Link(partial, final); err != nil {
		return err
	}
	read, err = nativeHookHashFile(ctx, final, expected.Bytes)
	if err != nil || read.Bytes != expected.Bytes || read.SHA256 != expected.SHA256 {
		return fmt.Errorf("native recovery published readback mismatch: %w", err)
	}
	finalInfo, err := os.Lstat(final)
	if err != nil || !os.SameFile(finalInfo, ownedInfo) {
		return fmt.Errorf("native recovery published identity changed")
	}
	// Only our successfully CreateNew-owned alias is removed; no recursive
	// cleanup or replacement of an existing user/core journal occurs.
	if current, err = os.Lstat(partial); err != nil || !os.SameFile(current, ownedInfo) {
		return fmt.Errorf("native recovery partial identity changed before unlink")
	}
	if err = os.Remove(partial); err != nil {
		return err
	}
	// No caller/UI hash can reach this proof construction. It follows actual
	// Sync, byte/hash readback and no-replace publication of this queue's bytes.
	return q.commitDurableRecovery(nativeHookDurableRecovery{queue: q, name: final, receipt: expected})
}

func ensureNativeHookPlainDirectory(path string) error {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		if err = os.Mkdir(path, 0700); err != nil {
			return err
		}
		info, err = os.Lstat(path)
	}
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("native recovery nonplain directory refused")
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil || !strings.EqualFold(filepath.Clean(resolved), filepath.Clean(path)) {
		return fmt.Errorf("native recovery directory alias refused")
	}
	return nil
}

func nativeHookHashFile(ctx context.Context, path string, limit int64) (nativeHookRecoveryReceipt, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nativeHookRecoveryReceipt{}, err
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || info.Size() < 0 || info.Size() > limit {
		return nativeHookRecoveryReceipt{}, fmt.Errorf("native recovery nonregular/oversize file refused")
	}
	file, err := os.Open(path)
	if err != nil {
		return nativeHookRecoveryReceipt{}, err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return nativeHookRecoveryReceipt{}, fmt.Errorf("native recovery read identity changed")
	}
	hash := sha256.New()
	var scratch [32 * 1024]byte
	var count int64
	for {
		if err = ctx.Err(); err != nil {
			return nativeHookRecoveryReceipt{}, err
		}
		n, readErr := file.Read(scratch[:])
		count += int64(n)
		if count > limit {
			return nativeHookRecoveryReceipt{}, contests.ErrNativeDataCapacity
		}
		_, _ = hash.Write(scratch[:n])
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return nativeHookRecoveryReceipt{}, readErr
		}
	}
	after, err := os.Lstat(path)
	if err != nil || !os.SameFile(opened, after) || after.Size() != count {
		return nativeHookRecoveryReceipt{}, fmt.Errorf("native recovery read changed")
	}
	return nativeHookRecoveryReceipt{Bytes: count, SHA256: hex.EncodeToString(hash.Sum(nil))}, nil
}
