package netdiag

import (
	"os"
	"path/filepath"
	"testing"
)

func TestClientImageAllowedOnlyFixedLocations(t *testing.T) {
	root := t.TempDir()
	allowedRoot := filepath.Join(root, "Client.exe")
	allowedRuntime := filepath.Join(root, "runtime", "client-patched", "Client.exe")
	backup := filepath.Join(root, "backup", "Client.exe")
	otherRuntime := filepath.Join(root, "runtime", "other", "Client.exe")
	for _, path := range []string{allowedRoot, allowedRuntime, backup, otherRuntime} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("stub"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if !clientImageAllowed(root, allowedRoot) {
		t.Fatal("root Client.exe should be allowed")
	}
	if !clientImageAllowed(root, allowedRuntime) {
		t.Fatal("runtime/client-patched/Client.exe should be allowed")
	}
	if clientImageAllowed(root, backup) {
		t.Fatal("backup/Client.exe must be excluded")
	}
	if clientImageAllowed(root, otherRuntime) {
		t.Fatal("runtime/other/Client.exe must be excluded")
	}
}

func TestInstanceTrackerSplitsRecreatedProcess(t *testing.T) {
	aliaser, err := NewAliaser()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	clientPath := filepath.Join(root, "runtime", "client-patched", "Client.exe")
	if err := os.MkdirAll(filepath.Dir(clientPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(clientPath, []byte("stub"), 0o644); err != nil {
		t.Fatal(err)
	}
	tracker := newInstanceTracker(aliaser)
	process := rawProcess{Name: "Client.exe", PID: 4242, ExePath: clientPath, CreationTicks: 100, CreationKnown: true}
	backupPath := filepath.Join(root, "backup", "Client.exe")
	if err := os.MkdirAll(filepath.Dir(backupPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(backupPath, []byte("stub"), 0o644); err != nil {
		t.Fatal(err)
	}
	if aliases := tracker.observe(0, []rawProcess{process}, root); len(aliases) != 1 {
		t.Fatalf("round 0 aliases = %v", aliases)
	}
	if aliases := tracker.observe(1, []rawProcess{process}, root); len(aliases) != 1 {
		t.Fatalf("round 1 aliases = %v", aliases)
	}
	if len(tracker.instances) != 1 || tracker.instances[0].info.Samples != 2 {
		t.Fatalf("continuous process should be one instance with 2 samples: %+v", tracker.instances)
	}
	recreated := process
	recreated.CreationTicks = 200
	if aliases := tracker.observe(2, []rawProcess{recreated}, root); len(aliases) != 1 {
		t.Fatalf("round 2 aliases = %v", aliases)
	}
	if len(tracker.instances) != 2 {
		t.Fatalf("recreated PID must be a new instance: %+v", tracker.instances)
	}
	if !tracker.restarted {
		t.Fatal("tracker should flag a recreated process")
	}
	if aliases := tracker.observe(3, nil, root); len(aliases) != 0 {
		t.Fatalf("round 3 aliases = %v, want none", aliases)
	}
	if aliases := tracker.observe(4, []rawProcess{recreated}, root); len(aliases) != 1 {
		t.Fatalf("round 4 aliases = %v", aliases)
	}
	if len(tracker.instances) != 3 {
		t.Fatalf("process that disappeared and reappeared must be a new instance: %+v", tracker.instances)
	}
	unrelated := rawProcess{Name: "Client.exe", PID: 5000, ExePath: backupPath, CreationKnown: true}
	if aliases := tracker.observe(5, []rawProcess{unrelated}, root); len(aliases) != 0 {
		t.Fatalf("backup client must not be tracked: %v", aliases)
	}
}
