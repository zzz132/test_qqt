package playerdiagnostics

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSanitizePreservesCrashEvidence(t *testing.T) {
	cases := []string{
		`{"Password":"SECRET-ONE","nested":{"api_key":"SECRET-TWO"},"error":"0x0303010F","uin":12345}`,
		"{\"token\":\"SECRET-THREE\"}\n{\"status\":\"EXCEPTION_ACCESS_VIOLATION\"}",
		`password='SECRET FOUR with spaces'; reason=0xC0000005`,
		"Authorization: Bearer SECRET-FIVE\nfault=0x0303010F",
		`GET /?token=SECRET-SIX&reason=0xC0000005`,
		`{"\u0050assword":"SECRET-SEVEN","error":"EXCEPTION_ACCESS_VIOLATION"}`,
		"password=\"SECRET-EIGHT\ncontinued\"\nexception=0xC0000005",
		`{"error":"EXCEPTION_ACCESS_VIOLATION","path":"C:\\Users\\PRIVATE-NAME\\Game\\Client.exe"}`,
		`key user_ABCDEFGHIJKLMNO123456789 and sk-ABCDEFGHIJKLMNO123456789 0xC0000005`,
	}
	for _, input := range cases {
		result := SanitizeText(input, `C:\Users\PRIVATE-NAME\Game`)
		for _, secret := range []string{"SECRET", "PRIVATE-NAME", "user_ABCDEFGHI", "sk-ABCDEFGHI", "12345"} {
			if strings.Contains(result, secret) {
				t.Fatalf("secret retained for %q: %s", input, result)
			}
		}
		if strings.Contains(input, "0x0303010F") && !strings.Contains(result, "0x0303010F") {
			t.Fatal("fault address lost")
		}
		if result != SanitizeText(input, `C:\Users\PRIVATE-NAME\Game`) {
			t.Fatal("stateful sanitizer")
		}
	}
}
func TestUTF16CrashText(t *testing.T) {
	text := []byte{0xff, 0xfe, 'A', 0, 'V', 0, ':', 0, ' ', 0, '0', 0, 'x', 0, '0', 0, '3', 0}
	if got := decodeText(text); got != "AV: 0x03" {
		t.Fatalf("decoded %q", got)
	}
}
func TestExportArchiveIsScopedRedactedAndReadable(t *testing.T) {
	root := t.TempDir()
	output := t.TempDir()
	put := func(relative, text string) {
		p := filepath.Join(root, filepath.FromSlash(relative))
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	put("runtime/client-patched/Client.exe", "MZ-fixture-never-executed")
	put("runtime/client-patched/log.txt", "QQTang 5.2 Beta1 Build1\nEXCEPTION_ACCESS_VIOLATION\n出错地址：0x0303010F\npassword='SENSITIVE CRASH VALUE'\n")
	put("runtime/client-patched/LoginInfo.ini", "SENSITIVE-LOGIN-FILE")
	put("runtime/data/qqtang.sqlite", "SENSITIVE-DATABASE")
	put("configs/gm-auth.json", "SENSITIVE-GM")
	put("runtime/logs/local-login-immediate.ready.json", "SENSITIVE-LOGIN-READY")
	put("runtime/logs/launcher-ui.log", `{"token":"SENSITIVE-TOKEN","result":"render_started"}`)
	put("runtime/client-patched/config/GameCFG.ini", "[options]\nlimitfps=128\npassword=SENSITIVE-CONFIG\n[Timing]\nlocal1024Enabled=1\n")
	put("release-manifest.json", `{"product_version":"1.31.0.0","initial_accounts":["SENSITIVE-SEED"],"files":[]}`)
	result, err := Export(root, output)
	if err != nil {
		t.Fatal(err)
	}
	if result.CrashReports != 1 || result.Processes != 0 {
		t.Fatalf("report %+v", result)
	}
	archive, err := zip.OpenReader(result.Archive)
	if err != nil {
		t.Fatal(err)
	}
	defer archive.Close()
	names := map[string][]byte{}
	for _, file := range archive.File {
		if strings.Contains(file.Name, "..") || strings.HasPrefix(file.Name, "/") {
			t.Fatal("unsafe zip path")
		}
		reader, err := file.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(reader)
		reader.Close()
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(data, []byte("SENSITIVE")) {
			t.Fatalf("secret in %s", file.Name)
		}
		names[file.Name] = data
	}
	if !bytes.Contains(names["logs/runtime/client-patched/log.txt"], []byte("0x0303010F")) {
		t.Fatal("crash evidence absent")
	}
	if !bytes.Contains(names["frame-and-display-settings.json"], []byte("128")) {
		t.Fatal("FPS absent")
	}
	if _, ok := names["module-files.json"]; !ok {
		t.Fatal("modules absent")
	}
	var summary map[string]any
	if json.Unmarshal(names["导出摘要.json"], &summary) != nil || summary["recipient"] != "924162422-海豚" {
		t.Fatal("recipient absent")
	}
	if _, err := os.Stat(result.Archive + ".partial"); !os.IsNotExist(err) {
		t.Fatal("partial output remains")
	}
	if got, err := os.ReadFile(filepath.Join(root, "runtime/client-patched/LoginInfo.ini")); err != nil || string(got) != "SENSITIVE-LOGIN-FILE" {
		t.Fatal("source changed")
	}
}
