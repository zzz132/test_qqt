package netdiag

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func defaultFixtureFiles() map[string]string {
	return map[string]string{
		"configs/network.json": `{"schema_version":3,"mode":"local","server_ip":"203.0.113.10","client_server_ip":"203.0.113.10"}`,
		"runtime/client-patched/DirCfg.ini": "[Dir0]\r\nDirIP=203.0.113.10\r\nDirPort=18080\r\n" +
			"[Dir1]\r\nDirIP=203.0.113.10\r\nDirPort=18000\r\n",
		"runtime/client-patched/p2psvrInfo.ini": "[public]\r\ntcpip=203.0.113.10\r\ntcpport=18443\r\nudpip=203.0.113.10\r\nudpport=18000\r\nstunip=203.0.113.10\r\nstunport=18000\r\n",
		"runtime/client-patched/caserver.ini":   "[public]\r\nip=203.0.113.10\r\nport=18080\r\n",
		"runtime/client-patched/webserver.ini":  "[public]\r\nip=203.0.113.10\r\nport=18080\r\n",
	}
}

func fixtureRoot(t *testing.T, files map[string]string) (string, *os.Root, string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "QQTang-Client.exe"), []byte("stub"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "configs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "runtime", "client-patched"), 0o755); err != nil {
		t.Fatal(err)
	}
	for relative, content := range files {
		full := filepath.Join(dir, filepath.FromSlash(relative))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	root, final, err := OpenInstallRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	return dir, root, final
}

func sampleReport() *Report {
	return &Report{
		SchemaVersion:  SchemaVersion,
		ToolVersion:    ToolVersion,
		GeneratedAt:    time.Date(2026, 11, 6, 15, 30, 0, 0, time.FixedZone("CST", 8*3600)),
		RunID:          "ABC123",
		Role:           string(RoleJoiner),
		RoleLabel:      RoleLabel(RoleJoiner),
		Stage:          string(StageReceive),
		StageLabel:     StageLabel(StageReceive),
		CommonCode:     "AB12",
		PlannedSeconds: 60,
		ActualSeconds:  60,
		Privacy:        PrivacyStatement,
		Root:           RootEvidence{Found: true, Source: "工具所在目录", LauncherPresent: true, ConfigsPresent: true},
		Modules: []ModuleFingerprint{{
			Component:    "游戏客户端",
			RelativePath: "runtime/client-patched/Client.exe",
			Status:       ModuleOK,
			Size:         14041088,
			SHA256:       "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789",
		}},
	}
}

func hasNote(notes []ConfigNote, severity, fragment string) bool {
	for _, note := range notes {
		if note.Severity == severity && strings.Contains(note.Text, fragment) {
			return true
		}
	}
	return false
}
