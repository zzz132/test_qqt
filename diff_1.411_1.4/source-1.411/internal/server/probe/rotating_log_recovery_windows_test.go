package probe

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRotatingLogRecoversWindowsReaderLocks(t *testing.T) {
	for _, suffix := range []string{"", ".1", ".2", ".3"} {
		t.Run("locked"+suffix, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "server.jsonl")
			for i := 1; i <= 3; i++ {
				if err := os.WriteFile(fmt.Sprintf("%s.%d", path, i), []byte(fmt.Sprintf("{\"old\":%d}\n", i)), 0600); err != nil {
					t.Fatal(err)
				}
			}
			w, err := openRotatingLogFile(path, 48, 3)
			if err != nil {
				t.Fatal(err)
			}
			defer w.Close()
			var diagnostics bytes.Buffer
			w.mu.Lock()
			w.diagnostics = &diagnostics
			w.mu.Unlock()
			before := []byte("{\"event\":\"before_rotation\"}\n")
			if _, err := w.Write(before); err != nil {
				t.Fatal(err)
			}
			reader, err := os.Open(path + suffix)
			if err != nil {
				t.Fatal(err)
			}
			defer reader.Close()
			if _, err := w.Write([]byte("{\"event\":\"rotation_trigger\"}\n")); err == nil {
				t.Fatal("expected Windows sharing violation")
			}
			w.mu.Lock()
			step := w.rotationStep
			w.mu.Unlock()
			for retry := 0; retry < 3; retry++ {
				w.mu.Lock()
				w.retryAt = time.Time{}
				w.mu.Unlock()
				if _, err := w.Write([]byte("{}\n")); err == nil {
					t.Fatal("locked rotation unexpectedly succeeded")
				}
				w.mu.Lock()
				gotStep := w.rotationStep
				w.mu.Unlock()
				if gotStep != step {
					t.Fatal("retry repeated completed backup moves")
				}
			}
			if err := reader.Close(); err != nil {
				t.Fatal(err)
			}
			// Exercise background recovery with no incoming records.
			deadline := time.Now().Add(4 * time.Second)
			for {
				w.mu.Lock()
				recovered := w.flushErr == nil && w.file != nil
				w.mu.Unlock()
				if recovered {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("quiet writer never recovered after lock release")
				}
				time.Sleep(20 * time.Millisecond)
			}
			if _, err := w.Write([]byte("{\"event\":\"after_recovery\"}\n")); err != nil {
				t.Fatal(err)
			}
			if err := w.Close(); err != nil {
				t.Fatal(err)
			}
			for _, s := range []string{"", ".1", ".2", ".3"} {
				info, err := os.Stat(path + s)
				if err != nil || info.Size() > 48 {
					t.Fatalf("invalid retained file %s: %v", s, err)
				}
			}
			old, _ := os.ReadFile(path + ".1")
			if !bytes.Equal(old, before) {
				t.Fatalf("previous current file changed: %q", old)
			}
			for i := 2; i <= 3; i++ {
				data, _ := os.ReadFile(fmt.Sprintf("%s.%d", path, i))
				if string(data) != fmt.Sprintf("{\"old\":%d}\n", i-1) {
					t.Fatalf("backup %d advanced more than once: %q", i, data)
				}
			}
			data, _ := os.ReadFile(path)
			if !bytes.Contains(data, []byte("after_recovery")) {
				t.Fatal("new records not written")
			}
			if bytes.Count(diagnostics.Bytes(), []byte("server_log_write_failed")) != 1 || bytes.Count(diagnostics.Bytes(), []byte("server_log_write_recovered")) != 1 {
				t.Fatalf("diagnostics not throttled or recovery missing: %s", diagnostics.Bytes())
			}
		})
	}
}

func TestRotatingLogCloseWhileRecoveryPending(t *testing.T) {
	path := filepath.Join(t.TempDir(), "server.jsonl")
	w, err := openRotatingLogFile(path, 16, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	if _, err = w.Write([]byte("{\"first\":1}\n")); err != nil {
		t.Fatal(err)
	}
	reader, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	if _, err = w.Write([]byte("{\"second\":2}\n")); err == nil {
		t.Fatal("expected rotation failure")
	}
	if err = w.Close(); err == nil {
		t.Fatal("close must report the pending failure")
	}
	select {
	case <-w.stop:
	default:
		t.Fatal("recovery ticker was not stopped")
	}
	reader.Close()
	if _, err = w.Write([]byte("{}\n")); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("closed writer accepted recovery: %v", err)
	}
}

func TestRotatingLogReopensAfterFlushFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "server.jsonl")
	w, err := openRotatingLogFile(path, 256, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	first := "{\"complete\":1}\n"
	w.mu.Lock()
	_, err = w.file.WriteString(first + "{\"partial\":")
	if err == nil {
		err = w.file.Close()
	}
	w.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = w.Write([]byte("{\"buffered\":1}\n")); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(4 * time.Second)
	for {
		w.mu.Lock()
		failed := w.flushErr != nil
		w.mu.Unlock()
		if failed {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("failed flush not detected")
		}
		time.Sleep(10 * time.Millisecond)
	}
	w.mu.Lock()
	w.retryAt = time.Time{}
	w.mu.Unlock()
	if _, err = w.Write([]byte("{\"recovered\":1}\n")); err != nil {
		t.Fatal(err)
	}
	if err = w.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != first+"{\"recovered\":1}\n" {
		t.Fatalf("complete records not preserved: %q %v", data, err)
	}
}
