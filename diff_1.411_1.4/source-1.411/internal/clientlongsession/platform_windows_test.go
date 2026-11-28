//go:build windows && amd64

package clientlongsession

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
	"unsafe"
)

func TestWindowsReadOnlyOwnSyntheticProcess(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	exe, err = canonical(exe)
	if err != nil {
		t.Fatal(err)
	}
	p, err := openProcess(candidate{PID: uint32(os.Getpid())}, exe)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if p.id.PID != uint32(os.Getpid()) || p.id.Created == 0 {
		t.Fatal("missing native identity")
	}
	data := []byte("synthetic readonly observation")
	b, ok := p.Read(uintptr(unsafe.Pointer(&data[0])), len(data))
	runtime.KeepAlive(data)
	if !ok || string(b) != string(data) {
		t.Fatal("own synthetic read failed")
	}
	wins, err := windowSnapshot(map[uint32]bool{p.id.PID: true})
	if err != nil {
		t.Fatal(err)
	}
	m := p.Metrics(ptr(uint32(1)), wins)
	if m.PrivateBytes == nil || *m.PrivateBytes == 0 || m.Handles == nil || m.CPUSeconds == nil || m.IOReadBytes == nil {
		t.Fatalf("native metrics unavailable: %+v", m.Errors)
	}
	if alive, _ := p.Alive(); !alive {
		t.Fatal("own process marked exited")
	}
	if n := p.Native(time.Now().Add(time.Second), scanByteBudget); n.Status != "module_not_loaded" {
		t.Fatalf("own synthetic process has unexpected binding %s", n.Status)
	}
	example, err := json.Marshal(Record{Schema: 1, Event: "sample", UTC: time.Now().UTC().Format(time.RFC3339Nano), Identity: &p.id, Metrics: &m, Native: &NativeSample{Status: "module_not_loaded"}, Internal: &InternalSample{Status: "disabled"}, Info: map[string]string{"scope": "own_synthetic_test_process_only"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("own_process_schema_example=%s", example)
	if _, ok := p.Read(0, 4); ok {
		t.Fatal("unreadable address accepted")
	}
	p.Close()
	m = p.Metrics(nil, nil)
	if m.PrivateBytes != nil || m.Handles != nil || m.CPUSeconds != nil || m.IOReadBytes != nil {
		t.Fatal("failed metrics became numeric zero")
	}
}

func TestWindowsRejectsNameOnlyAndReusesOneWindowCallback(t *testing.T) {
	wrong := filepath.Join(t.TempDir(), "Client.exe")
	os.WriteFile(wrong, []byte("fake"), 0600)
	wrong, _ = canonical(wrong)
	if p, err := openProcess(candidate{PID: uint32(os.Getpid())}, wrong); err == nil {
		p.Close()
		t.Fatal("process accepted despite exact path mismatch")
	}
	callback := windowCallback
	for i := 0; i < 32; i++ {
		if _, err := windowSnapshot(map[uint32]bool{}); err != nil {
			t.Fatal(err)
		}
	}
	if windowCallback != callback {
		t.Fatal("new trampoline allocated per sample")
	}
}
