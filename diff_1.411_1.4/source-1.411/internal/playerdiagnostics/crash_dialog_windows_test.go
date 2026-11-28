//go:build windows

package playerdiagnostics

import (
	"os"
	"runtime"
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestCrashDialogCaptureSkipsEditableAndPasswordControls(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	user := windows.NewLazySystemDLL("user32.dll")
	create := user.NewProc("CreateWindowExW")
	destroy := user.NewProc("DestroyWindow")
	static, _ := windows.UTF16PtrFromString("STATIC")
	edit, _ := windows.UTF16PtrFromString("EDIT")
	empty, _ := windows.UTF16PtrFromString("")
	parent, _, err := create.Call(0, uintptr(unsafe.Pointer(static)), uintptr(unsafe.Pointer(empty)),
		0x80000000, 0, 0, 100, 100, 0, 0, 0, 0)
	if parent == 0 {
		t.Fatalf("hidden fixture parent: %v", err)
	}
	defer destroy.Call(parent)
	add := func(text string, style uintptr) {
		title, _ := windows.UTF16PtrFromString(text)
		hwnd, _, err := create.Call(0, uintptr(unsafe.Pointer(edit)), uintptr(unsafe.Pointer(title)),
			0x40000000|style, 0, 0, 50, 50, parent, 0, 0, 0)
		if hwnd == 0 {
			t.Fatalf("hidden fixture Edit: %v", err)
		}
	}
	add("EXCEPTION_ACCESS_VIOLATION\n出错地址：0x0303010F", 0x800|0x4)
	add("DO_NOT_READ_PASSWORD", 0x20)
	add("EXCEPTION_DO_NOT_READ_EDITABLE", 0x4)
	reports := CrashDialogs([]ProcessObservation{{PID: uint32(os.Getpid())}})
	text := strings.Join(reports, "\n")
	if !strings.Contains(text, "0x0303010F") {
		t.Fatalf("missing crash text: %q", text)
	}
	if strings.Contains(text, "DO_NOT_READ") {
		t.Fatal("editable or password control was captured")
	}
}

func TestRepeatedWindowEventsDoNotExhaustNativeCallbacks(t *testing.T) {
	// Windows Go callback entries cannot be freed. The former per-call closure
	// approach eventually panics even when no game exception has occurred.
	for event := 0; event < 2300; event++ {
		if got := CrashDialogs([]ProcessObservation{{PID: ^uint32(0)}}); len(got) != 0 {
			t.Fatal("another process supplied an exception report")
		}
	}
}
