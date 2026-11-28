//go:build windows

package playerdiagnostics

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestPinnedDiagnosticHelperRejectsModifiedBuild(t *testing.T) {
	path := filepath.Join(t.TempDir(), "helper.exe")
	data := []byte("expected helper image")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	digest := fmt.Sprintf("%x", sha256.Sum256(data))
	pinned, err := pinDiagnosticHelper(path, digest, int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("replacement"), 0600); err == nil {
		t.Fatal("checked executable could be replaced while pinned")
	}
	if err := pinned.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("changed helper image!"), 0600); err != nil {
		t.Fatal(err)
	}
	if file, err := pinDiagnosticHelper(path, digest, int64(len(data))); err == nil {
		file.Close()
		t.Fatal("modified helper accepted")
	}
}

func TestUnboundDevelopmentBuildDoesNotLaunchDiagnostics(t *testing.T) {
	if err := StartAutomaticWatch("", 0, "", 0); err != nil {
		t.Fatal(err)
	}
}
