package winlaunch

import (
	"encoding/binary"
	"fmt"
	"runtime"
	"syscall"
	"time"
	"unsafe"
)

const (
	clientLoginServicePointerRVA = uintptr(0x3FAF04)
	clientWindowProcedureRVA     = uintptr(0x2F140)
	directLoginWindowMessage     = uintptr(0xB7A1)
	directLoginWindowMagic       = uintptr(0x514C4F47) // "QLOG"
	launcherLoginResultKey       = "qqtLauncherLoginResult"
)

var clientWindowProcedureSignature = []byte{0x55, 0x8B, 0xEC, 0x81, 0xEC, 0x28, 0x02, 0x00, 0x00}

type NativeLoginProgress struct {
	PendingPolls int    `json:"pending_polls"`
	Status       string `json:"status"`
}

// InvokeNativeLogin polls on the client GUI thread. Only an explicit pending
// reply proves that the callback has not submitted and may be called again.
func InvokeNativeLogin(pid, uin uint32, password []byte, timeout time.Duration) (progress NativeLoginProgress, err error) {
	if pid == 0 || uin < 10001 {
		return progress, fmt.Errorf("client pid and QQ number must be valid")
	}
	if len(password) < 6 || len(password) > legacyLoginPasswordBytes {
		return progress, fmt.Errorf("password must contain 6-%d printable ASCII characters", legacyLoginPasswordBytes)
	}
	for _, value := range password {
		if value < 0x21 || value > 0x7e {
			return progress, fmt.Errorf("password must contain printable ASCII characters only")
		}
	}
	script := buildLauncherLoginScript(uin, password)
	defer clear(script)
	deadline := time.Now().Add(timeout)
	for remaining := time.Until(deadline); remaining > 0; remaining = time.Until(deadline) {
		var reply uintptr
		if err := invokeGUIThreadScriptResult(pid, script, remaining, &reply); err != nil {
			progress.Status = "callback_error"
			return progress, err
		}
		switch reply {
		case 1:
			progress.Status = "pending"
			progress.PendingPolls++
			time.Sleep(min(100*time.Millisecond, max(0, time.Until(deadline))))
		case 2:
			progress.Status = "submitted"
			return progress, nil
		case 3:
			progress.Status = "denied"
			return progress, fmt.Errorf("client file and module check denied login")
		case 4:
			progress.Status = "incomplete"
			return progress, fmt.Errorf("client file and module check incomplete or admission UI unavailable")
		default:
			progress.Status = "invalid_reply"
			return progress, fmt.Errorf("unexpected client login admission reply %d", reply)
		}
	}
	return progress, fmt.Errorf("client login readiness did not clear within %s", timeout)
}

func invokeGUIThreadScript(pid uint32, script []byte, timeout time.Duration) error {
	return invokeGUIThreadScriptResult(pid, script, timeout, nil)
}

type pythonLoginResultAPI struct {
	getObject uintptr
	asLong    uintptr
}

