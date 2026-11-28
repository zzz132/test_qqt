package winlaunch

import (
	"fmt"
	"syscall"
	"time"

	"qqtang/internal/accountauth"
)

// InstallAdventureSession is called only for the launcher's freshly owned
// client PID, before delivering native SSO success. The material stays in
// private memory and is explicitly cleared in both processes on return.
func InstallAdventureSession(pid uint32, uin uint32, key []byte, timeout time.Duration) error {
	material, err := adventureSessionMaterial(uin, key)
	if err != nil {
		return err
	}
	defer clear(material)
	if pid == 0 || timeout <= 0 {
		return fmt.Errorf("invalid adventure session client or timeout")
	}
	process, err := syscall.OpenProcess(attachedProcessAccess|processCreateThread, false, pid)
	if err != nil {
		return fmt.Errorf("open adventure session client: %w", err)
	}
	defer syscall.CloseHandle(process)
	// The setter loads missing modules from the executable's absolute directory.
	// Waiting here for QQTSection could wait for the SSO success we have not yet
	// delivered, because the original factory loads that component dynamically.
	// LLVM/MinGW and MSVC decorate this stdcall export with its argument size.
	method, err := findRemoteExport(process, pid, "qqtfeatures.pyd", "QqtInstallAdventureSession@4", timeout, 0)
	if err != nil {
		method, err = findRemoteExport(process, pid, "qqtfeatures.pyd", "_QqtInstallAdventureSession@4", timeout, 0)
	}
	if err != nil {
		method, err = findRemoteExport(process, pid, "qqtfeatures.pyd", "QqtInstallAdventureSession", timeout, 0)
	}
	if err != nil {
		return fmt.Errorf("client lacks the authenticated adventure adapter: %w", err)
	}
	page, _, allocErr := procVirtualAllocEx.Call(uintptr(process), 0, 4096, memReserve|memCommit, 0x04) // PAGE_READWRITE, never executable
	if page == 0 || page > 0xffffffff {
		return fmt.Errorf("allocate private adventure session bridge: %v", allocErr)
	}
	completed := true
	defer func() {
		// On a timeout keep the now-zero page mapped: the remote thread could
		// still access its argument. Never free memory underneath that thread.
		_ = writeRemote(process, page, make([]byte, len(material)))
		if completed {
			procVirtualFreeEx.Call(uintptr(process), page, 0, memRelease)
		}
	}()
	if err := writeRemote(process, page, material); err != nil {
		return fmt.Errorf("write private adventure session bridge: %w", err)
	}
	status, err := remoteCallOne(process, method, page, timeout)
	if err != nil {
		completed = false
		return fmt.Errorf("activate adventure transport: %w", err)
	}
	if status != 1 {
		return fmt.Errorf("client adventure signatures or session activation were rejected")
	}
	return nil
}

func adventureSessionMaterial(uin uint32, key []byte) ([]byte, error) {
	return accountauth.AdventureSessionMaterial(uin, key)
}
