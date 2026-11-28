package clientlongsession

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func fakeInstallation(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, "runtime", "client-patched")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Client.exe"), []byte("not an executable; never run"), 0600); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestExactPathAndIdentityIsolation(t *testing.T) {
	root := fakeInstallation(t)
	c := Config{Root: root}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	if !matchesExecutable(c.Executable, c.Executable) {
		t.Fatal("exact executable rejected")
	}
	other := filepath.Join(t.TempDir(), "Client.exe")
	os.WriteFile(other, []byte("other"), 0600)
	if matchesExecutable(c.Executable, other) || matchesExecutable(c.Executable, c.Executable+".bak") {
		t.Fatal("name-only match")
	}
	if (Identity{1, 100}).Key() == (Identity{1, 200}).Key() {
		t.Fatal("PID reused across births")
	}
	bad := Config{Root: root, Output: filepath.Join(root, "runtime", "client-patched", "logs")}
	if bad.Validate() == nil {
		t.Fatal("protected output accepted")
	}
	good := Config{Root: root, Output: filepath.Join(root, "runtime", "client-patched-other", "logs")}
	if err := good.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestBoundsAndOptionalUIConfiguration(t *testing.T) {
	root := fakeInstallation(t)
	for _, c := range []Config{{}, {Root: root, Duration: 13 * time.Hour}, {Root: root, Duration: -time.Second}, {Root: root, Interval: time.Second}, {Root: root, SessionToken: "abcd"}, {Root: root, InternalDir: root, SessionToken: "12345678901234567890123456789012"}} {
		if c.Validate() == nil {
			t.Fatalf("accepted invalid configuration: %#v", c)
		}
	}
	c := Config{Root: root, Output: filepath.Join(root, "session"), InternalDir: filepath.Join(root, "session", "ui"), SessionToken: "12345678901234567890123456789012", Duration: 12 * time.Hour}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	if c.Interval != 5*time.Second || c.Duration != 12*time.Hour {
		t.Fatal("defaults or maximum changed")
	}
}

func TestCanceledRunOnlyCreatesBoundedObserverArtifacts(t *testing.T) {
	if err := platformReady(); err != nil {
		t.Skip(err)
	}
	root := fakeInstallation(t)
	output := filepath.Join(root, "new-session")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := Run(ctx, Config{Root: root, Output: output}, io.Discard); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(output, "summary.json"))
	if err != nil {
		t.Fatal(err)
	}
	var summary Summary
	if err = json.Unmarshal(b, &summary); err != nil {
		t.Fatal(err)
	}
	if summary.Reason != "operator_stopped" || len(summary.Processes) != 0 {
		t.Fatalf("unexpected summary: %+v", summary)
	}
	if err := Run(ctx, Config{Root: root, Output: output}, io.Discard); err == nil {
		t.Fatal("existing session overwritten")
	}
	for _, name := range []string{"summary.json", "session.json", "trace-0.jsonl"} {
		if _, err := os.Stat(filepath.Join(output, name)); err != nil {
			t.Fatal(err)
		}
	}
}

func TestMarkAcceptsOnlyThreeFixedLabels(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mark.flag")
	for _, label := range []string{"lag", "disconnect", "recovered"} {
		os.WriteFile(path, []byte(label+"\n"), 0600)
		got, key := readMark(path)
		if got != label || key == "" {
			t.Fatal("fixed mark rejected")
		}
	}
	for _, label := range []string{"chat text", "account=123", "lag\nsecret", ""} {
		os.WriteFile(path, []byte(label), 0600)
		if _, key := readMark(path); key != "" {
			t.Fatal("free text accepted")
		}
	}
}

func TestPIDReuseGetsFreshMetricsAndLifetimeHistoryIsBounded(t *testing.T) {
	history := make(map[Identity]*tracked)
	var order []Identity
	old := &process{id: Identity{42, 100}}
	added, full := admitProcess(history, &order, old)
	if !added || full {
		t.Fatal("first process rejected")
	}
	history[old.id].previous = Metrics{CPUSeconds: ptr(90.0), PrivateBytes: ptr(uint64(1 << 30))}
	history[old.id].ended = true
	next := &process{id: Identity{42, 200}}
	added, full = admitProcess(history, &order, next)
	if !added || full || history[next.id].previous.CPUSeconds != nil || len(history[next.id].trend.points) != 0 {
		t.Fatal("reused PID inherited old process samples")
	}
	for i := 0; i < 100; i++ {
		admitProcess(history, &order, &process{id: Identity{uint32(100 + i), uint64(300 + i)}})
	}
	if len(history) != MaxIdentities || len(order) != MaxIdentities {
		t.Fatal("unbounded identity history")
	}
}

func TestCanceledObserverSignalsUIAndDoesNotOverwriteExistingFlag(t *testing.T) {
	if err := platformReady(); err != nil {
		t.Skip(err)
	}
	root := fakeInstallation(t)
	out := filepath.Join(root, "session")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := Run(ctx, Config{Root: root, Output: out, InternalDir: filepath.Join(out, "ui"), SessionToken: testToken}, io.Discard); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(out, "summary.json"))
	if err != nil {
		t.Fatal(err)
	}
	var s Summary
	if err = json.Unmarshal(b, &s); err != nil {
		t.Fatal(err)
	}
	if s.UIStopSignal != "created" || s.Reason != "operator_stopped" {
		t.Fatal("UI observer was not stopped on cancellation")
	}
	flag := filepath.Join(out, "stop.flag")
	os.WriteFile(flag, []byte("operator\n"), 0600)
	if status, err := signalUIStop(out); err != nil || status != "already_exists" {
		t.Fatal("existing flag not preserved")
	}
	b, _ = os.ReadFile(flag)
	if string(b) != "operator\n" {
		t.Fatal("existing flag overwritten")
	}
}
