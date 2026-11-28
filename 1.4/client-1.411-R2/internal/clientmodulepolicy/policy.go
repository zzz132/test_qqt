// Package clientmodulepolicy checks the game's own on-disk native modules.
// It never loads an inspected image, scans other processes, or punishes accounts.
package clientmodulepolicy

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// These identities retain the verified r6 client and five separately recorded
// rollback files, with the reviewed mode-0 recovery module replacing qqtfeatures.
// The game directory cannot enroll new files.
// Updating any shipped module requires reviewing and rebuilding this catalog.
//
//go:embed catalog-20261018.json
var catalogJSON []byte

type entry struct {
	Path            string `json:"path"`
	Size            int64  `json:"size"`
	SHA256          string `json:"sha256"`
	OptionalArchive bool   `json:"optional_archive"`
}

type Policy struct{ entries map[string]entry }

type Failure struct{ Reason, Path string }

func (e *Failure) Error() string {
	if e.Reason == "read_unavailable" || e.Reason == "header_unavailable" {
		return fmt.Sprintf("无法读取客户端文件（%s），请检查文件是否可访问后重试。", e.Path)
	}
	if e.Reason == "inspection_incomplete" {
		return "客户端文件检查未完成，请稍后重试；首次启动或磁盘繁忙时可能较慢，不代表游戏模块已被修改。"
	}
	return fmt.Sprintf("客户端模块校验未通过（%s：%s），请使用完整测试客户端；不支持外加或替换游戏模块。", e.Reason, e.Path)
}

// StartupTimeout allows a cold directory scan to finish while the launcher still
// waits for its controller. Incomplete scans never produce an accepting lease.
const StartupTimeout = 180 * time.Second

const inspectionWorkers = 4

// maxInspectedFiles bounds one startup inspection of non-media names. The HD
// renderer's content-addressed 4x pixel planes under res/qqt-hd/pixels are
// pure media and no longer counted here; the merged index and every other
// unknown/native name still are. The bound stays finite and matches the
// renderer's kHdIndexMaxRecords; every directory, PE gate and catalog hash
// still applies.
const maxInspectedFiles = 65536

// Lease keeps verified code files closed to writers until startup finishes.
// This is a startup check, not an attestation against injection after startup.
// FilesChecked counts files that actually reached content inspection; skipped
// pure media and traversed directories are not included.
type Lease struct {
	files          []*os.File
	FilesChecked   int
	ModulesChecked int
	BytesHashed    int64
}

func (l *Lease) Close() {
	if l == nil {
		return
	}
	for _, f := range l.files {
		_ = f.Close()
	}
	l.files = nil
}

func parseCatalog(data []byte) (*Policy, error) {
	var records []entry
	if err := json.Unmarshal(data, &records); err != nil {
		return nil, err
	}
	if len(records) == 0 || len(records) > 256 {
		return nil, errors.New("catalog entry bounds")
	}
	p := &Policy{entries: make(map[string]entry)}
	for _, e := range records {
		key := strings.ToLower(e.Path)
		if !fs.ValidPath(e.Path) || strings.ContainsAny(e.Path, `\:`) || strings.HasSuffix(e.Path, ".") || strings.HasSuffix(e.Path, " ") {
			return nil, errors.New("catalog path")
		}
		digest, err := hex.DecodeString(e.SHA256)
		if err != nil || len(digest) != sha256.Size || e.Size <= 0 || e.Size > 64<<20 {
			return nil, errors.New("catalog identity")
		}
		if _, exists := p.entries[key]; exists {
			return nil, errors.New("catalog duplicate")
		}
		p.entries[key] = e
	}
	return p, nil
}

var catalogOnce sync.Once
var catalog *Policy
var catalogError error

func Check(ctx context.Context, root string) (*Lease, error) {
	catalogOnce.Do(func() { catalog, catalogError = parseCatalog(catalogJSON) })
	if catalogError != nil {
		return nil, &Failure{"catalog_unavailable", "catalog"}
	}
	return catalog.check(ctx, root)
}

func nativeExtension(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".exe", ".dll", ".pyd", ".asi", ".ocx", ".drv", ".cpl":
		return true
	}
	return false
}

