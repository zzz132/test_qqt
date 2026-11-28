//go:build windows

package clientadmission

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

// This exact body uses only pre-existing public APIs, so Root can run the same
// bytes against frozen0ae and the candidate. Only the explicitly pinned owned
// inert DLL is loaded; never use a game, vendor or user-supplied DLL here.
func TestAdmissionOutsideLoadedOwnedFixtureDoesNotBlock(t *testing.T) {
	base := os.Getenv("QQT_ADMISSION_NATIVE_FIXTURES")
	if base == "" {
		t.Fatal("explicit owned native fixture input is required; no execution was performed")
	}
	data, err := os.ReadFile(filepath.Join(base, "ordinary64.dll"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "renamed-owned-fixture.dll")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil || filepath.Clean(filepath.Dir(self)) == filepath.Clean(filepath.Dir(path)) {
		t.Fatalf("fixture must be outside this owned executable directory: %v", err)
	}
	module, err := windows.LoadLibraryEx(path, 0, windows.LOAD_LIBRARY_SEARCH_DLL_LOAD_DIR|windows.LOAD_LIBRARY_SEARCH_DEFAULT_DIRS)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := windows.FreeLibrary(module); err != nil {
			t.Error(err)
		}
	}()
	report := NewScanner().Scan(context.Background())
	if !report.Allowed() || report.Processes != 1 || report.Images == 0 {
		t.Fatalf("outside loaded owned fixture influenced installation-only inspection: %+v", report)
	}
}
