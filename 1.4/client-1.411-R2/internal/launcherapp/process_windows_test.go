//go:build windows

package launcherapp

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestProcessMatchesDirectoryJunction(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(t.TempDir(), "微信下载目录")
	command := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", "New-Item -ItemType Junction -Path $env:QQT_TEST_ALIAS -Target $env:QQT_TEST_TARGET -ErrorAction Stop | Out-Null")
	command.Env = append(os.Environ(), "QQT_TEST_ALIAS="+alias, "QQT_TEST_TARGET="+filepath.Dir(executable))
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("create junction: %v: %s", err, output)
	}
	t.Cleanup(func() {
		if err := os.Remove(alias); err != nil {
			t.Errorf("remove junction: %v", err)
		}
	})
	if !processMatches(os.Getpid(), filepath.Join(alias, filepath.Base(executable))) {
		t.Fatal("same executable through junction rejected")
	}
	unrelated := filepath.Join(filepath.Dir(alias), filepath.Base(executable))
	if err := os.WriteFile(unrelated, []byte("different file"), 0600); err != nil {
		t.Fatal(err)
	}
	if processMatches(os.Getpid(), unrelated) {
		t.Fatal("unrelated executable accepted")
	}
	if processMatches(os.Getpid(), filepath.Join(alias, "missing.exe")) {
		t.Fatal("missing executable accepted")
	}
	if !processMatches(os.Getpid(), executable) {
		t.Fatal("direct executable path rejected")
	}
}
