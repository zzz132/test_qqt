//go:build windows

package launcherapp

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

// startInspectionFlushProcess launches the hidden self core action that uploads
// the diagnostic queue. It is best-effort: a missing executable or a start
// failure leaves the event queued and does not affect the caller.
func startInspectionFlushProcess(root string) {
	core := filepath.Join(root, "runtime", "bin", "qqt-launcher-core.exe")
	if info, err := os.Stat(core); err != nil || info.IsDir() {
		return
	}
	logs := filepath.Join(root, "runtime", "logs")
	if err := os.MkdirAll(logs, 0o755); err != nil {
		return
	}
	output, err := os.OpenFile(filepath.Join(logs, "inspection-report-upload.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	defer output.Close()
	command := exec.Command(core, "-root", root, "-action", "flush-inspection-reports")
	command.Dir = root
	command.Stdout, command.Stderr = output, output
	command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	if err := command.Start(); err != nil {
		return
	}
	_ = command.Process.Release()
}