// The pinned HD renderer reads only res/qqt-hd/pixels/<64 lowercase hex>.bin
// as an RGBA plane and revalidates QTHDPIX1, dimensions and its SHA256 before
// upload. That exact content-addressed shape is media; other .bin names and
// deeper, alternate or absolute paths remain inspected.
func isHdPixelBlob(path string) bool {
	const prefix = "res/qqt-hd/pixels/"
	if !strings.HasPrefix(path, prefix) || len(path) != len(prefix)+68 {
		return false
	}
	name := path[len(prefix):]
	if !strings.HasSuffix(name, ".bin") {
		return false
	}
	for i := 0; i < 64; i++ {
		c := name[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// Pure media names are not loaded as code by the game, so they bypass content
// inspection and hashing. Script/code-bearing names (.py, .pyc, .pyo, .pkg,
// .idx), native extensions and names with a second extension stay on the
// existing PE/unknown-file gate. Catalog entries are selected before this check.
func isPureMedia(path string) bool {
	if isHdPixelBlob(path) {
		return true
	}
	base := filepath.Base(path)
	ext := filepath.Ext(base)
	if ext == "" || strings.Contains(strings.TrimSuffix(base, ext), ".") {
		return false
	}
	switch strings.ToLower(ext) {
	case ".img", ".png", ".jpg", ".jpeg", ".bmp", ".dds", ".gif", ".tga", ".pcx", ".ico", ".webp",
		".ogg", ".wav", ".mp3", ".wma", ".mid", ".midi", ".flac", ".aac", ".m4a":
		return true
	}
	return false
}

// Also recognize PE files renamed to non-executable extensions. Do not infer
// executable code from a text string or a stray MZ in ordinary resource data.
func peHeader(f *os.File, size int64) (bool, error) {
	if size < 64 {
		return false, nil
	}
	var header [64]byte
	if _, err := f.ReadAt(header[:], 0); err != nil {
		return false, err
	}
	if string(header[:2]) != "MZ" {
		return false, nil
	}
	offset := int64(binary.LittleEndian.Uint32(header[60:]))
	if offset < 64 || offset > size-24 {
		return false, nil
	}
	if offset > 1<<20 {
		return false, errors.New("PE header inspection bound")
	}
	var nt [24]byte
	if _, err := f.ReadAt(nt[:], offset); err != nil {
		return false, err
	}
	return string(nt[:4]) == "PE\x00\x00", nil
}

type cancelReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r cancelReader) Read(b []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(b)
}

func (p *Policy) check(ctx context.Context, root string) (*Lease, error) {
	return p.checkWithInspector(ctx, root, p.inspectFile)
}

type inspectionJob struct {
	path, relative string
	info           os.FileInfo
}

type fileInspector func(context.Context, inspectionJob) (*os.File, int64, error)

// Both enumeration and worker I/O use this same held installation capability.
type inspectionScope struct {
	tree      *os.Root
	directory *os.File
}

type inspectionScopeKey struct{}

func (p *Policy) checkWithInspector(ctx context.Context, root string, inspect fileInspector) (*Lease, error) {
	// A documented installation junction is allowed at the root; links inside
	// the game tree are not traversed. No directory outside this root is scanned.
	tree, err := os.OpenRoot(root)
	if err != nil {
		return nil, &Failure{"directory_unavailable", "."}
	}
	defer tree.Close()
	directory, err := tree.Open(".")
	if err != nil {
		return nil, &Failure{"directory_unavailable", "."}
	}
	defer directory.Close()
	info, err := directory.Stat()
	if err != nil || !info.IsDir() {
		return nil, &Failure{"directory_unavailable", "."}
	}
	resolved := tree.Name()
	scope := &inspectionScope{tree: tree, directory: directory}
	l := &Lease{}
	complete := false
	defer func() {
		if !complete {
			l.Close()
		}
	}()
	progress := newProgressCounter(ctx)
	workContext, cancel := context.WithCancel(context.WithValue(ctx, inspectionScopeKey{}, scope))
	defer cancel()
	jobs := make(chan inspectionJob, inspectionWorkers)
	var workers sync.WaitGroup
	var stateMu sync.Mutex
	var firstError error
	seen := make(map[string]bool)
	reject := func(err error) error {
		stateMu.Lock()
		if firstError == nil {
			firstError = err
		}
		stateMu.Unlock()
		cancel()
		return err
	}
	for i := 0; i < inspectionWorkers; i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for job := range jobs {
				if workContext.Err() != nil {
					continue
				}
				f, n, err := inspect(workContext, job)
				if err != nil {
					if f != nil {
						_ = f.Close()
					}
					reject(err)
					continue
				}
				progress.update(1, 0, false, job.relative)
				if f != nil {
					stateMu.Lock()
					l.files = append(l.files, f)
					l.ModulesChecked++
					l.BytesHashed += n
					seen[strings.ToLower(job.relative)] = true
					stateMu.Unlock()
				}
			}
		}()
	}
	queued := make(map[string]bool)
	var plannedBytes int64
	err = fs.WalkDir(tree.FS(), ".", func(rel string, d fs.DirEntry, walkErr error) error {
		if workContext.Err() != nil {
			return reject(&Failure{"inspection_incomplete", "."})
		}
		// path is diagnostic/recovery identity only; never open it by name.
		path := filepath.Join(resolved, filepath.FromSlash(rel))
		fail := func(reason string) error { return reject(&Failure{reason, rel}) }
		if walkErr != nil {
			return fail("read_unavailable")
		}
		key := strings.ToLower(rel)
		e, known := p.entries[key]
		if !known && !d.IsDir() && isPureMedia(rel) {
			// WalkDir's entry is already populated by the held os.Root
			// directory handle. Use that cached metadata so a media-only
			// file needs no extra Lstat/open; a cached reparse entry is still
			// rejected exactly like the normal path below.
			info, err := d.Info()
			if err != nil {
				return fail("read_unavailable")
			}
			if isReparse(info) {
				return fail("linked_entry")
			}
			if !info.Mode().IsRegular() {
				return fail("unsupported_entry")
			}
			return nil
		}
		stat, err := tree.Lstat(filepath.FromSlash(rel))
		if err != nil {
			return fail("read_unavailable")
		}
		if isReparse(stat) {
			return fail("linked_entry")
		}
		if stat.IsDir() {
			return nil
		}
		if !stat.Mode().IsRegular() {
			return fail("unsupported_entry")
		}
		if known && queued[key] {
			return fail("duplicate_module")
		}
		if known {
			if plannedBytes+e.Size > 256<<20 {
				return fail("byte_limit")
			}
			plannedBytes += e.Size
			queued[key] = true
		}
		l.FilesChecked++
		if l.FilesChecked > maxInspectedFiles {
			return fail("file_count_limit")
		}
		progress.update(0, 1, false, rel)
		select {
		case jobs <- inspectionJob{path, rel, stat}:
			return nil
		case <-workContext.Done():
			return reject(&Failure{"inspection_incomplete", "."})
		}
	})
	if err != nil {
		reject(err)
	}
	close(jobs)
	progress.update(0, 0, true, "")
	workers.Wait()
	if firstError != nil {
		return nil, firstError
	}
	if err != nil {
		return nil, err
	}
	for key, e := range p.entries {
		if !e.OptionalArchive && !seen[key] {
			return nil, &Failure{"module_missing", e.Path}
		}
	}
	if ctx.Err() != nil {
		return nil, &Failure{"inspection_incomplete", "."}
	}
	complete = true
	return l, nil
}

