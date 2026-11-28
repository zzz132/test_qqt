//go:build windows

package clientadmission

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRuntimeAdmissionPagedReaderBoundsCancellationAndCache(t *testing.T) {
	data := bytes.Repeat([]byte{0x31, 0x32, 0x33, 0x34, 0x35}, 500000)
	path := imageFile(t, "ordinary.bin", data)
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	r := &contextReader{ctx: context.Background(), file: f, size: int64(len(data)), pages: make(map[int64][]byte)}
	for _, offset := range []int64{0, 16380, int64(len(data) - 17)} {
		b := make([]byte, 17)
		if n, err := r.ReadAt(b, offset); err != nil || n != len(b) || !bytes.Equal(b, data[offset:offset+17]) {
			t.Fatalf("cross-page or tail read: %d %v", n, err)
		}
	}
	for offset := int64(0); offset < int64(len(data)); offset += 16384 {
		if _, err := r.ReadAt(make([]byte, 1), offset); err != nil || len(r.pages) > 128 {
			t.Fatalf("cache bounds: %d %v", len(r.pages), err)
		}
	}
	if n, err := r.ReadAt(make([]byte, 4), int64(len(data)-2)); n != 2 || !errors.Is(err, io.EOF) {
		t.Fatalf("short tail was not bounded: %d %v", n, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r.ctx = ctx
	if _, err := r.ReadAt(make([]byte, 1), 0); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled read continued: %v", err)
	}
}

func imageFile(t *testing.T, name string, b []byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, b, 0600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestRuntimeAdmissionDenyRecognizedProgramsRegardlessOfFilename(t *testing.T) {
	for _, tc := range []struct {
		name  string
		image []byte
	}{
		{"renamed.exe", fixtureCoreImport(false, false)},
		{"ordinary.dll", fixtureCoreExports()},
		{"unrelated.tmp", fixtureStaticRuntime(0x220, 0x1000)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := imageFile(t, tc.name, tc.image)
			s := NewScanner()
			r := s.scan(context.Background(), []processImages{{[]string{p}, func() bool { return true }}}, nil)
			if r.Allowed() || r.Verdict != Denied || r.Reason == "" {
				t.Fatalf("%+v", r)
			}
			raw, _ := json.Marshal(r)
			if strings.Contains(string(raw), p) || strings.Contains(string(raw), tc.name) {
				t.Fatal("report leaked a process path")
			}
			if r.Message() == "" {
				t.Fatal("missing local explanation")
			}
		})
	}
}

func TestRuntimeAdmissionDoesNotUseExtensionOrStoredSources(t *testing.T) {
	for _, name := range []string{"krnln.fnr", "source.e", "ordinary.exe"} {
		p := imageFile(t, name, fixtureImage(false, 0x1000))
		stored := filepath.Join(filepath.Dir(p), "unopened.e")
		if err := os.WriteFile(stored, []byte("not running"), 0600); err != nil {
			t.Fatal(err)
		}
		r := NewScanner().scan(context.Background(), []processImages{{[]string{p}, func() bool { return true }}}, nil)
		if !r.Allowed() || r.Images != 1 {
			t.Fatalf("filename or unrelated source affected policy: %+v", r)
		}
	}
}

func TestRuntimeAdmissionIncompleteNeverPasses(t *testing.T) {
	for _, mode := range []string{"missing", "malformed", "snapshot", "deadline", "nonlocal"} {
		t.Run(mode, func(t *testing.T) {
			p := imageFile(t, "normal.exe", fixtureImage(false, 0x1000))
			var snapshotErr error
			ctx := context.Background()
			switch mode {
			case "missing":
				os.Remove(p)
			case "malformed":
				if err := os.WriteFile(p, []byte("MZ"), 0600); err != nil {
					t.Fatal(err)
				}
			case "snapshot":
				snapshotErr = errors.New("unavailable")
			case "deadline":
				expired, cancel := context.WithCancel(ctx)
				cancel()
				ctx = expired
			case "nonlocal":
				p = `\\server\unread.exe`
			}
			r := NewScanner().scan(ctx, []processImages{{[]string{p}, func() bool { return true }}}, snapshotErr)
			if r.Allowed() || r.Verdict != Incomplete {
				t.Fatalf("%+v", r)
			}
		})
	}
}

func TestRuntimeAdmissionExitedProcessAndRetry(t *testing.T) {
	p := imageFile(t, "renamed.dll", fixtureCoreExports())
	s := NewScanner()
	r := s.scan(context.Background(), []processImages{{[]string{p}, func() bool { return false }}}, nil)
	if !r.Allowed() || r.Images != 0 {
		t.Fatalf("exited process: %+v", r)
	}
	r = s.scan(context.Background(), []processImages{{[]string{p}, func() bool { return true }}}, nil)
	if r.Verdict != Denied {
		t.Fatalf("live process: %+v", r)
	}
	r = s.scan(context.Background(), nil, nil)
	if !r.Allowed() {
		t.Fatalf("old match persisted after source exited: %+v", r)
	}
}

func TestRuntimeAdmissionCacheBoundedAndInvalidated(t *testing.T) {
	p := imageFile(t, "program.exe", fixtureImage(false, 0x1000))
	targets := []processImages{{[]string{p, p}, func() bool { return true }}}
	s := NewScanner()
	first := s.scan(context.Background(), targets, nil)
	second := s.scan(context.Background(), targets, nil)
	if !first.Allowed() || first.Images != 1 || second.CacheHits != 1 {
		t.Fatalf("%+v %+v", first, second)
	}
	if err := os.WriteFile(p, fixtureCoreExports(), 0600); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(time.Second)
	if err := os.Chtimes(p, later, later); err != nil {
		t.Fatal(err)
	}
	if r := s.scan(context.Background(), targets, nil); r.Verdict != Denied || r.CacheHits != 0 {
		t.Fatalf("stale clear cache: %+v", r)
	}
	for key, value := range s.cache {
		value.expires = time.Time{}
		s.cache[key] = value
	}
	if r := s.scan(context.Background(), targets, nil); r.Verdict != Denied || r.CacheHits != 0 {
		t.Fatalf("expired cache reused: %+v", r)
	}
}
