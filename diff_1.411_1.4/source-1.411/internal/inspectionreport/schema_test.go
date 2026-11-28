package inspectionreport

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestSanitizeAndCategory(t *testing.T) {
	cases := []struct {
		reason, wantReason, wantCategory string
	}{
		{"read_unavailable", "read_unavailable", CategoryRead},
		{"header_unavailable", "header_unavailable", CategoryRead},
		{"inspection_deadline", "inspection_deadline", CategoryTimeout},
		{"inspection_cancelled", "inspection_cancelled", CategoryTimeout},
		{"os_error_5", "os_error_5", CategoryPermission},
		{"access_denied", "access_denied", CategoryPermission},
		{"win_error_32_sharing_violation", "win_error_32_sharing_violation", CategoryPermission},
		{"hash_mismatch", "hash_mismatch", CategoryFileIntegrity},
		{"catalog_unavailable", "catalog_unavailable", CategoryFileIntegrity},
		// A denied verdict is a runtime restriction, never a permission error.
		{"restricted_runtime", "restricted_runtime", CategoryOther},
		{"runtime_not_allowed", "runtime_not_allowed", CategoryOther},
		{"Access Denied: C:\\secret\\path", "access_denied_c_secret_path", CategoryPermission},
		{"", "other_error", CategoryOther},
		{"远程错误", "other_error", CategoryOther},
	}
	for _, test := range cases {
		got := SanitizeCode(test.reason, CategoryOther)
		if got != test.wantReason {
			t.Fatalf("SanitizeCode(%q) = %q, want %q", test.reason, got, test.wantReason)
		}
		if category := CategoryOf(got); category != test.wantCategory {
			t.Fatalf("CategoryOf(%q) = %q, want %q", got, category, test.wantCategory)
		}
	}
	if len(SanitizeCode(strings.Repeat("a", 200), CategoryOther)) > MaxCodeLen {
		t.Fatal("reason is not length bounded")
	}
}

func TestSanitizeBasenameDropsDirectories(t *testing.T) {
	for _, value := range []string{
		`E:\QQ堂\工作区\install\runtime\client-patched\QQTDir.dll`,
		`C:/Windows/System32/evil.dll`,
		`/etc/passwd`,
	} {
		cleaned := SanitizeBasename(value)
		if strings.ContainsAny(cleaned, `/\:`) {
			t.Fatalf("basename %q still contains a path", cleaned)
		}
		if strings.Contains(cleaned, "..") {
			t.Fatalf("basename %q contains traversal", cleaned)
		}
	}
	if got := SanitizeBasename(`E:\x\QQTDir.dll`); got != "QQTDir.dll" {
		t.Fatalf("basename = %q", got)
	}
	if got := SanitizeBasename(`..`); got != "" {
		t.Fatalf("dotdot basename = %q", got)
	}
}

func TestEventBoundsAndValidate(t *testing.T) {
	event := Normalize(Event{
		Stage:     "startup_files",
		Reason:    "read_unavailable",
		Verdict:   "error",
		ElapsedMS: -5,
		File:      `E:\install\runtime\client-patched\QQTDir.dll`,
		Failures:  []FailureCode{{Code: "read_unavailable", Count: 2}, {Code: "read_unavailable", Count: 3}},
		Modules:   []Module{{Stage: "image_read", ReadSize: 1 << 20}},
	})
	event.InstallationID = "0123456789abcdef"
	event.EventID = NewEventID()
	if event.ElapsedMS != 0 {
		t.Fatal("elapsed not clamped")
	}
	if event.File != "QQTDir.dll" {
		t.Fatalf("file = %q", event.File)
	}
	if len(event.Failures) != 1 || event.Failures[0].Count != 5 {
		t.Fatalf("failures = %#v", event.Failures)
	}
	if err := Validate(event); err != nil {
		t.Fatalf("valid event rejected: %v", err)
	}
	data, err := Encode(event)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	if len(data) > MaxEventBytes {
		t.Fatal("event exceeds 8 KiB")
	}
	if strings.Contains(string(data), `client-patched`) || strings.Contains(string(data), `E:`) || strings.Contains(string(data), `\`) {
		t.Fatalf("encoded event leaked a path: %s", data)
	}

	for _, mutate := range []func(*Event){
		func(e *Event) { e.Schema = 2 },
		func(e *Event) { e.EventID = "not-hex" },
		func(e *Event) { e.InstallationID = "short" },
		func(e *Event) { e.UTC = "yesterday" },
		func(e *Event) { e.Build = "other-build" },
		func(e *Event) { e.Stage = "free_text_stage" },
		func(e *Event) { e.Category = "suspicion" },
		func(e *Event) { e.Verdict = "cheater" },
		func(e *Event) { e.File = `E:\x\QQTDir.dll` },
		func(e *Event) { e.Failures = make([]FailureCode, MaxFailures+1) },
		func(e *Event) { e.Modules = make([]Module, MaxModules+1) },
		func(e *Event) {
			size := uint32(MaxReadSize + 1)
			e.Modules = []Module{{Stage: "image_read", ReadSize: size}}
		},
		func(e *Event) { e.Counts.Processes = -1 },
	} {
		copy := event
		mutate(&copy)
		if err := Validate(copy); err == nil {
			t.Fatalf("invalid event accepted: %#v", copy)
		}
	}
}

func TestEventJSONHasNoUnknownFields(t *testing.T) {
	event := Normalize(Event{Stage: StageStartupFiles, Reason: "read_unavailable", Verdict: VerdictError})
	event.InstallationID = "0123456789abcdef"
	data, err := Encode(event)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	allowed := map[string]bool{
		"schema": true, "event_id": true, "utc": true, "build": true, "installation_id": true,
		"stage": true, "reason": true, "category": true, "verdict": true, "elapsed_ms": true,
		"counts": true, "failure_codes": true, "modules": true, "file": true,
	}
	for name := range fields {
		if !allowed[name] {
			t.Fatalf("unexpected field %q", name)
		}
	}
}