// inspectFile never loads a module. A verified native file remains locked until
// the caller closes the accepting lease; all other handles close in this call.
func (p *Policy) inspectFile(ctx context.Context, job inspectionJob) (*os.File, int64, error) {
	rel := job.relative
	fail := func(reason string) (*os.File, int64, error) { return nil, 0, &Failure{reason, rel} }
	if ctx.Err() != nil {
		return fail("inspection_incomplete")
	}
	e, known := p.entries[strings.ToLower(rel)]
	scope, ok := ctx.Value(inspectionScopeKey{}).(*inspectionScope)
	if !ok || scope == nil {
		return fail("read_unavailable")
	}
	// File content is opened relative to the exact root held by enumeration.
	// A path/ancestor change cannot redirect a worker to an external file.
	f, err := openInspectionFile(scope, rel, known || nativeExtension(rel))
	if err != nil {
		return fail("read_unavailable")
	}
	retained := false
	defer func() {
		if !retained {
			_ = f.Close()
		}
	}()
	opened, err := f.Stat()
	if err != nil || !opened.Mode().IsRegular() || isReparse(opened) || !os.SameFile(job.info, opened) {
		return fail("file_changed")
	}
	isPE := false
	if !known && !nativeExtension(rel) {
		isPE, err = peHeader(f, opened.Size())
		if err != nil {
			return fail("header_unavailable")
		}
	}
	if !known && !nativeExtension(rel) && !isPE {
		return nil, 0, nil
	}
	if !known {
		return fail("unapproved_module")
	}
	if opened.Size() != e.Size {
		return fail("module_changed")
	}
	h := sha256.New()
	n, err := io.Copy(h, cancelReader{ctx, io.LimitReader(f, e.Size+1)})
	if err != nil {
		if ctx.Err() != nil {
			return fail("inspection_incomplete")
		}
		return nil, 0, fmt.Errorf("%w: %v", &Failure{"read_unavailable", rel}, err)
	}
	if n != e.Size || hex.EncodeToString(h.Sum(nil)) != e.SHA256 {
		return fail("module_changed")
	}
	retained = true
	return f, n, nil
}
