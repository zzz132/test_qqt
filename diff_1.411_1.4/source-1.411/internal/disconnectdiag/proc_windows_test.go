//go:build windows

package disconnectdiag

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestMain(m *testing.M) {
	if code := os.Getenv("QQT_DISCONNECT_WATCH_CHILD_EXIT"); code != "" {
		if delay := os.Getenv("QQT_DISCONNECT_WATCH_CHILD_DELAY_MS"); delay != "" {
			if ms, err := strconv.Atoi(delay); err == nil {
				time.Sleep(time.Duration(ms) * time.Millisecond)
			}
		}
		value, err := strconv.ParseUint(code, 0, 32)
		if err != nil {
			os.Exit(2)
		}
		os.Exit(int(value))
	}
	os.Exit(m.Run())
}

func copySyntheticClient(t *testing.T) (root, client string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	root = t.TempDir()
	dir := filepath.Join(root, "runtime", "client-patched")
	if err = os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	client = filepath.Join(dir, "Client.exe")
	if err = os.WriteFile(client, data, 0700); err != nil {
		t.Fatal(err)
	}
	return root, client
}

func startSynthetic(t *testing.T, client, code string) *exec.Cmd {
	t.Helper()
	cmd := exec.Command(client)
	cmd.Env = append(os.Environ(), "QQT_DISCONNECT_WATCH_CHILD_EXIT="+code, "QQT_DISCONNECT_WATCH_CHILD_DELAY_MS=700")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_, _ = cmd.Process.Wait()
	})
	return cmd
}

func TestSyntheticClientExitCodeAndHandleLifecycle(t *testing.T) {
	_, clientPath := copySyntheticClient(t)
	cmd := startSynthetic(t, clientPath, "7")
	var target Target
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		target, _ = attach(Candidate{PID: uint32(cmd.Process.Pid)}, clientPath)
		if target != nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if target == nil {
		t.Fatal("could not attach to synthetic Client.exe")
	}
	proc, ok := target.(*winProcess)
	if !ok {
		t.Fatalf("unexpected target type %T", target)
	}
	if proc.id.Created == 0 || proc.id.PID != uint32(cmd.Process.Pid) {
		t.Fatalf("identity = %+v", proc.id)
	}
	code, err := waitExit(proc, 3*time.Second)
	if err != nil || code != 7 {
		t.Fatalf("exit code = %d err=%v", code, err)
	}
	proc.Close()
	if !proc.closed() {
		t.Fatal("handle was not released")
	}
	if err := windows.GetExitCodeProcess(proc.handle, new(uint32)); err == nil {
		t.Fatal("closed handle still queryable")
	}
	_ = cmd.Wait()
}

func TestSyntheticPathMismatchRejected(t *testing.T) {
	_, expected := copySyntheticClient(t)
	otherRoot := t.TempDir()
	other := filepath.Join(otherRoot, "Client.exe")
	exe, _ := os.Executable()
	data, _ := os.ReadFile(exe)
	os.WriteFile(other, data, 0700)
	cmd := startSynthetic(t, other, "0")
	target, err := attach(Candidate{PID: uint32(cmd.Process.Pid)}, expected)
	if target != nil || err == nil {
		t.Fatalf("path mismatch accepted: %v", err)
		target.Close()
	}
	_ = cmd.Wait()
}

func waitExit(proc *winProcess, timeout time.Duration) (uint32, error) {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		exited, code, err := proc.Poll()
		if err != nil {
			return 0, err
		}
		if exited {
			return code, nil
		}
		time.Sleep(20 * time.Millisecond)
	}
	return 0, os.ErrDeadlineExceeded
}
