package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestSingleInstanceLockReleasesWithoutDeletingLockFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "review.lock")
	first, err := acquireLock(path)
	if err != nil {
		t.Fatal(err)
	}
	second, err := acquireLock(path)
	if err == nil {
		second()
		first()
		t.Fatal("simultaneous reviewer lock unexpectedly accepted")
	}
	first()
	again, err := acquireLock(path)
	if err != nil {
		t.Fatal("closed reviewer left a stale lock")
	}
	again()
}

func TestAuditRotationKeepsAtMostThreeBoundedFiles(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "review.jsonl")
	w, err := openAudit(path, filepath.Join(dir, "different.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	data := bytes.Repeat([]byte("x"), 1<<20)
	for i := 0; i < 17; i++ {
		if _, err := w.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	w.Close()
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 3 {
		t.Fatalf("expected current and two backups, got %d: %v", len(files), err)
	}
	for _, file := range files {
		info, err := file.Info()
		if err != nil || info.Size() > maxLogBytes {
			t.Fatalf("unbounded log: %v %v", file.Name(), err)
		}
	}
}

func TestAuditCannotOpenDatabaseAsLog(t *testing.T) {
	path := filepath.Join(t.TempDir(), "game.sqlite")
	if err := os.WriteFile(path, []byte("fixture database"), 0600); err != nil {
		t.Fatal(err)
	}
	if w, err := openAudit(path, path); err == nil {
		w.Close()
		t.Fatal("database path accepted as audit log")
	}
}
