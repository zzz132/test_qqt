//go:build windows

package clientadmission

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// imageFileID binds a cache entry to the physical file that was opened, not
// only to its path. A same-size, same-timestamp replacement is a new file and
// must be inspected again instead of inheriting the previous Clear result.
type imageFileID struct {
	volume uint32
	index  uint64
}

func (id imageFileID) reliable() bool { return id.volume != 0 && id.index != 0 }

type cachedImage struct {
	file     imageFileID
	size     int64
	modified int64
	reason   string
	expires  time.Time
}

// Once a module has been verified, only its handle identity and size/timestamp
// are rechecked on each monitoring pass. The deep PE/resource pass is repeated
// after this bounded interval (10x the earlier 60s value), so steady-state
// room play does not reread every unchanged module every cycle.
const deepInspectionCacheTTL = 600 * time.Second

// Each watchdog owns one bounded cache. Inspection uses read-only file handles,
// not another process's memory. No names or scan results are sent to a server.
type Scanner struct {
	mu     sync.Mutex
	cache  map[string]cachedImage
	now    func() time.Time // test clock; nil uses time.Now
	onRead func()           // test observation of real ReaderAt calls
}

func NewScanner() *Scanner { return &Scanner{cache: make(map[string]cachedImage)} }

func (s *Scanner) clock() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

type processImages struct {
	paths []string
	alive func() bool
}

type contextReader struct {
	ctx    context.Context
	file   *os.File
	size   int64
	pages  map[int64][]byte
	onRead func()
}

func (r *contextReader) ReadAt(b []byte, offset int64) (int, error) {
	if offset < 0 || offset > r.size {
		return 0, io.EOF
	}
	n := 0
	for n < len(b) && offset < r.size {
		if err := r.ctx.Err(); err != nil {
			return n, err
		}
		page := offset / 16384
		data, exists := r.pages[page]
		if !exists {
			start := page * 16384
			data = make([]byte, min(int64(16384), r.size-start))
			read, err := r.file.ReadAt(data, start)
			if r.onRead != nil {
				r.onRead()
			}
			if read != len(data) || err != nil {
				if err == nil {
					err = io.ErrUnexpectedEOF
				}
				return n, err
			}
			if len(r.pages) >= 128 {
				clear(r.pages)
			}
			r.pages[page] = data
		}
		copied := copy(b[n:], data[offset%16384:])
		n += copied
		offset += int64(copied)
	}
	if n != len(b) {
		return n, io.EOF
	}
	return n, nil
}

