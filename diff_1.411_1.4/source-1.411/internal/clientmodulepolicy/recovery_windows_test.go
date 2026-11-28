//go:build windows

package clientmodulepolicy

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestRecoveryLockedExtraNeverAcceptsAndCanRetry(t *testing.T) {
	root, policy := fixturePolicy(t)
	addRecoveryExtra(t, root, "old-client.exe.bak")
	locked, err := openReadLocked(filepath.Join(root, "old-client.exe.bak"))
	if err != nil {
		t.Fatal(err)
	}
	defer locked.Close()
	lease, report, err := policy.checkAndRecover(context.Background(), root)
	if lease != nil || report == nil || err == nil {
		t.Fatalf("locked extra was accepted: %+v / %v", report, err)
	}
	if _, err := os.Stat(filepath.Join(root, "old-client.exe.bak")); err != nil {
		t.Fatal("locked extra disappeared")
	}
	if err := locked.Close(); err != nil {
		t.Fatal(err)
	}
	lease, report, err = policy.checkAndRecover(context.Background(), root)
	if err != nil || report == nil || report.Files[0].State != "moved" {
		t.Fatalf("retry after closing tool failed: %+v / %v", report, err)
	}
	lease.Close()
}

func TestRecoveryHandlesHardLinkedBackupWithoutChangingOriginal(t *testing.T) {
	root, policy := fixturePolicy(t)
	original := filepath.Join(root, "approved.dll")
	alias := filepath.Join(root, "approved.dll.old-copy.bak")
	if err := os.Link(original, alias); err != nil {
		t.Fatal(err)
	}
	lease, report, err := policy.checkAndRecover(context.Background(), root)
	if err != nil || lease == nil || report == nil || len(report.Files) != 1 {
		t.Fatalf("hard-linked backup could not be recovered: %+v / %v", report, err)
	}
	lease.Close()
	if _, err := os.Stat(original); err != nil {
		t.Fatal("original disappeared while recovering its alias")
	}
	if _, err := os.Stat(alias); !os.IsNotExist(err) {
		t.Fatal("extra alias remained in game root")
	}
	strict, err := policy.check(context.Background(), root)
	if err != nil {
		t.Fatal("original failed strict check after alias recovery:", err)
	}
	strict.Close()
}

func TestRecoveryRejectsLinkedBackupDirectory(t *testing.T) {
	root, policy := fixturePolicy(t)
	addRecoveryExtra(t, root, "old-tool.dll")
	external := t.TempDir()
	marker := filepath.Join(external, "keep.txt")
	if err := os.WriteFile(marker, []byte("untouched"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(filepath.Dir(root), "module-quarantine")
	if output, err := exec.Command("cmd", "/c", "mklink", "/J", link, external).CombinedOutput(); err != nil {
		t.Fatalf("junction fixture: %s / %v", output, err)
	}
	defer os.Remove(link)
	lease, report, err := policy.checkAndRecover(context.Background(), root)
	if lease != nil || report != nil || err == nil {
		t.Fatalf("linked destination accepted: %+v / %v", report, err)
	}
	files, err := os.ReadDir(external)
	if err != nil || len(files) != 1 || files[0].Name() != "keep.txt" {
		t.Fatalf("wrote through backup junction: %+v / %v", files, err)
	}
	if _, err := os.Stat(filepath.Join(root, "old-tool.dll")); err != nil {
		t.Fatal("moved extra into linked destination")
	}
}
