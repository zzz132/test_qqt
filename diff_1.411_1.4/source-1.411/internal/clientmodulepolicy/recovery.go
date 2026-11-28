package clientmodulepolicy

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const recoveryFileLimit = 64
const recoveryByteLimit int64 = 256 << 20

// RecoveryReport records reversible moves, never an enrollment or an exception
// to the embedded module policy. Its directory is outside the game scan root.
type RecoveryReport struct {
	Directory string          `json:"directory"`
	CreatedAt time.Time       `json:"created_at_utc"`
	Files     []RecoveredFile `json:"files"`
}

type RecoveredFile struct {
	Original string `json:"original_relative_path"`
	Backup   string `json:"backup_file"`
	Size     int64  `json:"size"`
	SHA256   string `json:"sha256"`
	State    string `json:"state"`
}

// CheckAndRecover first verifies every required game module. Only additional
// native/PE files and changed cataloged optional archives may then move into a
// journaled sibling directory. No inspected image is loaded. A fresh strict
// check must succeed before a lease is returned.
// Check itself remains read-only for diagnostics and other callers.
func CheckAndRecover(ctx context.Context, root string) (*Lease, *RecoveryReport, error) {
	catalogOnce.Do(func() { catalog, catalogError = parseCatalog(catalogJSON) })
	if catalogError != nil {
		return nil, nil, &Failure{"catalog_unavailable", "catalog"}
	}
	return catalog.checkAndRecover(ctx, root)
}

func (p *Policy) checkAndRecover(ctx context.Context, root string) (*Lease, *RecoveryReport, error) {
	var mu sync.Mutex
	var extras []inspectionJob
	lease, err := p.checkWithInspector(ctx, root, func(ctx context.Context, job inspectionJob) (*os.File, int64, error) {
		f, n, err := p.inspectFile(ctx, job)
		var failure *Failure
		if !errors.As(err, &failure) {
			return f, n, err
		}
		optionalChanged := failure.Reason == "module_changed" && p.entries[strings.ToLower(job.relative)].OptionalArchive
		if failure.Reason != "unapproved_module" && !optionalChanged {
			return f, n, err
		}
		mu.Lock()
		defer mu.Unlock()
		if len(extras) >= recoveryFileLimit {
			return nil, 0, &Failure{"module_count_limit", job.relative}
		}
		extras = append(extras, job)
		return nil, 0, nil // collect only; this is not an accepting result
	})
	sort.Slice(extras, func(i, j int) bool { return extras[i].relative < extras[j].relative })
	if err != nil {
		var failure *Failure
		if errors.As(err, &failure) && failure.Reason == "module_count_limit" {
			return nil, nil, fmt.Errorf("客户端旧版残留过多，请将完整客户端安装到新目录后重试；%w", err)
		}
		if len(extras) != 0 {
			return nil, nil, fmt.Errorf("%w；正式游戏文件也未通过完整校验：%v。请重新安装完整客户端", &Failure{"unapproved_module", extras[0].relative}, err)
		}
		return nil, nil, err
	}
	if len(extras) == 0 {
		return lease, nil, nil
	}
	// A legacy backup can be a hard link to an approved image. Release the
	// preflight handles before renaming it; only the fresh strict lease below
	// authorizes startup and keeps the current images closed to writers.
	lease.Close()
	report, err := quarantineExtras(ctx, root, extras)
	if err != nil {
		backup := "尚未移动任何文件"
		if report != nil {
			backup = "已备份的文件保留在：" + report.Directory
		}
		return nil, report, fmt.Errorf("清单外程序文件自动备份未完成，请关闭游戏和相关工具后重试；%s。原因：%v；%w", backup, err, &Failure{"unapproved_module", extras[0].relative})
	}
	// Never accept based on the permissive collection pass. New/remaining extra
	// modules, changed originals, links and timeouts still reject startup.
	verified, err := p.check(ctx, root)
	return verified, report, err
}

