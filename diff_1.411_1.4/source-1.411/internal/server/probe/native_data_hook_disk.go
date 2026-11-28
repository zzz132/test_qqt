package probe

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"qqtang/internal/game/contests"
)

const nativeHookStageBytes int64 = 2 * 1024 * 1024
const nativeHookMaxStages uint32 = 16

// Conservative 4x stage-byte allowance covers external stage/run seals plus a
// bounded hook receipt. This is an owned disk budget, not a process RSS bound.
const nativeHookRunReservation int64 = 4*nativeHookStageBytes*int64(nativeHookMaxStages) + 8*1024*1024
const nativeHookOwnerName = ".qqt-native-server-witness-v1"
const nativeHookOwnerText = "qqt-native-server-witness-v1\n"
const nativeHookProcessLock = ".native-hook-process.lock"

type nativeHookDiskBudget struct {
	mu                    sync.Mutex
	root                  string
	limit, used, reserved int64
	active                map[string]bool
	reports               map[string]nativeHookRecoveryReceipt
	firstErr              error
	lockFile              *os.File
	lockInfo              fs.FileInfo
	lockOnce              sync.Once
}

func newNativeHookDiskBudget(cfg NativeDataHookConfig) (*nativeHookDiskBudget, error) {
	limit := cfg.DiskLimitMB
	if limit == 0 {
		limit = 512
	}
	if limit < 1 || limit > 512 || !filepath.IsAbs(cfg.Directory) {
		return nil, fmt.Errorf("native witness owned root/budget required")
	}
	root := filepath.Clean(cfg.Directory)
	info, err := os.Lstat(root)
	if errors.Is(err, os.ErrNotExist) {
		if err = os.Mkdir(root, 0700); err != nil {
			return nil, err
		}
		file, openErr := os.OpenFile(filepath.Join(root, nativeHookOwnerName), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if openErr != nil {
			return nil, openErr
		}
		_, err = file.WriteString(nativeHookOwnerText)
		closeErr := file.Close()
		if err != nil {
			return nil, err
		}
		if closeErr != nil {
			return nil, closeErr
		}
	} else if err != nil {
		return nil, err
	} else if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("native witness root is not an owned plain directory")
	}
	ownerPath := filepath.Join(root, nativeHookOwnerName)
	ownerInfo, err := os.Lstat(ownerPath)
	if err != nil || !ownerInfo.Mode().IsRegular() || ownerInfo.Mode()&os.ModeSymlink != 0 || ownerInfo.Size() != int64(len(nativeHookOwnerText)) {
		return nil, fmt.Errorf("native witness ownership marker is not an exact bounded regular file")
	}
	owner, err := os.ReadFile(ownerPath)
	if err != nil || string(owner) != nativeHookOwnerText {
		return nil, fmt.Errorf("native witness existing root not owned")
	}
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil || !strings.EqualFold(filepath.Clean(resolved), root) {
		return nil, fmt.Errorf("native witness root crosses a reparse alias")
	}
	lock, err := os.OpenFile(filepath.Join(root, nativeHookProcessLock), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return nil, fmt.Errorf("native witness existing process/stale lock: %w", err)
	}
	d := &nativeHookDiskBudget{root: root, limit: int64(limit) << 20, active: map[string]bool{}, reports: map[string]nativeHookRecoveryReceipt{}, lockFile: lock}
	d.lockInfo, err = lock.Stat()
	if err != nil {
		lock.Close()
		return nil, err
	}
	used, err := nativeHookDiskSize(root)
	if err != nil {
		d.closeOwnedLock()
		return nil, err
	}
	if used > d.limit {
		d.closeOwnedLock()
		return nil, contests.ErrNativeDataCapacity
	}
	d.used = used
	return d, nil
}

// Only this process's successfully CreateNew-owned lock can be removed. An
// unknown or stale lock is never deleted or taken over at startup.
func (d *nativeHookDiskBudget) closeOwnedLock() {
	d.lockOnce.Do(func() {
		path := filepath.Join(d.root, nativeHookProcessLock)
		current, err := os.Lstat(path)
		owned := err == nil && d.lockInfo != nil && os.SameFile(current, d.lockInfo)
		if d.lockFile != nil {
			_ = d.lockFile.Close()
		}
		if owned {
			_ = os.Remove(path)
		}
	})
}

