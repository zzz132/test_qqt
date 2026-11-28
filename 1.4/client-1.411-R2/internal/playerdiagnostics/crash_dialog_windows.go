//go:build windows

package playerdiagnostics

import (
	"fmt"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var dialogUser = windows.NewLazySystemDLL("user32.dll")
var enumWindows = dialogUser.NewProc("EnumWindows")
var enumChildren = dialogUser.NewProc("EnumChildWindows")
var windowProcess = dialogUser.NewProc("GetWindowThreadProcessId")
var windowClass = dialogUser.NewProc("GetClassNameW")
var windowStyle = dialogUser.NewProc("GetWindowLongW")
var sendText = dialogUser.NewProc("SendMessageTimeoutW")

// NewCallback allocations live until process exit. Reuse these two callbacks
// across window events so a long-running helper cannot exhaust that table.
var dialogScanLock sync.Mutex
var activeDialogScan *dialogScan
var dialogTopCallback = syscall.NewCallback(readCrashWindow)
var dialogChildCallback = syscall.NewCallback(readCrashControl)

type dialogScan struct {
	allowed           map[uint32]bool
	reports           []string
	visited, children int
	deadline          time.Time
	texts             []string
}

func readCrashControl(control, unused uintptr) uintptr {
	s := activeDialogScan
	if s == nil {
		return 0
	}
	s.children++
	if s.children > 96 || time.Now().After(s.deadline) {
		return 0
	}
	var owner uint32
	windowProcess.Call(control, uintptr(unsafe.Pointer(&owner)))
	if !s.allowed[owner] {
		return 1
	}
	className := make([]uint16, 64)
	n, _, _ := windowClass.Call(control, uintptr(unsafe.Pointer(&className[0])), uintptr(len(className)))
	if n == 0 {
		return 1
	}
	class := windows.UTF16ToString(className)
	allowedText := class == "Static"
	if strings.EqualFold(class, "Edit") {
		style, _, _ := windowStyle.Call(control, ^uintptr(15)) // GWL_STYLE=-16
		allowedText = style&0x800 != 0 && style&0x4 != 0 && style&0x20 == 0
	}
	if !allowedText {
		return 1
	}
	var length uintptr
	ok, _, _ := sendText.Call(control, 0x000e, 0, 0, 0x2, 150, uintptr(unsafe.Pointer(&length)))
	if ok == 0 || length == 0 || length > 65536 {
		return 1
	}
	buffer := make([]uint16, length+1)
	var count uintptr
	ok, _, _ = sendText.Call(control, 0x000d, uintptr(len(buffer)), uintptr(unsafe.Pointer(&buffer[0])), 0x2, 150, uintptr(unsafe.Pointer(&count)))
	if ok != 0 && count > 0 {
		s.texts = append(s.texts, windows.UTF16ToString(buffer))
	}
	return 1
}

func readCrashWindow(hwnd, unused uintptr) uintptr {
	s := activeDialogScan
	if s == nil {
		return 0
	}
	s.visited++
	if s.visited > 4096 || len(s.reports) >= 8 || time.Now().After(s.deadline) {
		return 0
	}
	var pid uint32
	windowProcess.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	if !s.allowed[pid] {
		return 1
	}
	s.texts = nil
	s.children = 0
	enumChildren.Call(hwnd, dialogChildCallback, 0)
	text := strings.Join(s.texts, "\n")
	lower := strings.ToLower(text)
	if strings.Contains(text, "EXCEPTION_") ||
		(strings.Contains(text, "出错地址") && strings.Contains(text, "出错类型")) ||
		strings.Contains(lower, "unhandled exception") {
		s.reports = append(s.reports, fmt.Sprintf("Game process %d; text read at export time.\n%s", pid, text))
	}
	return 1
}

// Read only Static text and read-only multiline Edit controls in the selected
// game's windows. Editable login fields and other processes are never read.
func CrashDialogs(processes []ProcessObservation) []string {
	dialogScanLock.Lock()
	defer dialogScanLock.Unlock()
	s := &dialogScan{allowed: map[uint32]bool{}, reports: []string{}, deadline: time.Now().Add(3 * time.Second)}
	for _, process := range processes {
		s.allowed[process.PID] = true
	}
	if len(s.allowed) == 0 {
		return s.reports
	}
	activeDialogScan = s
	defer func() { activeDialogScan = nil }()
	enumWindows.Call(dialogTopCallback, 0)
	return s.reports
}
