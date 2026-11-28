package probe

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRotatingLogFlushesQuietTrafficBeforeClose(t *testing.T) {
	path := filepath.Join(t.TempDir(), "server.jsonl")
	writer, err := openRotatingLogFile(path, 1<<20, 3)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	const event = "{\"event\":\"adventure_entry\"}\n"
	if _, err := writer.Write([]byte(event)); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if string(data) == event {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("quiet diagnostic never flushed: %q", data)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := writer.Write([]byte(event)); err == nil {
		t.Fatal("closed log accepted a record")
	}
}

func TestRotatingLogBoundsFilesAndKeepsCompleteRecords(t *testing.T) {
	path := filepath.Join(t.TempDir(), "server.jsonl")
	const maxSize = 160
	writer, err := openRotatingLogFile(path, maxSize, 2)
	if err != nil {
		t.Fatal(err)
	}
	for index := 0; index < 100; index++ {
		if _, err := fmt.Fprintf(writer, "{\"event\":\"packet\",\"sequence\":%d}\n", index); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{path, path + ".1", path + ".2"} {
		info, err := os.Stat(name)
		if err != nil {
			t.Fatal(err)
		}
		if info.Size() > maxSize {
			t.Fatalf("%s is %d bytes, limit %d", name, info.Size(), maxSize)
		}
		file, err := os.Open(name)
		if err != nil {
			t.Fatal(err)
		}
		scanner := bufio.NewScanner(file)
		for scanner.Scan() {
			var event map[string]any
			if err := json.Unmarshal(scanner.Bytes(), &event); err != nil {
				t.Fatalf("partial JSONL record in %s: %v", name, err)
			}
		}
		if err := scanner.Err(); err != nil {
			t.Fatal(err)
		}
		file.Close()
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(data, []byte(`"sequence":99`)) {
		t.Fatal("newest event was not retained")
	}
}

func TestRotatingLogTrimsPreexistingOversizedFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "server.jsonl")
	var old bytes.Buffer
	for index := 0; index < 100; index++ {
		fmt.Fprintf(&old, "{\"sequence\":%d}\n", index)
	}
	if err := os.WriteFile(path, old.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	writer, err := openRotatingLogFile(path, 100, 2)
	if err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) > 100 || !bytes.Contains(data, []byte(`"sequence":99`)) || data[0] != '{' {
		t.Fatalf("old log tail was not trimmed to complete recent events: %q", data)
	}
}
