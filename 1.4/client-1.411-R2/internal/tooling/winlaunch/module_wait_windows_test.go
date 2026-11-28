package winlaunch

import (
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestWaitForModuleIntervalStopsWhenProcessExits(t *testing.T) {
	command := exec.Command("cmd.exe", "/c", "exit", "0")
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	process, err := syscall.OpenProcess(attachedProcessAccess, false, uint32(command.Process.Pid))
	if err != nil {
		_ = command.Process.Kill()
		_ = command.Wait()
		t.Fatal(err)
	}
	defer syscall.CloseHandle(process)
	if err := command.Wait(); err != nil {
		t.Fatal(err)
	}

	_, err = waitForModuleInterval(process, uint32(command.Process.Pid), "module-that-is-not-loaded.dll", 100*time.Millisecond, time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "exited with code") {
		t.Fatalf("waitForModuleInterval error = %v, want process-exit error", err)
	}
}
