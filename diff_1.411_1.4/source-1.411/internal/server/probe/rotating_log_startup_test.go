package probe

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNightLogStartupRepairBeforeFirstAppend(t *testing.T) {
	const old = "{\"old\":1}\n"
	const next = "{}\n"
	cases := []struct {
		name, initial, retained string
		max                     int64
		missing                 bool
	}{
		{"missing", "", "", 64, true}, {"empty", "", "", 64, false},
		{"complete", old + old, old + old, 64, false}, {"crlf", "{\"old\":1}\r\n", "{\"old\":1}\r\n", 64, false},
		{"partial_after_complete", old + old + "{\"cut\":", old + old, 64, false},
		{"no_complete_line", "{\"cut\":", "", 64, false},
		{"json_without_newline", "{\"old\":1}", "", 64, false},
		{"exact_limit_partial", old + strings.Repeat("x", 64-len(old)), old, 64, false},
		{"partial_spans_scan_chunks", old + strings.Repeat("x", 70000), old, 128 * 1024, false},
		{"oversized_partial", strings.Repeat(old, 9) + "{\"x\"", strings.Repeat(old, 5), 64, false},
		{"oversized_complete", strings.Repeat(old, 9), strings.Repeat(old, 6), 64, false},
		{"oversized_no_complete", strings.Repeat("x", 90), "", 64, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "synthetic-startup.jsonl")
			t.Logf("synthetic fixture only: %s", path)
			if !tc.missing {
				if err := os.WriteFile(path, []byte(tc.initial), 0600); err != nil {
					t.Fatal(err)
				}
			}
			history := map[string][]byte{path + ".1": []byte("{\"history\":1}\n"), path + ".2": []byte("{\"history\":2}\n")}
			for p, data := range history {
				if err := os.WriteFile(p, data, 0600); err != nil {
					t.Fatal(err)
				}
			}
			w, err := openRotatingLogFile(path, tc.max, 2)
			if err != nil {
				t.Fatal(err)
			}
			defer w.Close()
			if n, err := w.Write([]byte(next)); err != nil || n != len(next) {
				t.Fatal(n, err)
			}
			if err := w.Close(); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			for lineNo, line := range bytes.Split(bytes.TrimSuffix(data, []byte{'\n'}), []byte{'\n'}) {
				if !json.Valid(line) {
					preview := line
					if len(preview) > 96 {
						preview = preview[:96]
					}
					t.Fatalf("first appended record joined an unfinished startup line: line=%d bytes=%d preview=%q", lineNo, len(line), preview)
				}
			}
			want := []byte(tc.retained + next)
			if !bytes.Equal(data, want) {
				t.Fatalf("complete startup records changed: got_bytes=%d want_bytes=%d got=%q", len(data), len(want), data)
			}
			w.mu.Lock()
			size := w.size
			w.mu.Unlock()
			if size != int64(len(want)) {
				t.Fatalf("tracked size=%d want=%d", size, len(want))
			}
			for p, want := range history {
				got, err := os.ReadFile(p)
				if err != nil || !bytes.Equal(got, want) {
					t.Fatal("startup unexpectedly changed historical backup", p, err)
				}
			}
			if info, err := os.Stat(path); err != nil || info.Size() > tc.max {
				t.Fatal("invalid final size", info, err)
			}
		})
	}
}
