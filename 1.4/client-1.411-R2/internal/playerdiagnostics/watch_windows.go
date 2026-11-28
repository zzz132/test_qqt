//go:build windows

package playerdiagnostics

import (
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

type WatchConfig struct {
	Root            string
	PID             uint32
	Created         uint64 // Original process creation FILETIME; a PID alone is not an identity.
	ReadyEvent      string
	OutputDirectory string
}

var watchUser = windows.NewLazySystemDLL("user32.dll")
var watchSetHook = watchUser.NewProc("SetWinEventHook")
var watchUnhook = watchUser.NewProc("UnhookWinEvent")
var watchGetMessage = watchUser.NewProc("GetMessageW")
var watchPeekMessage = watchUser.NewProc("PeekMessageW")
var watchPostMessage = watchUser.NewProc("PostThreadMessageW")
var watchSetTimer = watchUser.NewProc("SetTimer")
var watchKillTimer = watchUser.NewProc("KillTimer")

const watchCheckMessage = 0x8000 + 65
const watchExitedMessage = 0x8000 + 66

// MSG, including lPrivate, has the Windows pointer-size-dependent layout.
type watchMessage struct {
	Window  uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	X, Y    int32
	Private uint32
}

// Watch receives only the selected process's accessibility events. It does not
// poll game memory, inject code, or touch controls/focus. Existing read-only
// collection starts once, only after an exception report or fatal process exit.
func Watch(config WatchConfig) (Result, error) {
	if config.PID == 0 || config.Created == 0 {
		return Result{}, errors.New("missing diagnostic target identity")
	}
	root, err := ResolveRoot(config.Root)
	if err != nil {
		return Result{}, err
	}
	process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, config.PID)
	if err != nil {
		return Result{}, err
	}
	defer windows.CloseHandle(process)
	actual, err := processPath(process)
	if err != nil || !strings.EqualFold(filepath.Clean(actual), filepath.Join(root, "runtime", "client-patched", "Client.exe")) {
		return Result{}, errors.New("diagnostic target is not this installation's Client.exe")
	}
	var created, exited, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(process, &created, &exited, &kernel, &user); err != nil {
		return Result{}, err
	}
	if uint64(created.HighDateTime)<<32|uint64(created.LowDateTime) != config.Created {
		return Result{}, errors.New("diagnostic target creation time mismatch")
	}
	name, _ := windows.UTF16PtrFromString(fmt.Sprintf("Local\\QQTangLogWatch-%d-%x", config.PID, config.Created))
	mutex, mutexErr := windows.CreateMutex(nil, false, name)
	if mutex != 0 {
		defer windows.CloseHandle(mutex)
	}
	if errors.Is(mutexErr, windows.ERROR_ALREADY_EXISTS) {
		return Result{}, nil
	}
	if mutexErr != nil {
		return Result{}, mutexErr
	}

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	thread := windows.GetCurrentThreadId()
	var message watchMessage
	// PostThreadMessage requires the queue to exist before the waiter starts.
	watchPeekMessage.Call(uintptr(unsafe.Pointer(&message)), 0, 0, 0, 0)
	callback := syscall.NewCallback(func(hook, event, hwnd, object, child, eventThread, eventTime uintptr) uintptr {
		watchPostMessage.Call(uintptr(thread), watchCheckMessage, 0, 0)
		return 0
	})
	hooks := []uintptr{}
	defer func() {
		for _, hook := range hooks {
			watchUnhook.Call(hook)
		}
	}()
	for _, event := range []uintptr{0x10, 0x8002, 0x800c} { // DIALOGSTART, SHOW, NAMECHANGE
		hook, _, hookErr := watchSetHook.Call(event, event, 0, callback, uintptr(config.PID), 0, 2)
		if hook == 0 {
			return Result{}, fmt.Errorf("SetWinEventHook: %v", hookErr)
		}
		hooks = append(hooks, hook)
	}
	stop, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return Result{}, err
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		wait, waitErr := windows.WaitForMultipleObjects([]windows.Handle{process, stop}, false, windows.INFINITE)
		if waitErr != nil || wait == windows.WAIT_OBJECT_0 {
			watchPostMessage.Call(uintptr(thread), watchExitedMessage, 0, 0)
		}
	}()
	defer func() {
		windows.SetEvent(stop)
		<-done // The waiter must release both handles before either is closed.
		windows.CloseHandle(stop)
	}()
	if config.ReadyEvent != "" {
		if !strings.HasPrefix(config.ReadyEvent, "Local\\QQTangPlayerLogs-") {
			return Result{}, errors.New("invalid local diagnostic readiness event")
		}
		name, err := windows.UTF16PtrFromString(config.ReadyEvent)
		if err != nil {
			return Result{}, err
		}
		event, err := windows.OpenEvent(windows.EVENT_MODIFY_STATE, false, name)
		if err != nil {
			return Result{}, err
		}
		err = windows.SetEvent(event)
		windows.CloseHandle(event)
		if err != nil {
			return Result{}, err
		}
	}
	exportReport := func(dialogs []string, code *uint32) (Result, error) {
		trigger := map[string]any{"utc": time.Now().UTC().Format(time.RFC3339Nano), "pid": config.PID, "creation_filetime": config.Created}
		if code != nil {
			trigger["reason"] = "fatal_process_exit"
			trigger["exit_code"] = fmt.Sprintf("0x%08X", *code)
		} else {
			trigger["reason"] = "exception_dialog"
		}
		return exportTriggered(root, config.OutputDirectory, trigger, dialogs)
	}
	check := func() []string { return CrashDialogs([]ProcessObservation{{PID: config.PID}}) }
	if dialogs := check(); len(dialogs) > 0 {
		return exportReport(dialogs, nil)
	}
	var timer uintptr
	defer func() {
		if timer != 0 {
			watchKillTimer.Call(0, timer)
		}
	}()
	for {
		got, _, messageErr := watchGetMessage.Call(uintptr(unsafe.Pointer(&message)), 0, 0, 0)
		if int32(got) == -1 {
			return Result{}, fmt.Errorf("GetMessageW: %v", messageErr)
		}
		if got == 0 {
			return Result{}, nil
		}
		switch message.Message {
		case watchCheckMessage:
			if timer == 0 {
				var timerErr error
				timer, _, timerErr = watchSetTimer.Call(0, 0, 150, 0)
				if timer == 0 {
					return Result{}, fmt.Errorf("SetTimer: %v", timerErr)
				}
			}
		case 0x113: // WM_TIMER: a one-shot debounce, never a periodic scan.
			if timer != 0 && message.WParam == timer {
				watchKillTimer.Call(0, timer)
				timer = 0
				if dialogs := check(); len(dialogs) > 0 {
					return exportReport(dialogs, nil)
				}
			}
		case watchExitedMessage:
			var code uint32
			if err := windows.GetExitCodeProcess(process, &code); err != nil {
				return Result{}, err
			}
			if fatalDiagnosticExit(code) {
				return exportReport(nil, &code)
			}
			return Result{}, nil
		}
	}
}

// Ordinary close/task cancellation codes are silent. Windows fatal exception
// statuses are a fallback when the game cannot create its own error dialog.
func fatalDiagnosticExit(code uint32) bool {
	return code&0xc0000000 == 0xc0000000 || code == 0x40000015
}
