package launcherapp

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"qqtang/internal/clientadmission"
	"qqtang/internal/clientmodulepolicy"
	"qqtang/internal/inspectionreport"
)

func newInspectionTestManager(t *testing.T) (*Manager, *int32) {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "configs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "configs", "server-directory-local-ui.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	manager, err := New(root)
	if err != nil {
		t.Fatalf("new manager: %v", err)
	}
	var calls int32
	inspectionFlushHook = func(string) { atomic.AddInt32(&calls, 1) }
	t.Cleanup(func() { inspectionFlushHook = nil })
	return manager, &calls
}

func pendingEvents(t *testing.T, manager *Manager) []inspectionreport.Event {
	t.Helper()
	store, err := inspectionreport.Open(manager.root)
	if err != nil {
		t.Fatal(err)
	}
	events, err := store.Pending()
	if err != nil {
		t.Fatal(err)
	}
	return events
}

func TestModuleFailureIsRecordedWithoutPaths(t *testing.T) {
	manager, flushCalls := newInspectionTestManager(t)
	typed := &clientmodulepolicy.Failure{
		Reason: "os_error_5",
		Path:   `E:\QQ堂\安装目录\runtime\client-patched\QQTDir.dll`,
	}
	manager.reportModuleInspectionError(time.Now().Add(-1500*time.Millisecond), typed)
	events := pendingEvents(t, manager)
	if len(events) != 1 {
		t.Fatalf("events = %d", len(events))
	}
	event := events[0]
	if event.Stage != inspectionreport.StageStartupFiles || event.Reason != "os_error_5" {
		t.Fatalf("event = %#v", event)
	}
	if event.Category != inspectionreport.CategoryPermission {
		t.Fatalf("category = %q, want permission", event.Category)
	}
	if event.File != "QQTDir.dll" {
		t.Fatalf("file = %q", event.File)
	}
	if event.ElapsedMS < 1400 {
		t.Fatalf("elapsed = %d", event.ElapsedMS)
	}
	if atomic.LoadInt32(flushCalls) != 1 {
		t.Fatalf("flush scheduled %d times", *flushCalls)
	}
	data, err := inspectionreport.Encode(event)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "E:") || strings.Contains(string(data), "client-patched") {
		t.Fatalf("event leaked a path: %s", data)
	}
	// The identical failure inside the dedupe window is not queued again.
	manager.reportModuleInspectionError(time.Now(), typed)
	if events := pendingEvents(t, manager); len(events) != 1 {
		t.Fatalf("dedupe failed: %d events", len(events))
	}
	if atomic.LoadInt32(flushCalls) != 1 {
		t.Fatalf("duplicate failure scheduled another upload")
	}
}

func TestAdmissionReportKeepsModuleCauseAndDropsIdentity(t *testing.T) {
	manager, _ := newInspectionTestManager(t)
	rva := uint32(0x1234)
	report := clientadmission.Report{
		Verdict:   clientadmission.Denied,
		Reason:    "restricted_runtime",
		Processes: 12,
		Images:    34,
		CacheHits: 5,
		Failures:  map[string]int{"loaded_image_mismatch": 2},
		ProcessIssues: []clientadmission.ProcessIssue{{
			PID:           4321,
			Name:          `C:\Users\player\evil.dll`,
			Stage:         "image_read",
			Error:         "os_error_5",
			ImageStage:    "image_read",
			ImageRVA:      &rva,
			ImageReadSize: 64,
		}},
	}
	manager.reportAdmissionFailure(inspectionreport.StageStartupEnvironment, time.Now().Add(-2*time.Second), report)
	events := pendingEvents(t, manager)
	if len(events) != 1 {
		t.Fatalf("events = %d", len(events))
	}
	event := events[0]
	if event.Verdict != inspectionreport.VerdictDenied || event.Stage != inspectionreport.StageStartupEnvironment {
		t.Fatalf("event = %#v", event)
	}
	if event.Counts.Processes != 12 || event.Counts.Images != 34 || event.Counts.Failures != 2 {
		t.Fatalf("counts = %#v", event.Counts)
	}
	if len(event.Modules) != 1 || event.Modules[0].ErrorCode != "os_error_5" || event.Modules[0].RVA == nil || *event.Modules[0].RVA != rva || event.Modules[0].ReadSize != 64 {
		t.Fatalf("modules = %#v", event.Modules)
	}
	// The definitive cause (os_error_5) is visible even for a runtime denial.
	if event.Category != inspectionreport.CategoryPermission {
		t.Fatalf("category = %q", event.Category)
	}
	if event.ElapsedMS < 1900 {
		t.Fatalf("elapsed = %d", event.ElapsedMS)
	}
	data, _ := inspectionreport.Encode(event)
	for _, secret := range []string{"4321", "evil.dll", "Users"} {
		if strings.Contains(string(data), secret) {
			t.Fatalf("event leaked %q: %s", secret, data)
		}
	}
}