func nativeHookDiskSize(root string) (int64, error) {
	var size int64
	count := 0
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		count++
		if count > 65536 {
			return contests.ErrNativeDataCapacity
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("native witness reparse/symlink refused")
		}
		if entry.IsDir() {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("native witness nonregular file refused")
		}
		if info.Size() < 0 || size > 512*1024*1024-info.Size() {
			return contests.ErrNativeDataCapacity
		}
		size += info.Size()
		return nil
	})
	return size, err
}

func (d *nativeHookDiskBudget) reserve(id string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !contests.ValidID(id) || d.active[id] {
		return contests.ErrNativeDataConflict
	}
	if d.firstErr != nil {
		return d.firstErr
	}
	if d.used+d.reserved > d.limit-nativeHookRunReservation {
		return contests.ErrNativeDataCapacity
	}
	d.active[id] = true
	d.reserved += nativeHookRunReservation
	return nil
}

func (d *nativeHookDiskBudget) finish(id string, report nativeDataHookReport) {
	d.mu.Lock()
	owned := d.active[id]
	priorReport := d.reports[id]
	d.mu.Unlock()
	if !owned {
		return
	} // No reserved bytes: do not write beyond quota to report it.
	dir := filepath.Join(d.root, "native-data", id)
	raw, err := json.Marshal(report)
	if err == nil && len(raw) > 1024*1024 {
		raw, err = json.Marshal(struct {
			RunID, FirstError            string
			AcceptedHooks, RejectedHooks uint64
			NativeComplete               bool
		}{id, "hook_report_exceeds_budget", report.AcceptedHooks, report.RejectedHooks, false})
	}
	if err == nil && priorReport.SHA256 == "" {
		file, openErr := os.OpenFile(filepath.Join(dir, "server-hook-report.json"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if openErr != nil {
			err = openErr
		} else {
			_, err = file.Write(raw)
			if err == nil {
				err = file.Sync()
			}
			closeErr := file.Close()
			if err == nil {
				err = closeErr
			}
		}
		if err == nil {
			priorReport, err = nativeHookHashFile(context.Background(), filepath.Join(dir, "server-hook-report.json"), int64(len(raw)))
			if err == nil {
				expected := sha256.Sum256(raw)
				if priorReport.Bytes != int64(len(raw)) || priorReport.SHA256 != hex.EncodeToString(expected[:]) {
					err = fmt.Errorf("native hook report readback mismatch")
				}
			}
			if err == nil {
				d.mu.Lock()
				d.reports[id] = priorReport
				d.mu.Unlock()
			}
		}
	} else if err == nil {
		// Recovery retry preserves the initial failed report unchanged. Only
		// an exact same-process, verified report can be reused; an arbitrary
		// pre-existing file never turns a CreateNew failure into success.
		read, readErr := nativeHookHashFile(context.Background(), filepath.Join(dir, "server-hook-report.json"), priorReport.Bytes)
		if readErr != nil || read.Bytes != priorReport.Bytes || read.SHA256 != priorReport.SHA256 {
			err = fmt.Errorf("native hook original report changed")
		}
	}
	actual, scanErr := nativeHookDiskSize(dir)
	d.mu.Lock()
	defer d.mu.Unlock()
	if report.RecoveryRecords != 0 || report.CorePendingRecords != 0 {
		// Keep the original reservation and owner entry for later durable
		// recovery; reporting a failure is not ownership transfer.
		return
	}
	if err != nil || scanErr != nil || actual > nativeHookRunReservation {
		// Retain the whole conservative reservation on uncertain storage state.
		if d.firstErr == nil {
			d.firstErr = fmt.Errorf("native witness close budget/receipt failure")
		}
		return
	}
	delete(d.active, id)
	delete(d.reports, id)
	d.reserved -= nativeHookRunReservation
	d.used += actual
	if d.used+d.reserved > d.limit {
		d.firstErr = contests.ErrNativeDataCapacity
	}
}
