package winlaunch

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"syscall"
	"time"
	"unsafe"
)

// All target application threads are quiesced from this separate helper.
// No target CRT/loader/observer code is called while its threads are suspended.
func suspendShopClientThreads(pid uint32) (func() error, error) {
	if pid == 0 || pid == uint32(os.Getpid()) {
		return nil, fmt.Errorf("invalid shop client process")
	}
	held := map[uint32]syscall.Handle{}
	resume := func() error {
		var failures []error
		for id, h := range held {
			value, _, err := procResumeThread.Call(uintptr(h))
			if uint32(value) == ^uint32(0) {
				failures = append(failures, fmt.Errorf("resume shop client thread %d: %v", id, err))
			}
			syscall.CloseHandle(h)
			delete(held, id)
		}
		return errors.Join(failures...)
	}
	getOwner := kernel32.NewProc("GetProcessIdOfThread")
	abort := func(err error) (func() error, error) { return nil, errors.Join(err, resume()) }
	for pass := 0; pass < 4; pass++ {
		ids, err := shopProcessThreadIDs(pid)
		if err != nil {
			return abort(err)
		}
		added := 0
		for _, id := range ids {
			if _, ok := held[id]; ok {
				continue
			}
			h, _, openErr := procOpenThread.Call(0x0002|0x0040, 0, uintptr(id))
			if h == 0 {
				return abort(fmt.Errorf("open shop client thread %d: %v", id, openErr))
			}
			owner, _, _ := getOwner.Call(h)
			if uint32(owner) != pid {
				syscall.CloseHandle(syscall.Handle(h))
				return abort(fmt.Errorf("shop thread ownership changed"))
			}
			previous, _, suspendErr := procSuspendThread.Call(h)
			if uint32(previous) == ^uint32(0) {
				syscall.CloseHandle(syscall.Handle(h))
				return abort(fmt.Errorf("suspend shop client thread %d: %v", id, suspendErr))
			}
			held[id] = syscall.Handle(h)
			added++
		}
		if added == 0 && len(held) > 0 {
			return resume, nil
		}
	}
	return abort(fmt.Errorf("shop client threads did not stabilize"))
}

func shopProcessThreadIDs(pid uint32) ([]uint32, error) {
	snapshot, _, snapshotErr := procCreateToolhelp32.Call(4, 0)
	if snapshot == 0 || snapshot == ^uintptr(0) {
		return nil, fmt.Errorf("snapshot shop threads: %v", snapshotErr)
	}
	defer syscall.CloseHandle(syscall.Handle(snapshot))
	entry := threadEntry32{Size: uint32(unsafe.Sizeof(threadEntry32{}))}
	ok, _, firstErr := procThread32First.Call(snapshot, uintptr(unsafe.Pointer(&entry)))
	if ok == 0 {
		return nil, fmt.Errorf("enumerate shop threads: %v", firstErr)
	}
	var ids []uint32
	for {
		if entry.OwnerProcessID == pid {
			ids = append(ids, entry.ThreadID)
		}
		entry.Size = uint32(unsafe.Sizeof(threadEntry32{}))
		var nextErr error
		ok, _, nextErr = procThread32Next.Call(snapshot, uintptr(unsafe.Pointer(&entry)))
		if ok == 0 {
			if nextErr != syscall.Errno(18) { // ERROR_NO_MORE_FILES only.
				return nil, fmt.Errorf("enumerate remaining shop threads: %v", nextErr)
			}
			break
		}
	}
	return ids, nil
}

func installShopFramerSafely(process syscall.Handle, pid uint32, target uintptr, timeout time.Duration) (resultErr error) {
	base, err := waitForModule(process, pid, "NetCenter.dll", timeout)
	if err != nil {
		return err
	}
	entry := base + 0x1e4c
	patch := []byte{0xe9, 0, 0, 0, 0}
	binary.LittleEndian.PutUint32(patch[1:], uint32(target-(entry+5)))
	before, ok := readRemote(process, entry, 5)
	if !ok || len(before) != 5 || before[0] != 0xe9 {
		return fmt.Errorf("shop framer thunk changed")
	}
	if bytes.Equal(before, patch) {
		return nil
	}
	if entry+5+uintptr(int64(int32(binary.LittleEndian.Uint32(before[1:])))) != base+0xba3f {
		return fmt.Errorf("shop framer target changed")
	}
	resume, err := suspendShopClientThreads(pid)
	if err != nil {
		return err
	}
	mutated := false
	defer func() {
		if resultErr != nil && mutated {
			// This handle includes PROCESS_TERMINATE. Never resume an image
			// after an uncertain write, page restoration, cache flush or readback.
			if exitErr := terminateShopStartup(process); exitErr != nil {
				resultErr = errors.Join(resultErr, exitErr)
				return // Keep its threads quiescent if termination was not confirmed.
			}
		}
		if resumeErr := resume(); resumeErr != nil {
			resultErr = errors.Join(resultErr, resumeErr)
			resultErr = errors.Join(resultErr, terminateShopStartup(process))
		}
	}()
	current, ok := readRemote(process, entry, 5)
	if !ok || !bytes.Equal(current, before) {
		return fmt.Errorf("shop framer changed while quiescing")
	}
	var oldProtect uint32
	protected, _, protectErr := procVirtualProtectEx.Call(uintptr(process), entry, 5, pageExecuteReadWrite, uintptr(unsafe.Pointer(&oldProtect)))
	if protected == 0 {
		return fmt.Errorf("protect shop framer: %v", protectErr)
	}
	mutated = true
	writeErr := writeRemote(process, entry, patch)
	var ignored uint32
	restored, _, restoreErr := procVirtualProtectEx.Call(uintptr(process), entry, 5, uintptr(oldProtect), uintptr(unsafe.Pointer(&ignored)))
	if writeErr != nil || restored == 0 {
		return errors.Join(writeErr, fmt.Errorf("restore shop framer protection: %v", restoreErr))
	}
	flushed, _, flushErr := procFlushInstruction.Call(uintptr(process), entry, 5)
	if flushed == 0 {
		return fmt.Errorf("flush shop framer instructions: %v", flushErr)
	}
	after, ok := readRemote(process, entry, 5)
	if !ok || !bytes.Equal(after, patch) {
		return fmt.Errorf("shop framer write verification failed")
	}
	return nil
}

func terminateShopStartup(process syscall.Handle) error {
	status, _, _ := procWaitForSingle.Call(uintptr(process), 0)
	if status == waitObject0 {
		return nil
	}
	if err := syscall.TerminateProcess(process, 1); err != nil {
		return fmt.Errorf("terminate incomplete shop startup: %w", err)
	}
	status, _, err := procWaitForSingle.Call(uintptr(process), 5000)
	if status != waitObject0 {
		return fmt.Errorf("confirm incomplete shop startup exit: status=%x error=%v", status, err)
	}
	return nil
}
