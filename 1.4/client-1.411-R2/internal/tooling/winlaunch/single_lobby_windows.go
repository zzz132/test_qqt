package winlaunch

import (
	"fmt"
	"time"
	"unsafe"
)

var (
	procSingleLobbyPostMessage   = replayUser32.NewProc("PostMessageW")
	procSingleLobbyGetClientRect = replayUser32.NewProc("GetClientRect")
)

type SingleLobbyEntryCapture struct {
	PID          uint32 `json:"pid"`
	Attempts     int    `json:"attempts"`
	PendingPolls int    `json:"pending_polls"`
	Behavior     string `json:"behavior"`
}

// RequestConfiguredSingleLobby asks the native section UI to issue its login
// only when the sole directory entry is selectable for the authenticated UIN.
func RequestConfiguredSingleLobby(pid, account uint32, timeout time.Duration) (SingleLobbyEntryCapture, error) {
	result := SingleLobbyEntryCapture{PID: pid, Behavior: "native section UI: wait for selectable directory entry, then request the configured lobby"}
	if pid == 0 || account == 0 || timeout <= 0 {
		return result, fmt.Errorf("PID, authenticated account and timeout must be valid")
	}
	script := fmt.Appendf(nil, "import __builtin__, sys\nif hasattr(__builtin__, 'qqtLauncherSectionReady'):\n    sys.%s = __builtin__.qqtLauncherSectionReady(%d)\nelse:\n    sys.%s = 1\n", launcherLoginResultKey, account, launcherLoginResultKey)
	deadline := time.Now().Add(timeout)
	for remaining := time.Until(deadline); remaining > 0; remaining = time.Until(deadline) {
		var reply uintptr
		result.Attempts++
		if err := invokeGUIThreadScriptResult(pid, script, remaining, &reply); err != nil {
			return result, fmt.Errorf("request lobby on client GUI thread: %w", err)
		}
		switch reply {
		case 1:
			result.PendingPolls++
			time.Sleep(min(150*time.Millisecond, max(0, time.Until(deadline))))
		case 2:
			return result, postConfiguredLobbyClick(pid)
		case 3:
			return result, fmt.Errorf("section UI account differs from authenticated account")
		default:
			return result, fmt.Errorf("unexpected section UI reply %d", reply)
		}
	}
	return result, fmt.Errorf("configured directory entry did not become selectable within %s", timeout)
}

func postConfiguredLobbyClick(pid uint32) error {
	hwnd := replayClientWindow(pid)
	if hwnd == 0 {
		return fmt.Errorf("client window disappeared before lobby selection")
	}
	var rect struct{ left, top, right, bottom int32 }
	ok, _, err := procSingleLobbyGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rect)))
	if ok == 0 || rect.right <= rect.left || rect.bottom <= rect.top {
		return fmt.Errorf("read client window bounds for lobby selection: %w", err)
	}
	// The first selectable row in the legacy 800x600 section screen.
	x := 500 * (rect.right - rect.left) / 800
	y := 112 * (rect.bottom - rect.top) / 600
	point := uintptr(uint32(uint16(x)) | uint32(uint16(y))<<16)
	// Queue the click instead of invoking its callback in the synchronous
	// readiness probe. The UI can drain its pending directory messages first.
	ok, _, err = procSingleLobbyPostMessage.Call(hwnd, 0x0201, 0x0001, point)
	if ok == 0 {
		return fmt.Errorf("queue lobby row mouse down: %w", err)
	}
	time.Sleep(40 * time.Millisecond)
	ok, _, err = procSingleLobbyPostMessage.Call(hwnd, 0x0202, 0, point)
	if ok == 0 {
		return fmt.Errorf("queue lobby row mouse up: %w", err)
	}
	return nil
}
