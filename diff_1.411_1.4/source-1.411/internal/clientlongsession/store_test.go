package clientlongsession

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRotationRetainsCompleteRecordsAndRefusesExistingSession(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "capture")
	s, err := NewStore(dir, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	s.maxSegment = 512
	for i := 0; i < 80; i++ {
		if err = s.Write(Record{Schema: 1, Event: "sample", ElapsedMS: int64(i), Info: strings.Repeat("x", 80)}); err != nil {
			t.Fatal(err)
		}
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	files, _ := os.ReadDir(dir)
	if len(files) != 4 {
		t.Fatalf("retained %d segments", len(files))
	}
	for _, f := range files {
		b, err := os.ReadFile(filepath.Join(dir, f.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if len(b) > 512 || len(b) == 0 || b[len(b)-1] != '\n' {
			t.Fatal("partial or oversized segment")
		}
		for _, line := range strings.Split(strings.TrimSuffix(string(b), "\n"), "\n") {
			if !json.Valid([]byte(line)) {
				t.Fatal("rotation split JSON")
			}
		}
	}
	if s.Removed == 0 || s.Written <= s.Removed {
		t.Fatal("rotation accounting incorrect")
	}
	if _, err = NewStore(dir, time.Now()); err == nil {
		t.Fatal("existing session accepted")
	}
	if logSegmentCount*logSegmentBytes+(1<<20)+MaxInternalBytes >= MaxSessionBytes {
		t.Fatal("session storage budget exceeded")
	}
	var retained int64
	for _, f := range files {
		fi, err := f.Info()
		if err != nil {
			t.Fatal(err)
		}
		retained += fi.Size()
	}
	t.Logf("actual small-segment rotation: written=%d removed=%d retained=%d cap=%d; production hard ceiling=%d < session limit=%d (includes UI4MiB+metadata1MiB)", s.Written, s.Removed, retained, 4*512, logSegmentCount*logSegmentBytes+(1<<20)+MaxInternalBytes, MaxSessionBytes)
}

func TestBoundedRecordsMetadataAndNoArbitraryFiles(t *testing.T) {
	s, err := NewStore(filepath.Join(t.TempDir(), "s"), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if s.Write(Record{Event: "test", Info: strings.Repeat("x", maxRecordBytes)}) == nil {
		t.Fatal("oversized record accepted")
	}
	if s.Metadata("../../escape", nil) == nil {
		t.Fatal("arbitrary metadata path")
	}
	if s.Metadata("summary.json", strings.Repeat("x", 513<<10)) == nil {
		t.Fatal("oversized summary")
	}
	if err = s.Metadata("summary.json", map[string]string{"status": "bounded"}); err != nil {
		t.Fatal(err)
	}
	if s.Metadata("summary.json", nil) == nil {
		t.Fatal("metadata overwritten")
	}
}
