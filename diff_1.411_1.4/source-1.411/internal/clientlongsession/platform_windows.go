//go:build windows && amd64

package clientlongsession

import (
	"bytes"
	"errors"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var kernel = windows.NewLazySystemDLL("kernel32.dll")
var psapi = windows.NewLazySystemDLL("psapi.dll")
var user = windows.NewLazySystemDLL("user32.dll")
var memoryInfoProc = psapi.NewProc("GetProcessMemoryInfo")
var handleCountProc = kernel.NewProc("GetProcessHandleCount")
var ioCountersProc = kernel.NewProc("GetProcessIoCounters")
var setLastErrorProc = kernel.NewProc("SetLastError")
var guiProc = user.NewProc("GetGuiResources")
var enumWindowsProc = user.NewProc("EnumWindows")
var windowPIDProc = user.NewProc("GetWindowThreadProcessId")
var hungProc = user.NewProc("IsHungAppWindow")
var iconicProc = user.NewProc("IsIconic")
var visibleProc = user.NewProc("IsWindowVisible")
var foregroundProc = user.NewProc("GetForegroundWindow")
var windowMu sync.Mutex
var windowContext *windowCollection
var windowCallback = syscall.NewCallback(collectWindow)

type windowCollection struct {
	allowed    map[uint32]bool
	counts     map[uint32]windowCounts
	foreground uintptr
	visited    int
	limited    bool
}

type candidate struct{ PID, Threads uint32 }
type process struct {
	handle windows.Handle
	id     Identity
	path   string
	native nativeState
}
type processMemory struct {
	CB, Faults                                                                                      uint32
	PeakWorking, Working, PeakPaged, Paged, PeakNonpaged, Nonpaged, Pagefile, PeakPagefile, Private uintptr
}
type windowCounts struct {
	total, hung, visible, minimized uint32
	foreground                      bool
}

func platformReady() error { return nil }
func discover() ([]candidate, error) {
	h, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(h)
	e := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	err = windows.Process32First(h, &e)
	var out []candidate
	for i := 0; err == nil && i < 65536; i++ {
		if strings.EqualFold(windows.UTF16ToString(e.ExeFile[:]), "Client.exe") {
			if len(out) >= 256 {
				return nil, errors.New("candidate_limit")
			}
			out = append(out, candidate{e.ProcessID, e.Threads})
		}
		err = windows.Process32Next(h, &e)
	}
	if err != nil && err != windows.ERROR_NO_MORE_FILES {
		return nil, err
	}
	return out, nil
}

func openProcess(c candidate, expected string) (*process, error) {
	// Determine scope with QUERY_INFORMATION alone. VM_READ is requested only
	// after the exact executable path has matched, then birth is rechecked.
	query, err := windows.OpenProcess(windows.PROCESS_QUERY_INFORMATION, false, c.PID)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(query)
	buf := make([]uint16, 32768)
	n := uint32(len(buf))
	if err = windows.QueryFullProcessImageName(query, 0, &buf[0], &n); err != nil {
		return nil, err
	}
	if !matchesExecutable(expected, windows.UTF16ToString(buf[:n])) {
		return nil, errors.New("path_mismatch")
	}
	var queryBirth, queryExit, queryKernel, queryUser windows.Filetime
	if err = windows.GetProcessTimes(query, &queryBirth, &queryExit, &queryKernel, &queryUser); err != nil {
		return nil, err
	}
	h, err := windows.OpenProcess(ReadAccess, false, c.PID)
	if err != nil {
		return nil, err
	}
	p := &process{handle: h}
	ok := false
	defer func() {
		if !ok {
			p.Close()
		}
	}()
	n = uint32(len(buf))
	if err = windows.QueryFullProcessImageName(h, 0, &buf[0], &n); err != nil {
		return nil, err
	}
	p.path = windows.UTF16ToString(buf[:n])
	if !matchesExecutable(expected, p.path) {
		return nil, errors.New("path_mismatch")
	}
	p.path = expected
	var birth, exit, k, u windows.Filetime
	if err = windows.GetProcessTimes(h, &birth, &exit, &k, &u); err != nil {
		return nil, err
	}
	p.id = Identity{c.PID, filetime(birth)}
	if p.id.Created == 0 || p.id.Created != filetime(queryBirth) {
		return nil, errors.New("birth_unavailable")
	}
	ok = true
	return p, nil
}
func filetime(t windows.Filetime) uint64 { return uint64(t.HighDateTime)<<32 | uint64(t.LowDateTime) }
func (p *process) Close() {
	if p.handle != 0 {
		windows.CloseHandle(p.handle)
		p.handle = 0
	}
}
func (p *process) Alive() (bool, *uint32) {
	var code uint32
	if windows.GetExitCodeProcess(p.handle, &code) != nil {
		return true, nil
	}
	if code == 259 {
		return true, nil
	}
	return false, &code
}

func collectWindow(hwnd, unused uintptr) uintptr {
	ctx := windowContext
	if ctx == nil {
		return 0
	}
	ctx.visited++
	if ctx.visited > 8192 {
		ctx.limited = true
		return 0
	}
	var pid uint32
	windowPIDProc.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	if !ctx.allowed[pid] {
		return 1
	}
	c := ctx.counts[pid]
	c.total++
	if r, _, _ := hungProc.Call(hwnd); r != 0 {
		c.hung++
	}
	if r, _, _ := iconicProc.Call(hwnd); r != 0 {
		c.minimized++
	}
	if r, _, _ := visibleProc.Call(hwnd); r != 0 {
		c.visible++
	}
	if hwnd == ctx.foreground {
		c.foreground = true
	}
	ctx.counts[pid] = c
	return 1
}
func windowSnapshot(allowed map[uint32]bool) (map[uint32]windowCounts, error) {
	// NewCallback trampolines cannot be freed. Allocate exactly one for the
	// lifetime of this tool, not a new trampoline on every five-second tick.
	windowMu.Lock()
	defer windowMu.Unlock()
	fg, _, _ := foregroundProc.Call()
	ctx := &windowCollection{allowed: allowed, counts: make(map[uint32]windowCounts), foreground: fg}
	windowContext = ctx
	defer func() { windowContext = nil }()
	r, _, err := enumWindowsProc.Call(windowCallback, 0)
	if r == 0 || ctx.limited {
		if ctx.limited {
			return nil, errors.New("window_limit")
		}
		return nil, err
	}
	return ctx.counts, nil
}

func (p *process) Metrics(threads *uint32, windowsByPID map[uint32]windowCounts) Metrics {
	m := Metrics{Threads: threads, Errors: make(map[string]string)}
	mem := processMemory{CB: uint32(unsafe.Sizeof(processMemory{}))}
	if r, _, _ := memoryInfoProc.Call(uintptr(p.handle), uintptr(unsafe.Pointer(&mem)), uintptr(mem.CB)); r != 0 {
		m.PrivateBytes = ptr(uint64(mem.Private))
		m.WorkingSetBytes = ptr(uint64(mem.Working))
		m.PageFaults = &mem.Faults
	} else {
		m.Errors["memory"] = "unavailable"
	}
	var birth, exit, k, u windows.Filetime
	if windows.GetProcessTimes(p.handle, &birth, &exit, &k, &u) == nil && filetime(birth) == p.id.Created {
		m.CPUSeconds = ptr(float64(filetime(k)+filetime(u)) / 1e7)
	} else {
		m.Errors["cpu"] = "unavailable"
	}
	var handles uint32
	if r, _, _ := handleCountProc.Call(uintptr(p.handle), uintptr(unsafe.Pointer(&handles))); r != 0 {
		m.Handles = &handles
	} else {
		m.Errors["handles"] = "unavailable"
	}
	for flag, dst := range map[uintptr]**uint32{0: &m.GDI, 1: &m.USER} {
		runtime.LockOSThread() // LastError belongs to this OS thread, not a goroutine.
		setLastErrorProc.Call(0)
		r, _, err := guiProc.Call(uintptr(p.handle), flag)
		runtime.UnlockOSThread()
		if r != 0 || err == syscall.Errno(0) {
			*dst = ptr(uint32(r))
		} else {
			m.Errors[map[uintptr]string{0: "gdi", 1: "user"}[flag]] = "unavailable"
		}
	}
	var io windows.IO_COUNTERS
	if r, _, _ := ioCountersProc.Call(uintptr(p.handle), uintptr(unsafe.Pointer(&io))); r != 0 {
		m.IOReadOps = &io.ReadOperationCount
		m.IOWriteOps = &io.WriteOperationCount
		m.IOOtherOps = &io.OtherOperationCount
		m.IOReadBytes = &io.ReadTransferCount
		m.IOWriteBytes = &io.WriteTransferCount
		m.IOOtherBytes = &io.OtherTransferCount
	} else {
		m.Errors["io"] = "unavailable"
	}
	if windowsByPID != nil {
		w := windowsByPID[p.id.PID]
		m.Windows = &w.total
		m.HungWindows = &w.hung
		m.VisibleWindows = &w.visible
		m.MinimizedWindows = &w.minimized
		m.Foreground = &w.foreground
	} else {
		m.Errors["windows"] = "unavailable"
	}
	return m
}

func (p *process) Read(at uintptr, n int) ([]byte, bool) {
	if n <= 0 || n > 64<<10 {
		return nil, false
	}
	b := make([]byte, n)
	var got uintptr
	if windows.ReadProcessMemory(p.handle, at, &b[0], uintptr(n), &got) != nil || got != uintptr(n) {
		return nil, false
	}
	return b, true
}
func (p *process) Region(at uintptr) (memoryRegion, bool) {
	var info windows.MemoryBasicInformation
	if windows.VirtualQueryEx(p.handle, at, &info, unsafe.Sizeof(info)) != nil {
		return memoryRegion{}, false
	}
	const memPrivate = 0x20000 // Win32 MEMORY_BASIC_INFORMATION.Type, MEM_PRIVATE.
	return memoryRegion{info.BaseAddress, info.RegionSize, info.State == windows.MEM_COMMIT && info.Type == memPrivate && info.Protect == windows.PAGE_READWRITE}, true
}

func (p *process) bindNative(deadline time.Time) string {
	if !time.Now().Before(deadline) {
		return "budget_deferred"
	}
	modules := make([]windows.Handle, 1024)
	var needed uint32
	if windows.EnumProcessModulesEx(p.handle, &modules[0], uint32(len(modules)*int(unsafe.Sizeof(windows.Handle(0)))), &needed, windows.LIST_MODULES_ALL) != nil || needed > uint32(len(modules)*8) {
		return "module_list_unavailable"
	}
	for _, h := range modules[:int(needed)/8] {
		if !time.Now().Before(deadline) {
			return "budget_deferred"
		}
		name := make([]uint16, 32768)
		if windows.GetModuleFileNameEx(p.handle, h, &name[0], uint32(len(name))) != nil {
			continue
		}
		path := windows.UTF16ToString(name)
		if !strings.EqualFold(filepath.Base(path), "qqtppp.dll") {
			continue
		}
		if !matchesExecutable(filepath.Join(filepath.Dir(p.path), "qqtPPP.dll"), path) {
			return "module_path_unavailable"
		}
		var info windows.ModuleInfo
		if windows.GetModuleInformation(p.handle, h, &info, uint32(unsafe.Sizeof(info))) != nil || info.SizeOfImage < 0xe000 {
			return "module_info_unavailable"
		}
		signature, status := pinnedSignature(path)
		if signature == nil {
			return status
		}
		p.native.base = info.BaseOfDll
		p.native.signature = signature
		p.native.hash = PPPHash
		p.native.cursor = 0x10000
		if !time.Now().Before(deadline) {
			return "budget_deferred"
		}
		return "pinned"
	}
	return "module_not_loaded"
}

func (p *process) Native(deadline time.Time, byteBudget int) NativeSample {
	begin := time.Now()
	result := NativeSample{Status: "unavailable"}
	finish := func() NativeSample {
		result.ObserverMS = float64(time.Since(begin)) / float64(time.Millisecond)
		result.BudgetOverrun = time.Now().After(deadline)
		return result
	}
	if p.native.base == 0 {
		if status := p.bindNative(deadline); status != "pinned" {
			result.Status = status
			return finish()
		}
	}
	result.PPPHash = p.native.hash
	read := func(at uintptr, n int) ([]byte, bool) {
		if !time.Now().Before(deadline) {
			return nil, false
		}
		return p.Read(at, n)
	}
	b, ok := read(p.native.base+0x5407, 24)
	if !time.Now().Before(deadline) {
		result.Status = "budget_deferred"
		return finish()
	}
	if !ok || !bytes.Equal(b, p.native.signature) {
		p.native = nativeState{}
		result.Status = "runtime_signature_unavailable"
		return finish()
	}
	retry, ok := read(p.native.base+0x547d, 12)
	if ok {
		if bytes.Equal(retry, []byte{0x81, 0xf9, 0xb8, 0x0b, 0, 0, 0x0f, 0x82, 0xaf, 0, 0, 0}) {
			result.RetryComparison = "original_3000ms"
		} else {
			result.RetryComparison = "modified_not_identified"
		}
	}
	if p.native.controller != 0 && !validController(read, p.native.controller, p.native.base) {
		p.native.controller = 0
	}
	if p.native.controller == 0 {
		if byteBudget <= 0 {
			result.Status = "byte_budget_deferred"
			return finish()
		}
		p.native.controller, p.native.cursor, result.ScanBytes = scanControllerWithBudget(p, p.native.base, p.native.cursor, deadline, time.Now, byteBudget)
	}
	if p.native.controller == 0 {
		result.Status = "controller_unavailable"
		return finish()
	}
	result.Peers = peerCounters(read, p.native.controller, p.native.base)
	if result.Peers == nil {
		result.Status = "unstable_or_unreadable"
		p.native.controller = 0
	} else {
		result.Status = "sampled"
	}
	return finish()
}
