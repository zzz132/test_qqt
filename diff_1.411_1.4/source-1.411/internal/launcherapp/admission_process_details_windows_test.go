//go:build windows

package launcherapp

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"qqtang/internal/clientadmission"
)

func TestAdmissionProcessDetailsReachStartupErrorAndLocalDiagnostic(t *testing.T) {
	r := clientadmission.Report{Verdict: clientadmission.Incomplete, Reason: "process_snapshot_unavailable", ProcessIssues: []clientadmission.ProcessIssue{{PID: 4401, Name: "synthetic-restricted.exe", Stage: "process_open", Error: "os_error_5"}}}
	root := t.TempDir()
	m := &Manager{root: root, admissionCheck: func(context.Context) clientadmission.Report { return r }}
	_, err := m.StartNativeClient("invalid.example")
	if err == nil || err.Error() != r.Message() || !strings.Contains(err.Error(), "synthetic-restricted.exe") || !strings.Contains(err.Error(), "PID 4401") {
		t.Fatalf("real startup gate did not preserve detail: %v", err)
	}
	found := false
	_ = filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !entry.IsDir() {
			data, e := os.ReadFile(path)
			if e != nil {
				return e
			}
			if strings.Contains(string(data), "process_details=") && strings.Contains(string(data), "synthetic-restricted.exe") {
				found = true
			}
		}
		return nil
	})
	if !found {
		t.Fatal("matching bounded local diagnostics missing")
	}
}

func TestAdmissionImageDetailsReachStartupErrorAndLocalDiagnostic(t *testing.T) {
	rva := uint32(0x12345000)
	r := clientadmission.Report{Verdict: clientadmission.Incomplete, Reason: "image_inspection_unavailable", ProcessIssues: []clientadmission.ProcessIssue{{PID: 4402, Name: "synthetic-host.exe", Stage: "image_read", Error: "image_RVA_unavailable", Image: "synthetic-module.dll", ImageStage: "imports", ImageRVA: &rva, ImageReadSize: 1}}}
	root := t.TempDir()
	m := &Manager{root: root, admissionCheck: func(context.Context) clientadmission.Report { return r }}
	_, err := m.StartNativeClient("invalid.example")
	if err == nil || err.Error() != r.Message() || !strings.Contains(err.Error(), "synthetic-module.dll") || !strings.Contains(err.Error(), "RVA 0x12345000") {
		t.Fatalf("startup gate lost parse context: %v", err)
	}
	found := false
	_ = filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !entry.IsDir() {
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			text := string(data)
			if strings.Contains(text, "process_details=") && strings.Contains(text, "synthetic-module.dll") && strings.Contains(text, "RVA 0x12345000") {
				found = true
			}
		}
		return nil
	})
	if !found {
		t.Fatal("bounded image parse context missing from local diagnostic")
	}
}
