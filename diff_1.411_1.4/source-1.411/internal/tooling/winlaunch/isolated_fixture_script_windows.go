package winlaunch

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

// InvokeIsolatedFixtureScript is a test-only GUI-thread entry. It requires a
// PID-specific fixture marker, the exact copied executable path/hash, and a
// script inside that fixture. It does not search for or choose an existing
// game process. Python's pending-call queue executes on the main interpreter
// thread; this tool does not replace the game's window procedure.
func InvokeIsolatedFixtureScript(pid uint32, fixture, scriptPath string) error {
	root, err := filepath.Abs(fixture)
	if err != nil {
		return err
	}
	var marker struct {
		PID        uint32 `json:"pid"`
		Executable string `json:"executable"`
		SHA256     string `json:"sha256"`
	}
	data, err := os.ReadFile(filepath.Join(root, ".qqt-isolated-ui-fixture.json"))
	if err != nil {
		return fmt.Errorf("isolated fixture marker required: %w", err)
	}
	if err = json.Unmarshal(data, &marker); err != nil || marker.PID != pid || pid == 0 {
		return fmt.Errorf("fixture PID does not match the explicitly supplied process")
	}
	executable, err := filepath.Abs(marker.Executable)
	if err != nil || !fixtureChild(root, executable) || !strings.EqualFold(filepath.Base(executable), "Client.exe") {
		return fmt.Errorf("fixture executable must be Client.exe inside the isolated root")
	}
	scriptFile, err := filepath.Abs(scriptPath)
	if err != nil || !fixtureChild(root, scriptFile) {
		return fmt.Errorf("script must stay inside the isolated fixture")
	}
	process, err := syscall.OpenProcess(readOnlyProcessAccess, false, pid)
	if err != nil {
		return err
	}
	buffer := make([]uint16, 32768)
	length, _, pathErr := procGetModuleFileNameEx.Call(uintptr(process), 0, uintptr(unsafe.Pointer(&buffer[0])), uintptr(len(buffer)))
	syscall.CloseHandle(process)
	if length == 0 {
		return fmt.Errorf("read isolated process executable: %w", pathErr)
	}
	actualPath, err := filepath.Abs(syscall.UTF16ToString(buffer[:length]))
	if err != nil || !strings.EqualFold(actualPath, executable) {
		return fmt.Errorf("process executable differs from the fixture copy; refusing attachment")
	}
	binary, err := os.ReadFile(executable)
	if err != nil {
		return err
	}
	digest := sha256.Sum256(binary)
	if marker.SHA256 != hex.EncodeToString(digest[:]) {
		return fmt.Errorf("fixture executable hash differs from its marker")
	}
	script, err := os.ReadFile(scriptFile)
	if err != nil {
		return err
	}
	defer clear(script)
	return invokeFixturePendingScript(pid, script)
}

func fixtureChild(root, target string) bool {
	relative, err := filepath.Rel(root, target)
	return err == nil && relative != "." && filepath.IsLocal(relative)
}