func invokeGUIThreadScriptResult(pid uint32, script []byte, timeout time.Duration, reply *uintptr) error {
	if pid == 0 || len(script) == 0 || len(script) > 0xdff {
		return fmt.Errorf("invalid GUI-thread script request")
	}
	if timeout <= 0 {
		return fmt.Errorf("native login timeout must be positive")
	}
	deadline := time.Now().Add(timeout)

	process, err := syscall.OpenProcess(attachedProcessAccess, false, pid)
	if err != nil {
		return fmt.Errorf("OpenProcess pid %d: %w", pid, err)
	}
	defer syscall.CloseHandle(process)
	moduleBase, err := waitForModule(process, pid, "Client.exe", time.Until(deadline))
	if err != nil {
		return err
	}
	if err := waitForLoginService(process, moduleBase, time.Until(deadline)); err != nil {
		return err
	}
	wndProc := moduleBase + clientWindowProcedureRVA
	original, ok := readRemote(process, wndProc, len(clientWindowProcedureSignature))
	if !ok || !equalBytes(original, clientWindowProcedureSignature) {
		return fmt.Errorf("Client window procedure signature mismatch at 0x%08X: got %X", wndProc, original)
	}
	hwnd, err := waitForLoginWindow(pid, time.Until(deadline))
	if err != nil {
		return err
	}
	pythonEntry, err := findRemoteExport(process, pid, "python23.dll", "PyRun_SimpleString", time.Until(deadline), 0)
	if err != nil {
		return fmt.Errorf("find embedded login interpreter: %w", err)
	}
	var resultAPI *pythonLoginResultAPI
	if reply != nil {
		resultAPI = &pythonLoginResultAPI{}
		resultAPI.getObject, err = findRemoteExport(process, pid, "python23.dll", "PySys_GetObject", time.Until(deadline), 0)
		if err != nil {
			return fmt.Errorf("find embedded login status accessor: %w", err)
		}
		resultAPI.asLong, err = findRemoteExport(process, pid, "python23.dll", "PyInt_AsLong", time.Until(deadline), 0)
		if err != nil {
			return fmt.Errorf("find embedded login status decoder: %w", err)
		}
	}

	page, _, allocErr := procVirtualAllocEx.Call(uintptr(process), 0, 0x1000, memReserve|memCommit, pageExecuteReadWrite)
	if page == 0 || page > 0xFFFFFFFF {
		return fmt.Errorf("VirtualAllocEx GUI-thread login: 0x%X (%v)", page, allocErr)
	}
	stub := buildGUIThreadLoginStub(page, wndProc, pythonEntry, resultAPI)
	payload := make([]byte, 0x200+len(script)+1)
	defer clear(payload)
	copy(payload, stub)
	copy(payload[0x180:], launcherLoginResultKey)
	copy(payload[0x200:], script)
	if err := writeRemote(process, page, payload); err != nil {
		procVirtualFreeEx.Call(uintptr(process), page, 0, memRelease)
		return fmt.Errorf("write GUI-thread login gate: %w", err)
	}
	procFlushInstruction.Call(uintptr(process), page, uintptr(len(stub)))

	patch := []byte{0xE9, 0, 0, 0, 0, 0x90, 0x90, 0x90, 0x90}
	binary.LittleEndian.PutUint32(patch[1:5], uint32(page-(wndProc+5)))
	if !ensureRemoteBytes(process, wndProc, patch, pageExecuteReadWrite) {
		zeroAndFreeLoginPage(process, page, len(payload))
		return fmt.Errorf("patch Client GUI-thread login gate at 0x%08X", wndProc)
	}
	procFlushInstruction.Call(uintptr(process), wndProc, uintptr(len(patch)))
	restored := false
	completed := false
	defer func() {
		if !restored {
			restored = ensureRemoteBytes(process, wndProc, original, pageExecuteReadWrite)
			procFlushInstruction.Call(uintptr(process), wndProc, uintptr(len(original)))
		}
		// A timeout does not prove that the GUI thread has returned. Leave its
		// allocation alive until the launcher terminates this failed client.
		if completed && restored {
			zeroAndFreeLoginPage(process, page, len(payload))
		}
	}()

	var messageResult uintptr
	remaining := time.Until(deadline)
	if remaining <= 0 {
		completed = true // No request has been sent.
		return fmt.Errorf("client GUI login invocation deadline expired")
	}
	flags := uintptr(smtoBlock | smtoAbortIfHung)
	if reply != nil {
		// During startup the GUI can be busy but still finish before our deadline.
		flags = smtoBlock
	}
	success, _, callErr := procReplaySendMessageTimeout.Call(
		hwnd,
		directLoginWindowMessage,
		directLoginWindowMagic,
		0,
		flags,
		uintptr((remaining+time.Millisecond-1)/time.Millisecond),
		uintptr(unsafe.Pointer(&messageResult)),
	)
	runtime.KeepAlive(script)
	if success == 0 {
		return fmt.Errorf("SendMessageTimeoutW direct login to 0x%08X: %w", hwnd, callErr)
	}
	completed = true
	if !ensureRemoteBytes(process, wndProc, original, pageExecuteReadWrite) {
		return fmt.Errorf("restore Client window procedure at 0x%08X", wndProc)
	}
	procFlushInstruction.Call(uintptr(process), wndProc, uintptr(len(original)))
	restored = true
	if reply != nil {
		*reply = messageResult
		return nil
	}
	if messageResult != 1 {
		return fmt.Errorf("the original login UI did not accept launcher input")
	}
	return nil
}

func waitForLoginWindow(pid uint32, timeout time.Duration) (uintptr, error) {
	deadline := time.Now().Add(timeout)
	var found uintptr
	callback := syscall.NewCallback(func(hwnd uintptr, _ uintptr) uintptr {
		var windowPID uint32
		procReplayGetWindowThreadProcess.Call(hwnd, uintptr(unsafe.Pointer(&windowPID)))
		if windowPID == pid && replayWindowClass(hwnd) == "QQTangWinClass" {
			found = hwnd
			return 0
		}
		return 1
	})
	for time.Now().Before(deadline) {
		procReplayEnumWindows.Call(callback, 0)
		if found != 0 {
			return found, nil
		}
		time.Sleep(20 * time.Millisecond)
	}
	return 0, fmt.Errorf("QQTangWinClass was not ready within %s", timeout)
}

func zeroAndFreeLoginPage(process syscall.Handle, page uintptr, length int) {
	_ = writeRemote(process, page, make([]byte, length))
	procVirtualFreeEx.Call(uintptr(process), page, 0, memRelease)
}

