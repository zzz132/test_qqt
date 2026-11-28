//go:build windows

package clientmodulepolicy

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestModulePolicyWindowsKeepsVerifiedFilesLocked(t *testing.T) {
	root, p := fixturePolicy(t)
	path := filepath.Join(root, "approved.dll")
	l, err := p.check(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(l.Close)
	if err := os.WriteFile(path, []byte("replaced"), 0600); err == nil {
		t.Fatal("verified image could be overwritten during launch")
	}
	if err := os.Remove(path); err == nil {
		t.Fatal("verified image could be removed during launch")
	}
	l.Close()
	if err := os.WriteFile(path, harmlessImage(), 0600); err != nil {
		t.Fatal("failed to release read handle", err)
	}
}

func TestModulePolicyWindowsFailedParallelScanReleasesVerifiedFiles(t *testing.T) {
	root, p := fixturePolicy(t)
	if err := os.WriteFile(filepath.Join(root, "zzz-foreign.dll"), harmlessImage(), 0600); err != nil {
		t.Fatal(err)
	}
	wantFailure(t, p, root, "unapproved_module")
	if err := os.WriteFile(filepath.Join(root, "approved.dll"), harmlessImage(), 0600); err != nil {
		t.Fatal("failed scan retained a native file lock:", err)
	}
}

func TestModulePolicyWindowsJunctionScope(t *testing.T) {
	root, p := fixturePolicy(t)
	outside := t.TempDir()
	insideLink := filepath.Join(root, "redirected")
	if output, err := exec.Command("cmd", "/c", "mklink", "/J", insideLink, outside).CombinedOutput(); err != nil {
		t.Fatalf("create owned junction fixture: %v %s", err, output)
	}
	wantFailure(t, p, root, "linked_entry")
	// Remove only the verified junction entry, never its target directory.
	if err := os.Remove(insideLink); err != nil {
		t.Fatal(err)
	}
	rootAlias := filepath.Join(t.TempDir(), "client-root")
	if output, err := exec.Command("cmd", "/c", "mklink", "/J", rootAlias, root).CombinedOutput(); err != nil {
		t.Fatalf("create installation alias fixture: %v %s", err, output)
	}
	l, err := p.check(context.Background(), rootAlias)
	if err != nil {
		t.Fatal(err)
	}
	l.Close()
	if err := os.Remove(rootAlias); err != nil {
		t.Fatal(err)
	}
}
