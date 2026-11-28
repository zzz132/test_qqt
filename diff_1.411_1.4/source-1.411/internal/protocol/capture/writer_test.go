package capture

import (
	"bufio"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestOpenLimitedStopsBeforeWritingPartialRecord(t *testing.T) {
	path := filepath.Join(t.TempDir(), "capture.jsonl")
	const limit = 700
	writer, err := OpenLimited(path, limit)
	if err != nil {
		t.Fatal(err)
	}
	record := NewRecord(time.Now(), "tcp-1", "client_to_server", "tcp", "local", "remote", make([]byte, 40))
	written := 0
	for {
		err := writer.Write(record)
		if errors.Is(err, ErrLimitReached) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		written++
	}
	if written == 0 {
		t.Fatal("limit rejected the first record")
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() > limit {
		t.Fatalf("capture grew to %d bytes, limit %d", info.Size(), limit)
	}
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	lines := 0
	for scanner.Scan() {
		lines++
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	if lines != written {
		t.Fatalf("complete records = %d, want %d", lines, written)
	}
	writer, err = OpenLimited(path, limit)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	if err := writer.Write(record); !errors.Is(err, ErrLimitReached) {
		t.Fatalf("reopened capture bypassed limit: %v", err)
	}
}
