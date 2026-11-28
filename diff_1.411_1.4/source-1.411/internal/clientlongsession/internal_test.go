package clientlongsession

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

const testToken = "0123456789abcdef0123456789abcdef"

func testFiletime(ms int64) uint64 { return uint64(ms+11644473600000) * 10000 }
func numericRow(seq, elapsed int64) string {
	cols := strings.Split(UIColumns, "\t")
	v := make([]string, len(cols))
	for i := range v {
		v[i] = "0"
	}
	v[0] = strconv.FormatInt(seq, 10)
	v[1] = strconv.FormatInt(elapsed, 10)
	for i, name := range cols {
		if name == "clock_kind" || name == "hook_kind" {
			v[i] = "1"
		}
		if name == "gc_objects" {
			v[i] = "-1"
		}
	}
	return strings.Join(v, "\t")
}
func writeUIFixture(t *testing.T, dir string, pid uint32, start int64, token, rows string) string {
	t.Helper()
	path := filepath.Join(dir, fmt.Sprintf("ui-%d-%d.tsv", pid, start))
	b := fmt.Sprintf("#qqt-long-session-ui\t1\t%d\t%s\t%d\n%s\n%s", pid, token, start, UIColumns, rows)
	if err := os.WriteFile(path, []byte(b), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestUIAssociationPreservesAllNumbersAndRejectsPIDReuse(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	start := now.Add(-time.Second).UnixMilli()
	id := Identity{123, testFiletime(start - 500)}
	writeUIFixture(t, dir, id.PID, start, testToken, numericRow(1, 1000)+"\n")
	r := newInternalReader(dir, testToken)
	r.Refresh()
	s := r.Sample(id, now)
	if s.Status != "sampled" || len(s.Values) != 40 || s.Values["gc_objects"] != -1 || s.Values["callback_count"] != 0 {
		t.Fatalf("raw numeric values changed: %+v", s)
	}
	reused := Identity{id.PID, testFiletime(start + 100)}
	if r.Sample(reused, now).Values != nil {
		t.Fatal("old UI file accepted by reused PID")
	}
	wrong := newInternalReader(dir, strings.Repeat("a", 32))
	wrong.Refresh()
	if wrong.Sample(id, now).Values != nil {
		t.Fatal("wrong token accepted")
	}
	if r.Sample(Identity{124, id.Created}, now).Values != nil {
		t.Fatal("wrong PID accepted")
	}
	s = r.Sample(id, now.Add(20*time.Second))
	if s.Status != "stale" || *s.AgeMS < 20000 {
		t.Fatal("stale sample presented as current")
	}
}

func TestUIParserRejectsFreeTextColumnsAndPartialRows(t *testing.T) {
	good := numericRow(1, 100)
	for _, bad := range []string{good + "\troomname", strings.Replace(good, "\t", "\tchat\t", 1), strings.Replace(good, "\t", "\t1.5\t", 1), strings.Repeat("1", 2049)} {
		if _, ok := parseUIRow(bad); ok {
			t.Fatal("non-contract row accepted")
		}
	}
	dir := t.TempDir()
	now := time.Now()
	start := now.UnixMilli() - 2000
	id := Identity{2, testFiletime(start - 1)}
	path := writeUIFixture(t, dir, 2, start, testToken, good)
	r := newInternalReader(dir, testToken)
	r.Refresh()
	if r.Sample(id, now).Values != nil {
		t.Fatal("partial write accepted")
	}
	b, _ := os.ReadFile(path)
	os.WriteFile(path, append(b, '\n'), 0600)
	r.Refresh()
	if r.Sample(id, now).Values == nil {
		t.Fatal("complete row not accepted")
	}
	old := time.UnixMilli(start - 1000)
	os.Chtimes(path, old, old)
	r = newInternalReader(dir, testToken)
	r.Refresh()
	if r.Sample(id, now).Values != nil {
		t.Fatal("mtime before process birth accepted")
	}
}

func TestUIReaderLimitsFilesAndAggregateBytes(t *testing.T) {
	dir := t.TempDir()
	path := writeUIFixture(t, dir, 1, time.Now().UnixMilli(), testToken, "")
	f, err := os.OpenFile(path, os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.Truncate((2 << 20) + 1); err != nil {
		t.Fatal(err)
	}
	f.Close()
	r := newInternalReader(dir, testToken)
	r.Refresh()
	if r.Status != "source_size_limit" || len(r.Files) != 0 {
		t.Fatal("oversized UI source accepted")
	}
	if _, _, ok := uiFilename("ui-12-123.tsv.bak"); ok {
		t.Fatal("unexpected filename")
	}
	if _, _, ok := uiFilename("ui-12-123-3.tsv"); ok {
		t.Fatal("third segment accepted")
	}
	if _, _, ok := uiFilename("ui-12-123-2.tsv"); !ok {
		t.Fatal("second segment rejected")
	}
}

func TestUICachedValuesNeverMaskNewInvalidSource(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	start := now.UnixMilli() - 2000
	id := Identity{5, testFiletime(start - 1)}
	path := writeUIFixture(t, dir, 5, start, testToken, numericRow(1, 100)+"\n")
	r := newInternalReader(dir, testToken)
	r.Refresh()
	if r.Sample(id, now).Values == nil {
		t.Fatal("initial source rejected")
	}
	f, _ := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
	f.WriteString("not numeric\n")
	f.Close()
	r.Refresh()
	if s := r.Sample(id, now); s.Status != "invalid_numeric_row" || s.Values != nil {
		t.Fatal("cached valid values masked malformed new data")
	}
	writeUIFixture(t, dir, 5, start, strings.Repeat("a", 32), numericRow(2, 200)+"\n")
	r.Refresh()
	if s := r.Sample(id, now); s.Status != "invalid_header" || s.Values != nil {
		t.Fatal("cached values masked changed token")
	}
}

func TestUIGCEnabledWaitingEnumIsPreserved(t *testing.T) {
	names := strings.Split(UIColumns, "\t")
	parts := strings.Split(numericRow(1, 100), "\t")
	for i, name := range names {
		if name == "gc_status" {
			parts[i] = "4"
		}
	}
	if row, ok := parseUIRow(strings.Join(parts, "\t")); !ok || row["gc_status"] != 4 {
		t.Fatal("GC enabled, waiting for first sample rejected")
	}
	for i, name := range names {
		if name == "gc_status" {
			parts[i] = "5"
		}
	}
	if _, ok := parseUIRow(strings.Join(parts, "\t")); ok {
		t.Fatal("unknown GC enum accepted")
	}
}
