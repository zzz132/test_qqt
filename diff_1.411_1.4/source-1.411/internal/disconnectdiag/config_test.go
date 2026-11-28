//go:build windows

package disconnectdiag

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func fixtureInstall(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, "runtime", "client-patched")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Client.exe"), []byte("synthetic"), 0600); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestConfigRequiresExactClientAndOutputInsideRoot(t *testing.T) {
	root := fixtureInstall(t)
	cfg := &Config{Root: root, Output: filepath.Join(root, "out")}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("validate: %v", err)
	}
	if cfg.Server.State != "missing" {
		t.Fatalf("server state = %s", cfg.Server.State)
	}
	_ = cfg.Close()

	outside := t.TempDir()
	cfg = &Config{Root: root, Output: filepath.Join(outside, "out")}
	if err := cfg.Validate(); err == nil {
		t.Fatal("outside output accepted")
	}
	cfg = &Config{Root: root, Output: filepath.Join(root, "runtime", "client-patched", "out")}
	if err := cfg.Validate(); err == nil {
		t.Fatal("protected output accepted")
	}
	cfg = &Config{Root: root, Output: filepath.Join(root, "..", "escape")}
	if err := cfg.Validate(); err == nil {
		t.Fatal("dot-dot output accepted")
	}
}

func TestConfigCapsAndNetworkWhitelist(t *testing.T) {
	root := fixtureInstall(t)
	os.MkdirAll(filepath.Join(root, "configs"), 0700)
	os.WriteFile(filepath.Join(root, "configs", "network.json"), []byte(`{"server_ip":"203.0.113.10"}`), 0600)
	cfg := &Config{Root: root, Output: filepath.Join(root, "out")}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("validate: %v", err)
	}
	if !cfg.Server.HasIP || cfg.Server.IP.String() != "203.0.113.10" {
		t.Fatalf("server = %+v", cfg.Server)
	}
	_ = cfg.Close()

	for name, mutate := range map[string]func(*Config){
		"duration":  func(c *Config) { c.Duration = MaxDuration + time.Second },
		"interval":  func(c *Config) { c.Interval = 500 * time.Millisecond },
		"budget":    func(c *Config) { c.BudgetBytes = MaxBudget + 1 },
		"instances": func(c *Config) { c.MaxInstances = MaxInstances + 1 },
	} {
		t.Run(name, func(t *testing.T) {
			c := &Config{Root: root, Output: filepath.Join(root, "out-"+name)}
			mutate(c)
			if err := c.Validate(); err == nil {
				t.Fatal("cap was accepted")
			}
		})
	}
}

func TestConfigRejectsClientReparseEscape(t *testing.T) {
	root := fixtureInstall(t)
	outside := t.TempDir()
	clientDir := filepath.Join(outside, "client-patched")
	if err := os.MkdirAll(clientDir, 0700); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(clientDir, "Client.exe"), []byte("outside"), 0600)
	os.RemoveAll(filepath.Join(root, "runtime"))
	if err := makeJunction(t, filepath.Join(root, "runtime"), outside); err != nil {
		t.Skipf("junction unavailable: %v", err)
	}
	cfg := &Config{Root: root, Output: filepath.Join(root, "out")}
	if err := cfg.Validate(); err == nil {
		t.Fatal("junctioned runtime accepted")
	}
}

func TestConfigRejectsOutputReparseEscape(t *testing.T) {
	root := fixtureInstall(t)
	outside := t.TempDir()
	if err := makeJunction(t, filepath.Join(root, "诊断工具"), outside); err != nil {
		t.Skipf("junction unavailable: %v", err)
	}
	cfg := &Config{Root: root, Output: filepath.Join(root, "诊断工具", "session")}
	if err := cfg.Validate(); err == nil {
		t.Fatal("junctioned output accepted")
	}
}

func TestRootCandidatesWalkFromTool(t *testing.T) {
	root := fixtureInstall(t)
	candidates, err := rootCandidates("", filepath.Join(root, "诊断工具", "qqt-disconnect-watch.exe"))
	if err != nil || len(candidates) < 2 || !samePath(candidates[0], filepath.Join(root, "诊断工具")) {
		t.Fatalf("candidates = %v err=%v", candidates, err)
	}
	found := false
	for _, candidate := range candidates {
		if samePath(candidate, root) {
			found = true
		}
	}
	if !found {
		t.Fatalf("root not in candidates: %v", candidates)
	}
}

func makeJunction(t *testing.T, link, target string) error {
	t.Helper()
	cmd := exec.Command("cmd", "/c", "mklink", "/J", link, target)
	if out, err := cmd.CombinedOutput(); err != nil {
		return &junctionError{msg: string(out), err: err}
	}
	return nil
}

type junctionError struct {
	msg string
	err error
}

func (e *junctionError) Error() string { return e.msg + ": " + e.err.Error() }
