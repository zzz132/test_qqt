package winlaunch

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestStartupCGMarkerConcurrentLaunchAndRepair(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "playCG")
	var launches sync.WaitGroup
	for range 16 {
		launches.Go(func() {
			if err := ensureStartupCGMarker(directory); err != nil {
				t.Error(err)
			}
		})
	}
	launches.Wait()
	data, err := os.ReadFile(path)
	if err != nil || len(data) != 0 {
		t.Fatalf("first-run marker: data=%q error=%v", data, err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := ensureStartupCGMarker(directory); err != nil {
		t.Fatal(err)
	}
	if _, err := os.ReadFile(path); err != nil {
		t.Fatal(err)
	}
}

func TestStartupCGMarkerPreservesExistingContents(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "playCG")
	if err := os.WriteFile(path, []byte("existing marker"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o444); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(path, 0o644)
	if err := ensureStartupCGMarker(directory); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "existing marker" {
		t.Fatalf("existing marker changed: data=%q error=%v", data, err)
	}
}

func TestStartupCGMarkerRejectsDirectoryAndMissingParent(t *testing.T) {
	directory := t.TempDir()
	if err := os.Mkdir(filepath.Join(directory, "playCG"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, workingDir := range []string{directory, filepath.Join(directory, "missing")} {
		if err := ensureStartupCGMarker(workingDir); err == nil {
			t.Fatalf("invalid marker path accepted in %q", workingDir)
		}
	}
}
