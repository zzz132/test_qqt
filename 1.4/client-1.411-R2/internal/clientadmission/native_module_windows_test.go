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

func TestRuntimeAdmissionNativeModuleEnumeration(t *testing.T) {
	fixtures := os.Getenv("QQT_ADMISSION_NATIVE_FIXTURES")
	if fixtures == "" {
		t.Skip("requires explicitly built inert native fixtures; not original samples")
	}
	for _, arch := range []string{"32", "64"} {
		t.Run("inert_"+arch+"_bit", func(t *testing.T) {
			dll := filepath.Join(fixtures, "ordinary"+arch+".dll")
			command := exec.Command(filepath.Join(fixtures, "ordinary"+arch+".exe"), dll)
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
				t.Fatalf("fixture not ready: %q %v", line, err)
			}
			h, err := windows.OpenProcess(windows.PROCESS_QUERY_INFORMATION|windows.PROCESS_VM_READ|windows.SYNCHRONIZE, false, uint32(command.Process.Pid))
			if err != nil {
				t.Fatal(err)
			}
			defer windows.CloseHandle(h)
			paths, err := imagePaths(uint32(command.Process.Pid), h)
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, path := range paths {
				found = found || strings.EqualFold(filepath.Clean(path), filepath.Clean(dll))
			}
			if !found {
				t.Fatal("real Windows module enumeration missed the renamed fixture")
			}
			// Only this owned DLL is a detector input; system-module paths above are metadata only.
			r := NewScanner().scan(context.Background(), []processImages{{[]string{dll}, func() bool { return processRunning(h) }}}, nil)
			if r.Verdict != Denied || r.Reason != "epl_core_exports" {
				t.Fatalf("%+v", r)
			}
		})
	}
}