func quarantineExtras(ctx context.Context, root string, extras []inspectionJob) (*RecoveryReport, error) {
	resolved, err := resolveRoot(root)
	if err != nil {
		return nil, err
	}
	gameDir := filepath.Base(resolved)
	if strings.EqualFold(gameDir, "module-quarantine") || gameDir == "." || gameDir == string(filepath.Separator) {
		return nil, errors.New("invalid game root for recovery")
	}
	anchor, err := os.OpenRoot(filepath.Dir(resolved))
	if err != nil {
		return nil, err
	}
	defer anchor.Close()
	var total int64
	files := make([]RecoveredFile, 0, len(extras))
	for i, job := range extras {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if job.info.Size() > 64<<20 || total > recoveryByteLimit-job.info.Size() {
			return nil, errors.New("additional module backup size limit")
		}
		total += job.info.Size()
		name := filepath.Join(gameDir, filepath.FromSlash(job.relative))
		info, err := anchor.Lstat(name)
		if err != nil {
			return nil, err
		}
		if isReparse(info) || !info.Mode().IsRegular() || !sameRecoveryFile(job.info, info) {
			return nil, &Failure{"file_changed", job.relative}
		}
		f, err := anchor.Open(name)
		if err != nil {
			return nil, err
		}
		opened, statErr := f.Stat()
		h := sha256.New()
		n, hashErr := io.Copy(h, cancelReader{ctx, io.LimitReader(f, job.info.Size()+1)})
		closed := f.Close()
		if statErr != nil || hashErr != nil || closed != nil || n != job.info.Size() || !sameRecoveryFile(job.info, opened) {
			return nil, &Failure{"file_changed", job.relative}
		}
		files = append(files, RecoveredFile{job.relative, fmt.Sprintf("%03d.module-backup", i), n, hex.EncodeToString(h.Sum(nil)), "planned"})
	}
	const quarantineDir = "module-quarantine"
	if err := anchor.MkdirAll(quarantineDir, 0o700); err != nil {
		return nil, err
	}
	info, err := anchor.Lstat(quarantineDir)
	if err != nil || !info.IsDir() || isReparse(info) {
		return nil, errors.New("backup directory is unavailable or linked")
	}
	batch := filepath.Join(quarantineDir, time.Now().UTC().Format("20060102T150405Z")+"-"+rand.Text())
	if err := anchor.Mkdir(batch, 0o700); err != nil {
		return nil, err
	}
	report := &RecoveryReport{Directory: filepath.Join(filepath.Dir(resolved), batch), CreatedAt: time.Now().UTC(), Files: files}
	if err := writeRecoveryJournal(anchor, batch, report); err != nil {
		return report, err
	}
	for i, job := range extras {
		if err := ctx.Err(); err != nil {
			return report, err
		}
		source := filepath.Join(gameDir, filepath.FromSlash(job.relative))
		info, err := anchor.Lstat(source)
		if err != nil || isReparse(info) || !sameRecoveryFile(job.info, info) {
			return report, &Failure{"file_changed", job.relative}
		}
		// Root.Rename confines both endpoints to the same opened parent. It
		// preserves the file bytes and never follows a path outside that root.
		destination := filepath.Join(batch, report.Files[i].Backup)
		if err := anchor.Rename(source, destination); err != nil {
			return report, err
		}
		moved, err := anchor.Lstat(destination)
		if err != nil || !sameRecoveryFile(job.info, moved) {
			return report, &Failure{"file_changed", job.relative}
		}
		report.Files[i].State = "moved"
		if err := writeRecoveryJournal(anchor, batch, report); err != nil {
			return report, err
		}
	}
	return report, nil
}

func sameRecoveryFile(before, after os.FileInfo) bool {
	return before != nil && after != nil && os.SameFile(before, after) && before.Size() == after.Size() && before.ModTime().Equal(after.ModTime())
}

func writeRecoveryJournal(root *os.Root, batch string, report *RecoveryReport) error {
	data, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return err
	}
	name := filepath.Join(batch, "journal-"+rand.Text()+".tmp")
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, writeErr := f.Write(append(data, '\n'))
	syncErr := f.Sync()
	closeErr := f.Close()
	if writeErr != nil {
		return writeErr
	}
	if syncErr != nil {
		return syncErr
	}
	if closeErr != nil {
		return closeErr
	}
	return root.Rename(name, filepath.Join(batch, "recovery.json"))
}