func TestAllowedReportIsNotReported(t *testing.T) {
	manager, flushCalls := newInspectionTestManager(t)
	manager.reportAdmissionFailure(inspectionreport.StageStartupEnvironment, time.Now(), clientadmission.Report{Verdict: clientadmission.Clear})
	manager.reportModuleInspectionError(time.Now(), nil)
	if events := pendingEvents(t, manager); len(events) != 0 {
		t.Fatalf("allowed check produced %d events", len(events))
	}
	if atomic.LoadInt32(flushCalls) != 0 {
		t.Fatal("allowed check scheduled an upload")
	}
}

func TestHelperAdmissionKeepsExitCodeInputs(t *testing.T) {
	manager, _ := newInspectionTestManager(t)
	input := clientadmission.Report{Verdict: clientadmission.Incomplete, Reason: "owned_process_scope_required"}
	output := manager.inspectAdmissionResult(time.Now(), input)
	if output.Verdict != input.Verdict || output.Reason != input.Reason || output.Allowed() != input.Allowed() {
		t.Fatalf("helper result changed: %#v -> %#v", input, output)
	}
	events := pendingEvents(t, manager)
	if len(events) != 1 || events[0].Stage != inspectionreport.StageHelperAdmission {
		t.Fatalf("helper failure not recorded: %#v", events)
	}
	if events[0].Category != inspectionreport.CategoryOther {
		t.Fatalf("scope failure misclassified as %q", events[0].Category)
	}
	// A denial must not turn into a permission error.
	output = manager.inspectAdmissionResult(time.Now(), clientadmission.Report{Verdict: clientadmission.Denied, Reason: "restricted_runtime"})
	if output.Allowed() {
		t.Fatal("denied report became allowed")
	}
	events = pendingEvents(t, manager)
	if len(events) != 2 {
		t.Fatalf("events = %d", len(events))
	}
	if events[1].Category == inspectionreport.CategoryPermission {
		t.Fatal("denied verdict was misclassified as a permission problem")
	}
}

func TestGuardFailureClassifiesErrnoAndTimeout(t *testing.T) {
	manager, _ := newInspectionTestManager(t)
	permission := &os.PathError{Op: "open", Path: `E:\install\runtime\client-patched\Client.exe`, Err: syscall.Errno(5)}
	manager.reportGuardFailure(inspectionreport.StageStartupEnvironment, time.Now(), "admission_guard_process_unavailable", permission)
	timeout := context.DeadlineExceeded
	manager.reportGuardFailure(inspectionreport.StageStartupEnvironment, time.Now(), "admission_guard_start_failed", timeout)
	events := pendingEvents(t, manager)
	if len(events) != 2 {
		t.Fatalf("events = %d", len(events))
	}
	if events[0].Reason != "access_denied" || events[0].Category != inspectionreport.CategoryPermission || events[0].Verdict != inspectionreport.VerdictError {
		t.Fatalf("permission event = %#v", events[0])
	}
	if events[1].Reason != "inspection_deadline" || events[1].Category != inspectionreport.CategoryTimeout || events[1].Verdict != inspectionreport.VerdictIncomplete {
		t.Fatalf("timeout event = %#v", events[1])
	}
	if strings.Contains(mustJSON(t, events[0]), "E:") {
		t.Fatal("guard failure leaked a path")
	}
}

func mustJSON(t *testing.T, event inspectionreport.Event) string {
	t.Helper()
	data, err := inspectionreport.Encode(event)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestStartupRetryOnlyWhenQueueHasReports(t *testing.T) {
	manager, flushCalls := newInspectionTestManager(t)
	manager.RetryPendingInspectionReports()
	if atomic.LoadInt32(flushCalls) != 0 {
		t.Fatal("empty queue scheduled an upload")
	}
	manager.reportModuleInspectionError(time.Now(), &clientmodulepolicy.Failure{Reason: "read_unavailable", Path: "QQTDir.dll"})
	atomic.StoreInt32(flushCalls, 0)
	manager.RetryPendingInspectionReports()
	if atomic.LoadInt32(flushCalls) != 1 {
		t.Fatal("pending report was not retried after a successful start")
	}
}

func TestRecordInspectionEventIgnoresBrokenStore(t *testing.T) {
	// A manager whose runtime directory is a file cannot persist anything; the
	// failure path must stay silent instead of panicking or scheduling an
	// upload, and the caller's check result is untouched.
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "configs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "configs", "server-directory-local-ui.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "runtime"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	manager, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	inspectionFlushHook = func(string) { t.Fatal("broken store must not schedule an upload") }
	defer func() { inspectionFlushHook = nil }()
	manager.reportModuleInspectionError(time.Now(), &clientmodulepolicy.Failure{Reason: "read_unavailable", Path: "QQTDir.dll"})
}
