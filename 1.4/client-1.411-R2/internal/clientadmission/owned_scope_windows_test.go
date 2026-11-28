//go:build windows

package clientadmission

import (
	"bufio"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/windows"
)

func TestRuntimeAdmissionOwnScopeRequiresExactIdentity(t *testing.T) {
	path, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	pid := uint32(os.Getpid())
	handle := windows.CurrentProcess()
	created, err := handleCreated(handle)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name     string
		handle   windows.Handle
		pid      uint32
		created  uint64
		expected string
	}{
		{"no_handle", 0, pid, created, path},
		{"no_pid", handle, 0, created, path},
		{"wrong_pid", handle, pid + 1, created, path},
		{"no_creation", handle, pid, 0, path},
		{"wrong_creation", handle, pid, created + 1, path},
		{"no_path", handle, pid, created, ""},
		{"relative_path", handle, pid, created, "Client.exe"},
		{"wrong_path", handle, pid, created, filepath.Join(t.TempDir(), "other.exe")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := NewScanner().ScanProcess(context.Background(), tc.handle, tc.pid, tc.created, tc.expected)
			if r.Allowed() || r.Verdict != Incomplete || r.Images != 0 {
				t.Fatalf("invalid scope inspected modules or became clear: %+v", r)
			}
		})
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if r := NewScanner().ScanProcess(ctx, handle, pid, created, path); r.Allowed() || r.Images != 0 {
		t.Fatalf("cancelled scope became clear: %+v", r)
	}
	if got, err := windows.GetProcessId(handle); err != nil || got != pid {
		t.Fatalf("borrowed handle was closed: %d %v", got, err)
	}
}

func TestRuntimeAdmissionDefaultScopeIgnoresRestrictedNeighbour(t *testing.T) {
	fixtures := os.Getenv("QQT_ADMISSION_NATIVE_FIXTURES")
	if fixtures == "" {
		t.Skip("requires explicitly built inert native fixtures")
	}
	command := exec.Command(filepath.Join(fixtures, "ordinary64.exe"), filepath.Join(fixtures, "ordinary64.dll"))
	command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	pipe, err := command.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = command.Process.Kill(); _ = command.Wait() })
	if line, err := bufio.NewReader(pipe).ReadString('\n'); err != nil || strings.TrimSpace(line) != "ready" {
		t.Fatalf("inert neighbour was not ready: %q %v", line, err)
	}
	// A real loaded restricted fixture exists in a different process. The
	// default diagnostic must inspect only this test process, not the neighbour.
	r := NewScanner().Scan(context.Background())
	if !r.Allowed() || r.Processes != 1 || r.Images == 0 || len(r.ProcessIssues) != 0 {
		t.Fatalf("default scan escaped its own process: %+v", r)
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_INFORMATION|windows.PROCESS_VM_READ|windows.SYNCHRONIZE, false, uint32(command.Process.Pid))
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(h)
	birth, err := handleCreated(h)
	if err != nil {
		t.Fatal(err)
	}
	r = NewScanner().ScanProcess(context.Background(), h, uint32(command.Process.Pid), birth, filepath.Join(fixtures, "ordinary64.exe"))
	if r.Verdict != Denied || r.Reason != "epl_core_exports" || r.Processes != 1 {
		t.Fatalf("a restricted module actually loaded in the bound target was waived: %+v", r)
	}
	if got, err := windows.GetProcessId(h); err != nil || got != uint32(command.Process.Pid) {
		t.Fatalf("scanner closed a caller-owned handle: %d %v", got, err)
	}
	if err := command.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = command.Wait()
	r = NewScanner().ScanProcess(context.Background(), h, uint32(command.Process.Pid), birth, filepath.Join(fixtures, "ordinary64.exe"))
	if r.Verdict != Incomplete || r.Images != 0 {
		t.Fatalf("an exited target became an empty clean scan: %+v", r)
	}
}
