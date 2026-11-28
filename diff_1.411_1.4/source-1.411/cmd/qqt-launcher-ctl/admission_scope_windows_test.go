//go:build windows

package main

import (
	"encoding/json"
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"

	"golang.org/x/sys/windows"
)

func TestAdmissionDiagnosticScopedChild(t *testing.T) {
	mode := os.Getenv("QQT_SCOPE_DIAGNOSTIC_CHILD")
	if mode == "" {
		return
	}
	os.Args = []string{"qqt-core-test", "-action", "inspect-client-admission"}
	if mode != "self" {
		os.Args[2] = "probe-client-admission"
	}
	if mode == "wrong-game" {
		var born, exit, kernel, user windows.Filetime
		if err := windows.GetProcessTimes(windows.CurrentProcess(), &born, &exit, &kernel, &user); err != nil {
			os.Exit(9)
		}
		creation := uint64(born.HighDateTime)<<32 | uint64(born.LowDateTime)
		os.Args = append(os.Args, "-root", os.Getenv("QQT_SCOPE_DIAGNOSTIC_ROOT"), "-admission-pid", strconv.Itoa(os.Getpid()), "-admission-created", strconv.FormatUint(creation, 10))
	}
	flag.CommandLine = flag.NewFlagSet("qqt-core-test", flag.ExitOnError)
	main()
	os.Exit(0)
}

func TestAdmissionDiagnosticDefaultAndProbeScope(t *testing.T) {
	for _, mode := range []string{"self", "no-scope", "wrong-game"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			if err := os.MkdirAll(filepath.Join(root, "configs"), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, "configs", "server-directory-local-ui.json"), []byte("{}\n"), 0600); err != nil {
				t.Fatal(err)
			}
			exe, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			child := exec.Command(exe, "-test.run=^TestAdmissionDiagnosticScopedChild$")
			child.Env = append(os.Environ(), "QQT_SCOPE_DIAGNOSTIC_CHILD="+mode, "QQT_SCOPE_DIAGNOSTIC_ROOT="+root)
			child.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
			data, err := child.CombinedOutput()
			if mode == "self" {
				var reply response
				if err != nil || json.Unmarshal(data, &reply) != nil || reply.Admission == nil || !reply.Admission.Allowed() || reply.Admission.Processes != 1 || reply.Admission.Images == 0 {
					t.Fatalf("self-only diagnostic: %s %v", data, err)
				}
			} else {
				exit, ok := err.(*exec.ExitError)
				if !ok || exit.ExitCode() != 4 {
					t.Fatalf("unbound probe must remain incomplete, not check only helper: %s %v", data, err)
				}
			}
		})
	}
}
