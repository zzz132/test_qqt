//go:build windows

package playerdiagnostics

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
)

// StartAutomaticWatch is called while the new client's main thread is still
// suspended. The helper acknowledges its event hooks before gameplay starts.
// Empty identity keeps development/older builds compatible; release packaging
// supplies the identity of the exact independently built helper.
func StartAutomaticWatch(clientExecutable string, pid uint32, expectedSHA256 string, expectedSize int64) error {
	if expectedSHA256 == "" && expectedSize == 0 {
		return nil
	}
	root, err := ResolveRoot(clientExecutable)
	if err != nil {
		return err
	}
	clientPath := filepath.Join(root, "runtime", "client-patched", "Client.exe")
	absolute, err := filepath.Abs(clientExecutable)
	if err != nil || !strings.EqualFold(filepath.Clean(absolute), clientPath) {
		return fmt.Errorf("automatic diagnostics requires the installation's Client.exe")
	}
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, pid)
	if err != nil {
		return fmt.Errorf("open diagnostic target: %w", err)
	}
	defer windows.CloseHandle(handle)
	actual, err := processPath(handle)
	if err != nil || !strings.EqualFold(filepath.Clean(actual), clientPath) {
		return fmt.Errorf("diagnostic target executable mismatch")
	}
	var created, exited, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(handle, &created, &exited, &kernel, &user); err != nil {
		return fmt.Errorf("read diagnostic target birth: %w", err)
	}
	birth := uint64(created.HighDateTime)<<32 | uint64(created.LowDateTime)
	helper := filepath.Join(root, "runtime", "bin", "qqt-player-log-export.exe")
	pinned, err := pinDiagnosticHelper(helper, expectedSHA256, expectedSize)
	if err != nil {
		return err
	}
	defer pinned.Close()
	var nonce [18]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return err
	}
	eventName := fmt.Sprintf("Local\\QQTangPlayerLogs-%d-%x", pid, nonce)
	eventText, err := windows.UTF16PtrFromString(eventName)
	if err != nil {
		return err
	}
	event, err := windows.CreateEvent(nil, 1, 0, eventText)
	if err != nil {
		return fmt.Errorf("create diagnostic readiness event: %w", err)
	}
	defer windows.CloseHandle(event)
	command := exec.Command(helper, "-root", root, "-watch-pid", strconv.FormatUint(uint64(pid), 10),
		"-watch-created", strconv.FormatUint(birth, 10), "-watch-ready-event", eventName)
	command.Dir = root
	command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	if err := command.Start(); err != nil {
		return fmt.Errorf("start diagnostic helper: %w", err)
	}
	go func() { _ = command.Wait() }()
	wait, err := windows.WaitForSingleObject(event, 2000)
	if err != nil || wait != windows.WAIT_OBJECT_0 {
		return fmt.Errorf("diagnostic helper did not acknowledge readiness (wait=%d, error=%v)", wait, err)
	}
	return nil
}

// Deny write/delete sharing until CreateProcess has loaded the checked image.
func pinDiagnosticHelper(path, expectedSHA256 string, expectedSize int64) (*os.File, error) {
	digest, err := hex.DecodeString(expectedSHA256)
	if err != nil || len(digest) != sha256.Size || expectedSize <= 0 || expectedSize > 64<<20 {
		return nil, fmt.Errorf("invalid embedded diagnostic helper identity")
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	handle, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil,
		windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, fmt.Errorf("open bundled diagnostic helper: %w", err)
	}
	file := os.NewFile(uintptr(handle), path)
	failed := true
	defer func() {
		if failed {
			_ = file.Close()
		}
	}()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != expectedSize {
		return nil, fmt.Errorf("bundled diagnostic helper size/type mismatch")
	}
	hash := sha256.New()
	if _, err := io.Copy(hash, io.LimitReader(file, expectedSize+1)); err != nil {
		return nil, fmt.Errorf("hash bundled diagnostic helper: %w", err)
	}
	if !strings.EqualFold(hex.EncodeToString(hash.Sum(nil)), expectedSHA256) {
		return nil, fmt.Errorf("bundled diagnostic helper SHA256 mismatch")
	}
	failed = false
	return file, nil
}