// Python 2.3's pending-call queue executes on the interpreter's main thread.
// The worker only enqueues; it never runs UI/Python code on a new thread.
// Test pages remain allocated until this disposable client exits, including
// on timeout, because completion flags cannot prove a callback has returned.
func invokeFixturePendingScript(pid uint32, script []byte) error {
	if len(script) == 0 || len(script) > 0xbff {
		return fmt.Errorf("fixture script is too long")
	}
	process, err := syscall.OpenProcess(attachedProcessAccess|processCreateThread, false, pid)
	if err != nil {
		return err
	}
	defer syscall.CloseHandle(process)
	pending, err := findRemoteExport(process, pid, "python23.dll", "Py_AddPendingCall", time.Second, 0)
	if err != nil {
		return err
	}
	python, err := findRemoteExport(process, pid, "python23.dll", "PyRun_String", time.Second, 0)
	if err != nil {
		return err
	}
	globals, err := findRemoteExport(process, pid, "python23.dll", "PyEval_GetGlobals", time.Second, 0)
	if err != nil {
		return err
	}
	none, err := findRemoteExport(process, pid, "python23.dll", "_Py_NoneStruct", time.Second, 0)
	if err != nil {
		return err
	}
	errorFetch, err := findRemoteExport(process, pid, "python23.dll", "PyErr_Fetch", time.Second, 0)
	if err != nil {
		return err
	}
	objectString, err := findRemoteExport(process, pid, "python23.dll", "PyObject_Str", time.Second, 0)
	if err != nil {
		return err
	}
	stringBytes, err := findRemoteExport(process, pid, "python23.dll", "PyString_AsString", time.Second, 0)
	if err != nil {
		return err
	}
	threadID, err := findRemoteExport(process, pid, "kernel32.dll", "GetCurrentThreadId", time.Second, 0)
	if err != nil {
		return err
	}
	page, _, allocationErr := procVirtualAllocEx.Call(uintptr(process), 0, 0x1000, memReserve|memCommit, pageExecuteReadWrite)
	if page == 0 || page > 0xffffffff {
		return fmt.Errorf("allocate isolated pending-call page: %v", allocationErr)
	}
	worker := []byte{0x6a, 0x00, 0x68}
	worker = binary.LittleEndian.AppendUint32(worker, uint32(page+0x100))
	worker = append(worker, 0xb8)
	worker = binary.LittleEndian.AppendUint32(worker, uint32(pending))
	worker = append(worker, 0xff, 0xd0, 0x83, 0xc4, 0x08, 0xc2, 0x04, 0x00)
	callback := []byte{0x9c, 0x60, 0xb8}
	callback = binary.LittleEndian.AppendUint32(callback, uint32(threadID))
	callback = append(callback, 0xff, 0xd0, 0xa3)
	callback = binary.LittleEndian.AppendUint32(callback, uint32(page+0x1f8))
	callback = append(callback, 0xb8)
	callback = binary.LittleEndian.AppendUint32(callback, uint32(globals))
	callback = append(callback, 0xff, 0xd0, 0x89, 0xc3, 0x85, 0xdb, 0x0f, 0x84, 0, 0, 0, 0)
	noGlobalsJump := len(callback) - 4
	callback = append(callback, 0x53, 0x53, 0x68)
	callback = binary.LittleEndian.AppendUint32(callback, 257) // Py_file_input
	callback = append(callback, 0x68)
	callback = binary.LittleEndian.AppendUint32(callback, uint32(page+0x400))
	callback = append(callback, 0xb8)
	callback = binary.LittleEndian.AppendUint32(callback, uint32(python))
	callback = append(callback, 0xff, 0xd0, 0x83, 0xc4, 0x10, 0x85, 0xc0, 0x74, 0)
	failJump := len(callback) - 1
	// Py_file_input returns a new reference to None. Verify the exact object
	// before applying Py_DECREF's non-zero-reference fast path (no deallocator).
	callback = append(callback, 0x3d)
	callback = binary.LittleEndian.AppendUint32(callback, uint32(none))
	callback = append(callback, 0x75, 0)
	notNoneJump := len(callback) - 1
	callback = append(callback, 0xff, 0x08, 0x31, 0xc0, 0xeb, 0)
	successJump := len(callback) - 1
	callback[failJump] = byte(len(callback) - failJump - 1)
	callback[notNoneJump] = byte(len(callback) - notNoneJump - 1)
	// Capture and clear any exception in this disposable fixture, so the
	// original interpreter does not inherit the diagnostic's failed script.
	for _, address := range []uintptr{page + 0x210, page + 0x20c, page + 0x208} {
		callback = append(callback, 0x68)
		callback = binary.LittleEndian.AppendUint32(callback, uint32(address))
	}
	callback = append(callback, 0xb8)
	callback = binary.LittleEndian.AppendUint32(callback, uint32(errorFetch))
	callback = append(callback, 0xff, 0xd0, 0x83, 0xc4, 0x0c, 0xa1)
	callback = binary.LittleEndian.AppendUint32(callback, uint32(page+0x20c))
	callback = append(callback, 0x85, 0xc0, 0x74, 0)
	noExceptionJump := len(callback) - 1
	callback = append(callback, 0x50, 0xb8)
	callback = binary.LittleEndian.AppendUint32(callback, uint32(objectString))
	callback = append(callback, 0xff, 0xd0, 0x83, 0xc4, 0x04, 0x85, 0xc0, 0x74, 0)
	noStringJump := len(callback) - 1
	callback = append(callback, 0x50, 0xb8)
	callback = binary.LittleEndian.AppendUint32(callback, uint32(stringBytes))
	callback = append(callback, 0xff, 0xd0, 0x83, 0xc4, 0x04, 0xa3)
	callback = binary.LittleEndian.AppendUint32(callback, uint32(page+0x214))
	callback[noExceptionJump] = byte(len(callback) - noExceptionJump - 1)
	callback[noStringJump] = byte(len(callback) - noStringJump - 1)
	callback = append(callback, 0xb8)
	callback = binary.LittleEndian.AppendUint32(callback, 0xffffffff)
	callback = append(callback, 0xeb, 0)
	failedJump := len(callback) - 1
	binary.LittleEndian.PutUint32(callback[noGlobalsJump:noGlobalsJump+4], uint32(len(callback)-noGlobalsJump-4))
	callback = append(callback, 0xb8)
	callback = binary.LittleEndian.AppendUint32(callback, 0xfffffffe)
	callback[successJump] = byte(len(callback) - successJump - 1)
	callback[failedJump] = byte(len(callback) - failedJump - 1)
	callback = append(callback, 0xa3)
	callback = binary.LittleEndian.AppendUint32(callback, uint32(page+0x1f4))
	callback = append(callback, 0xc7, 0x05)
	callback = binary.LittleEndian.AppendUint32(callback, uint32(page+0x1f0))
	callback = binary.LittleEndian.AppendUint32(callback, 1)
	callback = append(callback, 0x61, 0x9d, 0x31, 0xc0, 0xc3)
	if len(callback) > 0xf0 {
		return fmt.Errorf("isolated callback overlaps its completion fields")
	}
	payload := make([]byte, 0x400+len(script)+1)
	copy(payload, worker)
	copy(payload[0x100:], callback)
	copy(payload[0x400:], script)
	if err := writeRemote(process, page, payload); err != nil {
		return err
	}
	procFlushInstruction.Call(uintptr(process), page, 0x200)
	queued, err := remoteCallOne(process, page, 0, 5*time.Second)
	if err != nil || queued != 0 {
		return fmt.Errorf("isolated pending call not queued (%08X): %v", queued, err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		values, ok := readRemote(process, page+0x1f0, 12)
		if ok && binary.LittleEndian.Uint32(values[:4]) == 1 {
			result := binary.LittleEndian.Uint32(values[4:8])
			fmt.Printf("isolated interpreter callback thread=%d status=%08X\n", binary.LittleEndian.Uint32(values[8:12]), result)
			if result != 0 {
				extra := ""
				if pointer, readable := readRemote(process, page+0x214, 4); readable {
					address := uintptr(binary.LittleEndian.Uint32(pointer))
					if address != 0 {
						if bytes, found := readRemote(process, address, 512); found {
							extra = string(bytes)
							if end := strings.IndexByte(extra, 0); end >= 0 {
								extra = extra[:end]
							}
						}
					}
				}
				return fmt.Errorf("isolated Python script failed (%08X): %s", result, extra)
			}
			return nil
		}
		time.Sleep(20 * time.Millisecond)
	}
	return fmt.Errorf("isolated interpreter pending callback timed out")
}
