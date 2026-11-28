//go:build windows

package clientadmission

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"golang.org/x/sys/windows"
)

func TestProtectedAntimalwareModuleSnapshotScope(t *testing.T) {
	for _, tc := range []struct {
		name        string
		snapshotErr error
		level       uint32
		queryErr    error
		allowed     bool
	}{
		{"kernel antimalware protection", windows.ERROR_ACCESS_DENIED, 3, nil, true},
		{"wrapped denial", fmt.Errorf("snapshot: %w", windows.ERROR_ACCESS_DENIED), 3, nil, true},
		{"ordinary inaccessible process", windows.ERROR_ACCESS_DENIED, 0xfffffffe, nil, false},
		{"third-party protected app", windows.ERROR_ACCESS_DENIED, 8, nil, false},
		{"unknown protection level", windows.ERROR_ACCESS_DENIED, 0xffffffff, nil, false},
		{"failed protection query", windows.ERROR_ACCESS_DENIED, 3, windows.ERROR_ACCESS_DENIED, false},
		{"unavailable protection API", windows.ERROR_ACCESS_DENIED, 3, errors.New("API unavailable"), false},
		{"unrelated snapshot error", windows.ERROR_GEN_FAILURE, 3, nil, false},
		{"successful snapshot", nil, 3, nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			queried := false
			got := protectedAntimalwareSnapshotDenied(tc.snapshotErr, func() (uint32, error) {
				queried = true
				return tc.level, tc.queryErr
			})
			if got != tc.allowed {
				t.Fatalf("allowed=%v, want %v", got, tc.allowed)
			}
			if queried != errors.Is(tc.snapshotErr, windows.ERROR_ACCESS_DENIED) {
				t.Fatal("unexpected protection query")
			}
		})
	}
}

func TestProtectedSnapshotStillInspectsExecutable(t *testing.T) {
	// Omitting a kernel-protected module list must not omit the executable
	// returned before the snapshot attempt, or suppress another scan failure.
	path := imageFile(t, "DefenderSessionHelper.exe", fixtureCoreExports())
	processes := []processImages{{[]string{path}, func() bool { return true }}}
	r := NewScanner().scan(context.Background(), processes, nil)
	if r.Verdict != Denied || r.Images != 1 {
		t.Fatalf("protected executable skipped: %+v", r)
	}
	r = NewScanner().scan(context.Background(), nil, windows.ERROR_ACCESS_DENIED)
	if r.Allowed() {
		t.Fatal("ordinary process enumeration failure was cleared")
	}
}
