//go:build windows

package disconnectdiag

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	// Query-only plus synchronization. No VM_READ, no VM_WRITE, no injection.
	processAccess = windows.PROCESS_QUERY_LIMITED_INFORMATION | windows.SYNCHRONIZE
	maxCandidates = 256
)

type winProcess struct {
	handle windows.Handle
	id     Identity
}

func discoverClientProcesses() ([]Candidate, error) {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(snapshot)
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	err = windows.Process32First(snapshot, &entry)
	var out []Candidate
	for i := 0; err == nil; i++ {
		if i > 65536 {
			return nil, errors.New("process snapshot iteration limit")
		}
		if strings.EqualFold(windows.UTF16ToString(entry.ExeFile[:]), "Client.exe") {
			if len(out) >= maxCandidates {
				return nil, errors.New("too many Client.exe candidates")
			}
			out = append(out, Candidate{PID: entry.ProcessID})
		}
		err = windows.Process32Next(snapshot, &entry)
	}
	if err != nil && err != windows.ERROR_NO_MORE_FILES {
		return nil, err
	}
	return out, nil
}

func attach(candidate Candidate, expected string) (Target, error) {
	handle, err := windows.OpenProcess(processAccess, false, candidate.PID)
	if err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			_ = windows.CloseHandle(handle)
		}
	}()
	path, err := processImagePath(handle)
	if err != nil {
		return nil, err
	}
	if !samePath(path, expected) {
		return nil, errPathMismatch
	}
	var creation, exit, kernel, user windows.Filetime
	if err = windows.GetProcessTimes(handle, &creation, &exit, &kernel, &user); err != nil {
		return nil, err
	}
	id := Identity{PID: candidate.PID, Created: filetimeValue(creation)}
	if id.Created == 0 {
		return nil, errors.New("process creation time unavailable")
	}
	ok = true
	return &winProcess{handle: handle, id: id}, nil
}

func processImagePath(handle windows.Handle) (string, error) {
	buf := make([]uint16, 32768)
	size := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(handle, 0, &buf[0], &size); err != nil {
		return "", err
	}
	if size == 0 {
		return "", errors.New("empty process image path")
	}
	return stripLongPathPrefix(windows.UTF16ToString(buf[:size])), nil
}

func filetimeValue(t windows.Filetime) uint64 {
	return uint64(t.HighDateTime)<<32 | uint64(t.LowDateTime)
}

func samePath(a, b string) bool {
	aa, err := filepath.Abs(stripLongPathPrefix(a))
	if err != nil {
		return false
	}
	bb, err := filepath.Abs(stripLongPathPrefix(b))
	if err != nil {
		return false
	}
	return strings.EqualFold(filepath.Clean(aa), filepath.Clean(bb))
}

func (p *winProcess) Identity() Identity { return p.id }

func (p *winProcess) Poll() (bool, uint32, error) {
	if p == nil || p.handle == 0 {
		return false, 0, errHandleInvalid
	}
	event, err := windows.WaitForSingleObject(p.handle, 0)
	if err != nil {
		return false, 0, err
	}
	switch event {
	case uint32(windows.WAIT_TIMEOUT):
		return false, 0, nil
	case uint32(windows.WAIT_OBJECT_0):
		var code uint32
		if err := windows.GetExitCodeProcess(p.handle, &code); err != nil {
			return true, 0, fmt.Errorf("exit code unavailable: %w", err)
		}
		return true, code, nil
	case uint32(windows.WAIT_FAILED):
		return false, 0, errHandleInvalid
	default:
		return false, 0, fmt.Errorf("unexpected wait state %#x", event)
	}
}

func (p *winProcess) Close() {
	if p == nil || p.handle == 0 {
		return
	}
	_ = windows.CloseHandle(p.handle)
	p.handle = 0
}

func (p *winProcess) closed() bool { return p.handle == 0 }

// waitTimeout is used by tests; production polling uses a zero-timeout wait.
func waitTimeout(handle windows.Handle, d time.Duration) uint32 {
	event, _ := windows.WaitForSingleObject(handle, uint32(d/time.Millisecond))
	return event
}
