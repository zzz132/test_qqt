//go:build windows

package clientadmission

import (
	"errors"
	"golang.org/x/sys/windows"
	"os"
	"os/exec"
	"testing"
)

func TestRuntimeAdmissionNativePathFallback(t *testing.T) {
	for _, tc := range []struct {
		name                   string
		first, native, resolve error
		fallback, allowed      bool
	}{
		{"win32 path", nil, nil, nil, false, true},
		{"native path translation", windows.ERROR_GEN_FAILURE, nil, nil, true, true},
		{"access denied", windows.ERROR_ACCESS_DENIED, nil, nil, false, false},
		{"native query failed", windows.ERROR_GEN_FAILURE, windows.ERROR_ACCESS_DENIED, nil, true, false},
		{"unmapped device", windows.ERROR_GEN_FAILURE, nil, errors.New("unmapped"), true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			path, err := processImagePath(func(native bool) (string, error) {
				calls++
				if native {
					return `\Device\HarddiskVolume1\normal.exe`, tc.native
				}
				return `C:\normal.exe`, tc.first
			}, func(path string) (string, error) {
				if path != `\Device\HarddiskVolume1\normal.exe` {
					t.Fatal(path)
				}
				return `C:\normal.exe`, tc.resolve
			})
			if (err == nil) != tc.allowed || (calls == 2) != tc.fallback {
				t.Fatalf("path=%s err=%v calls=%d", path, err, calls)
			}
			if tc.allowed && path != `C:\normal.exe` {
				t.Fatal(path)
			}
		})
	}
}

func TestRuntimeAdmissionExit259Helper(t *testing.T) {
	if os.Getenv("QQT_ADMISSION_EXIT259") != "1" {
		return
	}
	os.Exit(259)
}

func TestRuntimeAdmissionExitedWithStillActiveCode(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	child := exec.Command(exe, "-test.run=^TestRuntimeAdmissionExit259Helper$")
	child.Env = append(os.Environ(), "QQT_ADMISSION_EXIT259=1")
	if err = child.Start(); err != nil {
		t.Fatal(err)
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, uint32(child.Process.Pid))
	if err != nil {
		child.Wait()
		t.Fatal(err)
	}
	defer windows.CloseHandle(h)
	child.Wait()
	var code uint32
	if err = windows.GetExitCodeProcess(h, &code); err != nil || code != 259 {
		t.Fatalf("exit=%d err=%v", code, err)
	}
	if processRunning(h) {
		t.Fatal("terminated process with exit 259 treated as running")
	}
	if !processRunning(windows.InvalidHandle) {
		t.Fatal("unknown lifetime silently skipped")
	}
}
