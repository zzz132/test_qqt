//go:build windows

package launcherapp

import (
	"fmt"
	"syscall"
	"time"
	"unsafe"
)

var (
	launcherUser32            = syscall.NewLazyDLL("user32.dll")
	procLauncherEnumWindows   = launcherUser32.NewProc("EnumWindows")
	procLauncherGetWindowPID  = launcherUser32.NewProc("GetWindowThreadProcessId")
	procLauncherGetClassNameW = launcherUser32.NewProc("GetClassNameW")
	procLauncherShowWindow    = launcherUser32.NewProc("ShowWindow")
	procLauncherSetForeground = launcherUser32.NewProc("SetForegroundWindow")
)

func showClientWindow(pid int, timeout time.Duration) error {
	if pid <= 0 || timeout <= 0 {
		return fmt.Errorf("client window pid and timeout must be valid")
	}
	deadline := time.Now().Add(timeout)
	var target uintptr
	callback := syscall.NewCallback(func(window, _ uintptr) uintptr {
		var windowPID uint32
		procLauncherGetWindowPID.Call(window, uintptr(unsafe.Pointer(&windowPID)))
		if int(windowPID) != pid {
			return 1
		}
		var name [64]uint16
		length, _, _ := procLauncherGetClassNameW.Call(
			window, uintptr(unsafe.Pointer(&name[0])), uintptr(len(name)),
		)
		if length == 0 || syscall.UTF16ToString(name[:length]) != "QQTangWinClass" {
			return 1
		}
		target = window
		return 0
	})
	for time.Now().Before(deadline) {
		procLauncherEnumWindows.Call(callback, 0)
		if target != 0 {
			// Show the authenticated game without changing its minimum size.
			procLauncherShowWindow.Call(target, 1)
			procLauncherSetForeground.Call(target)
			return nil
		}
		time.Sleep(25 * time.Millisecond)
	}
	return fmt.Errorf("QQTangWinClass was not found for pid %d within %s", pid, timeout)
}