func waitForLoginService(process syscall.Handle, moduleBase uintptr, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	address := moduleBase + clientLoginServicePointerRVA
	for time.Now().Before(deadline) {
		value, ok := readRemote(process, address, 4)
		if ok && len(value) == 4 {
			service := uintptr(binary.LittleEndian.Uint32(value))
			if service >= 0x10000 {
				vtable, readable := readRemote(process, service, 4)
				if readable && len(vtable) == 4 && binary.LittleEndian.Uint32(vtable) >= 0x10000 {
					return nil
				}
			}
		}
		waitResult, _, _ := procWaitForSingle.Call(uintptr(process), 0)
		if waitResult == waitObject0 {
			return fmt.Errorf("Client.exe exited before its login service became ready")
		}
		time.Sleep(20 * time.Millisecond)
	}
	return fmt.Errorf("Client login service was not ready within %s", timeout)
}

func buildLauncherLoginScript(uin uint32, password []byte) []byte {
	script := fmt.Appendf(nil, "import __builtin__, sys\nfn = getattr(__builtin__, 'qqtLauncherLoginWhenReady', None)\nif fn is not None:\n    sys.%s = fn(%d, '", launcherLoginResultKey, uin)
	for _, value := range password {
		script = fmt.Appendf(script, "\\x%02x", value)
	}
	return fmt.Appendf(script, "')\nelif hasattr(__builtin__, 'qqtLauncherLogin'):\n    sys.%s = 4\nelse:\n    sys.%s = 1\n", launcherLoginResultKey, launcherLoginResultKey)
}

func buildGUIThreadLoginStub(page, wndProc, pythonEntry uintptr, resultAPI *pythonLoginResultAPI) []byte {
	stub := []byte{0x81, 0x7C, 0x24, 0x08}
	stub = binary.LittleEndian.AppendUint32(stub, uint32(directLoginWindowMessage)) // cmp [esp+8],message
	firstMismatch := len(stub)
	stub = append(stub, 0x75, 0)
	stub = append(stub, 0x81, 0x7C, 0x24, 0x0C)
	stub = binary.LittleEndian.AppendUint32(stub, uint32(directLoginWindowMagic)) // cmp [esp+12],magic
	secondMismatch := len(stub)
	stub = append(stub, 0x75, 0)
	stub = append(stub, 0x9C, 0x60) // pushfd; pushad
	stub = append(stub, 0x68)
	stub = binary.LittleEndian.AppendUint32(stub, uint32(page+0x200))
	stub = append(stub, 0xB8)
	stub = binary.LittleEndian.AppendUint32(stub, uint32(pythonEntry))
	stub = append(stub,
		0xFF, 0xD0, // call eax
		0x83, 0xC4, 0x04,
	)
	if resultAPI == nil {
		stub = append(stub, 0x40) // Python result 0 becomes success LRESULT 1.
	} else {
		stub = appendLoginResultDecode(stub, page+0x180, *resultAPI)
	}
	stub = append(stub,
		0x89, 0x44, 0x24, 0x1C, // replace saved eax before popad
		0x61, 0x9D, // popad; popfd
		0xC2, 0x10, 0x00, // return the translated Python status from WNDPROC
	)
	originalPath := len(stub)
	stub[firstMismatch+1] = byte(originalPath - (firstMismatch + 2))
	stub[secondMismatch+1] = byte(originalPath - (secondMismatch + 2))
	stub = append(stub, clientWindowProcedureSignature...)
	return appendRelativeJump(stub, page+uintptr(len(stub)), wndProc+uintptr(len(clientWindowProcedureSignature)))
}

func appendLoginResultDecode(stub []byte, key uintptr, api pythonLoginResultAPI) []byte {
	stub = append(stub, 0x85, 0xC0, 0x75, 0) // If Python raised, return zero.
	pythonError := len(stub) - 1
	stub = append(stub, 0x68) // push key
	stub = binary.LittleEndian.AppendUint32(stub, uint32(key))
	stub = append(stub, 0xB8) // PySys_GetObject returns a borrowed reference.
	stub = binary.LittleEndian.AppendUint32(stub, uint32(api.getObject))
	stub = append(stub, 0xFF, 0xD0, 0x83, 0xC4, 0x04, 0x85, 0xC0, 0x74, 0)
	missing := len(stub) - 1
	stub = append(stub, 0x50, 0xB8) // Push object, then call PyInt_AsLong.
	stub = binary.LittleEndian.AppendUint32(stub, uint32(api.asLong))
	stub = append(stub, 0xFF, 0xD0, 0x83, 0xC4, 0x04, 0xEB, 0x02)
	zero := len(stub)
	stub = append(stub, 0x31, 0xC0)
	stub[pythonError] = byte(zero - pythonError - 1)
	stub[missing] = byte(zero - missing - 1)
	return stub
}
