//go:build windows

package launcherapp

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"qqtang/internal/clientadmission"
)

func TestClientAdmissionRejectsBeforeFilesNetworkOrLaunch(t *testing.T) {
	for _, verdict := range []clientadmission.Verdict{clientadmission.Denied, clientadmission.Incomplete, ""} {
		root := t.TempDir()
		called := 0
		manager := &Manager{root: root, admissionCheck: func(context.Context) clientadmission.Report {
			called++
			return clientadmission.Report{Verdict: verdict}
		}}
		if _, err := manager.StartNativeClient("invalid.example"); err == nil || err.Error() != (clientadmission.Report{Verdict: verdict}).Message() {
			t.Fatalf("unexpected gate error: %v", err)
		}
		expected := 1
		if verdict == clientadmission.Incomplete {
			expected = 3
		}
		if called != expected {
			t.Fatalf("gate called %d times", called)
		}
		entries, err := os.ReadDir(root)
		if err != nil || len(entries) != 1 || entries[0].Name() != "runtime" {
			t.Fatalf("denial wrote client files: %v %v", entries, err)
		}
	}
}

func TestClientAdmissionClearStillChecksOriginalResources(t *testing.T) {
	manager := &Manager{root: t.TempDir(), admissionCheck: func(context.Context) clientadmission.Report {
		return clientadmission.Report{Verdict: clientadmission.Clear}
	}}
	if _, err := manager.StartNativeClient("invalid.example"); err == nil || err.Error() == (clientadmission.Report{Verdict: clientadmission.Incomplete}).Message() {
		t.Fatalf("clear admission bypassed original resource check: %v", err)
	}
}

func TestClientAdmissionOwnedProcessHelper(t *testing.T) {
	if os.Getenv("QQT_ADMISSION_SYNTHETIC_CHILD") != "1" {
		return
	}
	time.Sleep(20 * time.Second)
	os.Exit(0)
}

func TestClientAdmissionRetainsExactHandleAndCreationIdentity(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	startChild := func() *exec.Cmd {
		child := exec.Command(executable, "-test.run=^TestClientAdmissionOwnedProcessHelper$")
		child.Env = append(os.Environ(), "QQT_ADMISSION_SYNTHETIC_CHILD=1")
		if err := child.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = child.Process.Kill(); _ = child.Wait() })
		return child
	}
	first, survivor := startChild(), startChild()
	game, err := openAdmissionGame(first.Process.Pid, executable, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(game.handle)
	if _, err := openAdmissionGame(first.Process.Pid, executable, game.created+1); err == nil {
		t.Fatal("accepted stale PID identity")
	}
	if _, err := openAdmissionGame(first.Process.Pid, filepath.Join(t.TempDir(), "other.exe"), game.created); err == nil {
		t.Fatal("accepted wrong executable")
	}
	if err := windows.TerminateProcess(game.handle, 0x51515401); err != nil {
		t.Fatal(err)
	}
	if result, err := windows.WaitForSingleObject(game.handle, 3000); err != nil || result != windows.WAIT_OBJECT_0 {
		t.Fatalf("owned child did not exit: %d %v", result, err)
	}
	if game.alive() || !processAlive(survivor.Process.Pid) {
		t.Fatal("denial affected the wrong instance")
	}
}

func TestClientAdmissionRetriesTransientFailure(t *testing.T) {
	calls := 0
	manager := &Manager{root: t.TempDir(), admissionCheck: func(context.Context) clientadmission.Report {
		calls++
		if calls == 1 {
			return clientadmission.Report{Verdict: clientadmission.Incomplete, Reason: "process_snapshot_unavailable"}
		}
		return clientadmission.Report{Verdict: clientadmission.Clear}
	}}
	if err := manager.checkClientAdmission(); err != nil || calls != 2 {
		t.Fatalf("retry calls=%d err=%v", calls, err)
	}
}
