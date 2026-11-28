//go:build windows

package framewatch

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"
)

func TestReportCarriesPresentationAndExplicitNoData(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"版本与环境.json", "时序样本.jsonl", "摘要.json", "诊断摘要.txt", "画面提交.jsonl"} {
		if e := os.WriteFile(filepath.Join(dir, name), nil, 0600); e != nil {
			t.Fatal(e)
		}
	}
	if e := writeJSON(filepath.Join(dir, "画面提交摘要.json"), newPresentationSummary()); e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(t.TempDir(), "report.zip")
	if e := zipReport(dir, path); e != nil {
		t.Fatal(e)
	}
	z, e := zip.OpenReader(path)
	if e != nil {
		t.Fatal(e)
	}
	defer z.Close()
	if len(z.File) != 6 {
		t.Fatal("missing presentation status/data")
	}
}

func TestPresentationCollectorFileHeldReadOnly(t *testing.T) {
	// Valid release pin is exercised only when explicitly supplied locally.
	exe := os.Getenv("QQT_PRESENT_TEST_COLLECTOR")
	if exe == "" {
		t.Skip("official collector not supplied")
	}
	f, e := openPresentationCollector(exe)
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	w, e := os.OpenFile(exe, os.O_WRONLY, 0600)
	if e == nil {
		w.Close()
		t.Fatal("collector can be replaced while executing")
	}
}