func (s *Scanner) inspect(ctx context.Context, path string, directories ...*imageDirectory) (string, bool, error) {
	if strings.HasPrefix(path, `\\?\`) && len(path) >= 7 && path[5] == ':' {
		path = path[4:]
	}
	if !filepath.IsAbs(path) || strings.HasPrefix(path, `\\`) {
		return "", false, errors.New("nonlocal image outside inspection scope")
	}
	var directory *imageDirectory
	if len(directories) != 0 {
		directory = directories[0]
	} else {
		// Package-local ReaderAt fixtures explicitly inspect their own paths.
		// Exported Scan/ScanProcess always supply the verified process directory.
		var err error
		directory, err = newImageDirectory(filepath.Dir(path))
		if err != nil {
			return "", false, err
		}
		defer directory.close()
	}
	f, release, err := directory.open(path)
	if err != nil {
		return "", false, err
	}
	defer release()
	// Prefer the already opened handle for identity and change detection. This
	// avoids a second path-based open and gives the physical volume/file ID,
	// which a path plus timestamp cannot provide.
	info := &windows.ByHandleFileInformation{}
	if err := windows.GetFileInformationByHandle(windows.Handle(f.Fd()), info); err != nil {
		return "", false, err
	}
	size := int64(info.FileSizeHigh)<<32 | int64(info.FileSizeLow)
	modified := info.LastWriteTime.Nanoseconds()
	identity := imageFileID{volume: info.VolumeSerialNumber,
		index: uint64(info.FileIndexHigh)<<32 | uint64(info.FileIndexLow)}
	key := strings.ToLower(filepath.Clean(path))
	now := s.clock()
	if previous, found := s.cache[key]; found && now.Before(previous.expires) &&
		previous.file == identity && previous.size == size && previous.modified == modified {
		// The clock hook may run while the caller cancels; never turn a
		// cancelled pass into Clear merely because the cache had an entry.
		if err := ctx.Err(); err != nil {
			return "", false, err
		}
		return previous.reason, true, nil
	}
	if size <= 0 || size > 1<<31 {
		return "", false, errors.New("image size outside mapping bounds")
	}
	reader := &contextReader{ctx: ctx, file: f, size: size, pages: make(map[int64][]byte), onRead: s.onRead}
	// The supplied dinput sample has no reliable language attribution. Its
	// exact published sample identity is a separate denial, never a claim that
	// every similarly named DLL or every runtime hook has been recognized.
	if size == 1253376 {
		data := make([]byte, 1253376)
		if _, err := reader.ReadAt(data, 0); err != nil {
			return "", false, err
		}
		if knownDisallowedImage(data) {
			return "known_supplied_disallowed_module", false, nil
		}
	}
	resource, err := nonExecutableResource(reader, size, path)
	if err != nil {
		return "", false, imageInspectionFailure("resource", err)
	}
	reason := ""
	if !resource {
		reason, err = RecognizeImage(reader, size)
		if err != nil {
			return "", false, err
		}
	}
	// Only a verified Clear result is cached. Denials and failures return
	// above and are never cached as Clear. A file without a reliable physical
	// ID is rechecked instead of trusted, and a pass cancelled after its last
	// read must not publish a cache entry.
	if reason == "" && identity.reliable() {
		if err := ctx.Err(); err != nil {
			return "", false, err
		}
		if len(s.cache) >= 4096 {
			clear(s.cache)
		}
		s.cache[key] = cachedImage{file: identity, size: size, modified: modified, reason: reason,
			expires: now.Add(deepInspectionCacheTTL)}
	}
	return reason, false, nil
}

func knownDisallowedImage(data []byte) bool {
	if len(data) != 1253376 {
		return false
	}
	return fmt.Sprintf("%x", sha256.Sum256(data)) == "95b0f58a65c63601a7fe5248407a1e610439150214440e84846097d3a538e859"
}

func (s *Scanner) scan(ctx context.Context, processes []processImages, snapshotErr error) Report {
	return s.scanReported(ctx, processes, snapshotErr, nil, nil)
}

type processIdentity struct {
	pid  uint32
	name string
}

func (s *Scanner) scanReported(ctx context.Context, processes []processImages, snapshotErr error, identities []processIdentity, issues *processIssueCollector, directories ...*imageDirectory) Report {
	if issues == nil {
		issues = newProcessIssueCollector()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	result := Report{Verdict: Clear, Processes: len(processes)}
	if snapshotErr != nil {
		result.Verdict, result.Reason = Incomplete, "process_snapshot_unavailable"
		result.Failures = map[string]int{"snapshot_" + inspectionFailure(snapshotErr): 1}
	}
	seen := make(map[string]struct{})
	for index, process := range processes {
		identity := processIdentity{}
		if index < len(identities) {
			identity = identities[index]
		}
		if !process.alive() {
			continue
		}
		for _, path := range process.paths {
			if err := ctx.Err(); err != nil {
				return issues.attach(Report{Verdict: Incomplete, Reason: "inspection_deadline", Processes: result.Processes, Images: result.Images, CacheHits: result.CacheHits})
			}
			if len(directories) != 0 {
				// Loader metadata is not permission to open an external file.
				// Unknown namespaces are outside file inspection, not a clean
				// attestation about that module. Never Stat/Open them.
				_, inside, scopeErr := directories[0].relative(path)
				if scopeErr == nil && !inside {
					continue
				}
			}
			key := strings.ToLower(filepath.Clean(path))
			if _, found := seen[key]; found {
				continue
			}
			if len(seen) >= 8192 {
				result.Verdict, result.Reason = Incomplete, "image_count_limit"
				return issues.attach(result)
			}
			seen[key] = struct{}{}
			reason, cached, err := s.inspect(ctx, path, directories...)
			result.Images++
			if cached {
				result.CacheHits++
			}
			if err != nil && process.alive() {
				result.Verdict, result.Reason = Incomplete, "image_inspection_unavailable"
				if result.Failures == nil {
					result.Failures = make(map[string]int)
				}
				result.Failures[inspectionFailure(err)]++
				issues.add(imageInspectionIssue(identity, path, err))
			}
			if reason != "" && process.alive() {
				result.Verdict, result.Reason = Denied, reason
				// A positive match names only its actual process, not earlier unreadable peers.
				denial := newProcessIssueCollector()
				denial.add(ProcessIssue{PID: identity.pid, Name: identity.name, Stage: "restricted_runtime", Error: reason, Image: path})
				return denial.attach(result)
			}
		}
	}
	// Cancellation observed between the per-image checks and this return still
	// makes the pass incomplete; a positive denial above remains authoritative.
	if err := ctx.Err(); err != nil {
		return issues.attach(Report{Verdict: Incomplete, Reason: "inspection_deadline", Processes: result.Processes,
			Images: result.Images, CacheHits: result.CacheHits})
	}
	return issues.attach(result)
}

func imageInspectionIssue(identity processIdentity, path string, err error) ProcessIssue {
	issue := ProcessIssue{PID: identity.pid, Name: identity.name, Stage: "image_read", Error: inspectionFailure(err), Image: path}
	var detail *ImageInspectionError
	if errors.As(err, &detail) {
		issue.ImageStage = detail.Stage
		if detail.HasRVA {
			rva := detail.RVA
			issue.ImageRVA, issue.ImageReadSize = &rva, detail.Size
		}
	}
	return issue
}

func inspectionFailure(err error) string {
	var pathError *os.PathError
	if errors.As(err, &pathError) {
		err = pathError.Err
	}
	var code syscall.Errno
	if errors.As(err, &code) {
		return fmt.Sprintf("os_error_%d", uint32(code))
	}
	for _, known := range []string{"PE executable section scan limit", "not a readable PE image", "invalid PE header", "unsupported PE header bounds", "unsupported PE optional header", "truncated PE directories", "PE section outside file", "overlapping PE sections", "unterminated PE name", "PE import directory bounds", "unterminated PE imports", "PE exports outside bounds", "image RVA unavailable", "image range unavailable", "nonlocal image outside inspection scope", "image size outside mapping bounds", "PE delay import name bounds", "PE import address overflow", "image VA unavailable", "resource format or bounds unavailable"} {
		if err.Error() == known {
			return strings.ReplaceAll(known, " ", "_")
		}
	}
	return "other_inspection_error"
}

func processRunning(handle windows.Handle) bool {
	// Exit code 259 is also a legal final exit code. A signalled process
	// object, not its exit code, is the authoritative lifetime check.
	state, err := windows.WaitForSingleObject(handle, 0)
	// Unknown lifetime remains in scope; an inspection error must fail closed.
	return err != nil || state != uint32(windows.WAIT_OBJECT_0)
}

var getProcessInformation = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetProcessInformation")

const (
	processProtectionLevelInfo      = 7
	protectionLevelAntimalwareLight = 3
)

// Windows deliberately denies ordinary module snapshots of protected
// antimalware processes, including Defender's per-user session helper. Use
// the kernel's protection metadata, never an executable name or path allowlist.
// The main executable is still inspected; only its inaccessible module list
// is outside this application's inspection scope.
func processProtectionLevel(handle windows.Handle) (uint32, error) {
	if err := getProcessInformation.Find(); err != nil {
		return 0, err
	}
	var level uint32
	ok, _, err := getProcessInformation.Call(uintptr(handle), processProtectionLevelInfo,
		uintptr(unsafe.Pointer(&level)), unsafe.Sizeof(level))
	if ok == 0 {
		if errors.Is(err, windows.ERROR_SUCCESS) {
			err = windows.ERROR_GEN_FAILURE
		}
		return 0, err
	}
	return level, nil
}

func protectedAntimalwareSnapshotDenied(snapshotErr error, query func() (uint32, error)) bool {
	if !errors.Is(snapshotErr, windows.ERROR_ACCESS_DENIED) {
		return false
	}
	level, err := query()
	return err == nil && level == protectionLevelAntimalwareLight
}

// Some normal running processes expose only their native device path.
// Resolve that kernel-reported path and inspect the same file; never waive
// inspection because Win32 path translation failed.
func processImagePath(query func(bool) (string, error), resolve func(string) (string, error)) (string, error) {
	path, err := query(false)
	if err == nil {
		return path, nil
	}
	if !errors.Is(err, windows.ERROR_GEN_FAILURE) {
		return "", err
	}
	path, err = query(true)
	if err != nil {
		return "", err
	}
	return resolve(path)
}

// Enumerate modules on the retained process object, never by a recycled PID.
// Only this process's loader metadata and the named loaded files are inspected.
var enumProcessModules = windows.NewLazySystemDLL("psapi.dll").NewProc("EnumProcessModulesEx")

func imagePaths(pid uint32, handle windows.Handle) ([]string, error) {
	actual, err := windows.GetProcessId(handle)
	if err != nil || actual != pid || pid == 0 {
		return nil, errors.New("owned process identity unavailable")
	}
	var modules [4096]windows.Handle
	var needed uint32
	ok, _, callErr := enumProcessModules.Call(uintptr(handle), uintptr(unsafe.Pointer(&modules[0])),
		unsafe.Sizeof(modules), uintptr(unsafe.Pointer(&needed)), 3)
	if ok == 0 {
		if errors.Is(callErr, windows.ERROR_SUCCESS) {
			callErr = windows.ERROR_GEN_FAILURE
		}
		return nil, callErr
	}
	width := uint32(unsafe.Sizeof(modules[0]))
	if needed == 0 || needed > uint32(unsafe.Sizeof(modules)) || needed%width != 0 {
		return nil, errors.New("module count limit")
	}
	paths := make([]string, 0, needed/width)
	for _, module := range modules[:needed/width] {
		name := make([]uint16, 32768)
		if err := windows.GetModuleFileNameEx(handle, module, &name[0], uint32(len(name))); err != nil {
			return paths, err
		}
		path := windows.UTF16ToString(name)
		if path == "" || name[len(name)-1] != 0 {
			return paths, errors.New("owned module path unavailable")
		}
		// Metadata only: do not Stat or resolve the named file here. The
		// verified installation directory is applied before any file access.
		paths = append(paths, path)
	}
	return paths, nil
}

func handleCreated(handle windows.Handle) (uint64, error) {
	var created, exited, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(handle, &created, &exited, &kernel, &user); err != nil {
		return 0, err
	}
	return uint64(created.HighDateTime)<<32 | uint64(created.LowDateTime), nil
}

func handleImagePath(handle windows.Handle) (string, error) {
	buffer := make([]uint16, 32768)
	count := uint32(len(buffer))
	// Identity metadata only. Do not probe A: through Z: or resolve external
	// namespaces as a fallback. Failure to identify our own executable stays
	// fail-closed, while unrelated loader namespaces are neutral omissions.
	if err := windows.QueryFullProcessImageName(handle, 0, &buffer[0], &count); err != nil {
		return "", err
	}
	if count == 0 || count >= uint32(len(buffer)) {
		return "", errors.New("owned process image unavailable")
	}
	return windows.UTF16ToString(buffer[:count]), nil
}

// ScanProcess requires an explicit process object, immutable creation identity
// and expected image. Invalid, exited or missing scope is never an empty Clear.
// The caller retains ownership of handle throughout this call.
func (s *Scanner) ScanProcess(ctx context.Context, handle windows.Handle, pid uint32, created uint64, expected string) Report {
	incomplete := func(stage string, err error) Report {
		issues := newProcessIssueCollector()
		issues.add(ProcessIssue{PID: pid, Name: filepath.Base(expected), Stage: stage, Error: inspectionFailure(err)})
		return issues.attach(Report{Verdict: Incomplete, Reason: "owned_process_inspection_unavailable", Processes: 1,
			Failures: map[string]int{inspectionFailure(err): 1}})
	}
	if err := ctx.Err(); err != nil {
		return incomplete("owned_scope", err)
	}
	if unsafe.Sizeof(uintptr(0)) != 8 {
		return incomplete("owned_scope", errors.New("x64 controller required"))
	}
	if handle == 0 || pid == 0 || created == 0 || !filepath.IsAbs(expected) {
		return incomplete("owned_scope", errors.New("owned process identity unavailable"))
	}
	actualPID, err := windows.GetProcessId(handle)
	if err != nil || actualPID != pid {
		return incomplete("owned_scope", errors.New("owned process identity unavailable"))
	}
	birth, err := handleCreated(handle)
	if err != nil || birth != created {
		return incomplete("owned_scope", errors.New("owned process identity unavailable"))
	}
	actualPath, err := handleImagePath(handle)
	if err != nil {
		return incomplete("owned_scope", err)
	}
	directory, err := newImageDirectory(filepath.Dir(expected))
	if err != nil {
		return incomplete("owned_scope", err)
	}
	defer directory.close()
	actualRelative, actualInside, actualErr := directory.relative(actualPath)
	expectedRelative, expectedInside, expectedErr := directory.relative(expected)
	if actualErr != nil || expectedErr != nil || !actualInside || !expectedInside ||
		!strings.EqualFold(actualRelative, expectedRelative) {
		return incomplete("owned_scope", errors.New("owned process image mismatch"))
	}
	live, err := windows.WaitForSingleObject(handle, 0)
	if err != nil || live != uint32(windows.WAIT_TIMEOUT) {
		return incomplete("owned_scope", errors.New("owned process exited"))
	}
	paths, err := imagePaths(pid, handle)
	if err != nil {
		return incomplete("image_list", err)
	}
	if len(paths) == 0 {
		return incomplete("image_list", errors.New("owned module list unavailable"))
	}
	// Always inspect the exact verified executable. External/unknown loader
	// paths are neutral omissions; in-directory images stay strict.
	paths = append([]string{actualPath}, paths...)
	result := s.scanReported(ctx, []processImages{{paths, func() bool { return processRunning(handle) }}}, nil,
		[]processIdentity{{pid, filepath.Base(actualPath)}}, nil, directory)
	live, err = windows.WaitForSingleObject(handle, 0)
	if err != nil || live != uint32(windows.WAIT_TIMEOUT) {
		return incomplete("owned_scope", errors.New("owned process exited"))
	}
	return result
}

// Scan is deliberately confined to the calling controller itself. It never
// enumerates another process. A game watcher must use ScanProcess explicitly.
func (s *Scanner) Scan(ctx context.Context) Report {
	path, err := os.Executable()
	if err != nil {
		return Report{Verdict: Incomplete, Reason: "own_image_unavailable"}
	}
	birth, err := handleCreated(windows.CurrentProcess())
	if err != nil {
		return Report{Verdict: Incomplete, Reason: "own_identity_unavailable"}
	}
	return s.ScanProcess(ctx, windows.CurrentProcess(), uint32(os.Getpid()), birth, path)
}
