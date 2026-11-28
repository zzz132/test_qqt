//go:build windows

package launcherapp

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestLoginNoticeReachesGameWorkingDirectory(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/login-notice" {
			http.NotFound(w, r)
			return
		}
		io.WriteString(w, `{"version":1,"revision":1,"enabled":true,"title":"公告","body":"测试正文","updated_at":""}`)
	}))
	defer server.Close()

	manager := &Manager{root: t.TempDir()}
	manager.updateLoginNotice(server.URL)
	// The native login screen opens this path relative to Client.exe.
	file := filepath.Join(manager.paths().clientRoot, "object", "ui", "login", "qqt_login_notice.txt")
	got, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "1\n公告\n测试正文" {
		t.Fatalf("unexpected game notice %q", got)
	}
}
