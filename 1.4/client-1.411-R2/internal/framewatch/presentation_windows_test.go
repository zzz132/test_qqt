//go:build windows

package framewatch

import (
	"io"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func TestPresentationRefusesUnpinnedExecutable(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "PresentMon-2.3.1-x64.exe")
	if e := os.WriteFile(exe, []byte("untrusted"), 0600); e != nil {
		t.Fatal(e)
	}
	if f, e := openPresentationCollector(exe); e == nil {
		f.Close()
		t.Fatal("accepted untrusted collector")
	}
	q, f := presentationOrigin()
	p := startPresentationAt(exe, 1, dir, time.Second, q, f)
	s := p.finish()
	if s.Frames != 0 || s.Status != "未取得" || p.cmd != nil {
		t.Fatalf("%+v", s)
	}
}

func TestCollectorDiagnosticsSplitAndBounded(t *testing.T) {
	var d collectorDiagnostics
	io.WriteString(&d, "private C:/Users/secret/war")
	io.WriteString(&d, "ning: lost events")
	if !d.warning || len(d.tail) > 32 {
		t.Fatal("missed diagnostic or unbounded text")
	}
}

// Explicitly targets an owned graphics fixture; it never launches a game,
// touches an existing profiler session, or sends input to any window.
func TestNativePresentationFixture(t *testing.T) {
	raw := os.Getenv("QQT_PRESENT_TEST_PID")
	if raw == "" {
		t.Skip("explicit owned graphics fixture not supplied")
	}
	pid, e := strconv.ParseUint(raw, 10, 32)
	if e != nil {
		t.Fatal(e)
	}
	exe := os.Getenv("QQT_PRESENT_TEST_COLLECTOR")
	dir := os.Getenv("QQT_PRESENT_TEST_OUTPUT")
	if exe == "" || dir == "" {
		t.Fatal("explicit collector and evidence directory required")
	}
	if e = os.MkdirAll(dir, 0700); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(dir, "画面提交.jsonl"), nil, 0600); e != nil {
		t.Fatal(e)
	}
	q, f := presentationOrigin()
	p := startPresentationAt(exe, uint32(pid), dir, 8*time.Second, q, f)
	time.Sleep(4 * time.Second)
	s := p.finish()
	if e = writeJSON(filepath.Join(dir, "画面提交摘要.json"), s); e != nil {
		t.Fatal(e)
	}
	if s.Frames < 10 || s.ReadError || s.ExitError || s.CleanupError {
		t.Fatalf("native ETW did not complete: %+v", s)
	}
}
