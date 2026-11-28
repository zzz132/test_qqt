package gm

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func loginNoticeTestServer(t *testing.T) *Server {
	t.Helper()
	credentials, err := NewCredentials("editor", "fixture-secret")
	if err != nil {
		t.Fatal(err)
	}
	return &Server{credentials: credentials, settings: NewSettingsStore(filepath.Join(t.TempDir(), "settings.json"))}
}
func noticeRequest(s *Server, method, path, body string, auth bool, origin string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://example.test"+path, strings.NewReader(body))
	if auth {
		r.SetBasicAuth("editor", "fixture-secret")
	}
	if origin != "" {
		r.Header.Set("Origin", origin)
	}
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	return w
}
func TestLoginNoticeAuthenticationPublishRestartAndPrivacy(t *testing.T) {
	s := loginNoticeTestServer(t)
	if w := noticeRequest(s, "GET", "/gm/api/login-notice", "", false, ""); w.Code != 401 {
		t.Fatalf("GM unprotected: %d", w.Code)
	}
	input := `{"expected_revision":0,"enabled":false,"title":"secret draft title","body":"private unpublished content"}`
	if w := noticeRequest(s, "POST", "/gm/api/login-notice", input, true, "https://evil.test"); w.Code != 403 {
		t.Fatalf("cross-origin accepted %d", w.Code)
	}
	if w := noticeRequest(s, "POST", "/gm/api/login-notice", input, true, ""); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	w := noticeRequest(s, "GET", "/api/login-notice", "", false, "")
	if w.Code != 200 || strings.Contains(w.Body.String(), "private") || strings.Contains(w.Body.String(), "secret") {
		t.Fatal("public disclosure", w.Body.String())
	}
	restarted := &Server{credentials: s.credentials, settings: NewSettingsStore(s.settings.path)}
	w = noticeRequest(restarted, "GET", "/gm/api/login-notice", "", true, "")
	var n LoginNotice
	if json.Unmarshal(w.Body.Bytes(), &n) != nil || n.Revision != 1 || n.Body != "private unpublished content" {
		t.Fatal("restart lost saved data", w.Body.String())
	}
	if w := noticeRequest(s, "POST", "/gm/api/login-notice", input, true, ""); w.Code != 409 {
		t.Fatal("stale write accepted", w.Code)
	}
	if w := noticeRequest(s, "HEAD", "/api/login-notice", "", false, ""); w.Code != 200 || w.Body.Len() != 0 {
		t.Fatal("HEAD body", w.Code)
	}
	if w := noticeRequest(s, "POST", "/api/login-notice", input, false, ""); w.Code != 405 {
		t.Fatal("public mutation", w.Code)
	}
	published := `{"expected_revision":1,"enabled":true,"title":"","body":"<script>plain text</script>"}`
	if w := noticeRequest(s, "POST", "/gm/api/login-notice", published, true, ""); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	w = noticeRequest(s, "GET", "/api/login-notice", "", false, "")
	if json.Unmarshal(w.Body.Bytes(), &n) != nil || n.Body != "<script>plain text</script>" || n.Title != "" || n.Revision != 2 || n.UpdatedAt == "" {
		t.Fatal("published content", w.Body.String())
	}
}
func TestLoginNoticeLimitsAndConcurrentRevision(t *testing.T) {
	s := loginNoticeTestServer(t)
	for _, body := range []string{`{"enabled":true}`, `{"expected_revision":0,"enabled":true,"unknown":1}`, `{"expected_revision":0} {}`} {
		if w := noticeRequest(s, "POST", "/gm/api/login-notice", body, true, ""); w.Code != 400 {
			t.Fatal("malformed accepted", w.Code)
		}
	}
	n := LoginNotice{Version: 1, Title: strings.Repeat("中", 171)}
	if validateLoginNotice(n) == nil {
		t.Fatal("UTF8 byte limit ignored")
	}
	n.Title = ""
	n.Body = string(bytes.Repeat([]byte("x"), 96<<10))
	if validateLoginNotice(n) != nil {
		t.Fatal("body boundary rejected")
	}
	n.Body += "x"
	if validateLoginNotice(n) == nil {
		t.Fatal("oversize accepted")
	}
	var wg sync.WaitGroup
	codes := make(chan int, 2)
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			codes <- noticeRequest(s, "POST", "/gm/api/login-notice", `{"expected_revision":0,"enabled":true,"body":"winner"}`, true, "").Code
		}()
	}
	wg.Wait()
	close(codes)
	counts := map[int]int{}
	for code := range codes {
		counts[code]++
	}
	if counts[200] != 1 || counts[409] != 1 {
		t.Fatalf("lost update: %v", counts)
	}
}
func TestLoginNoticeFailureKeepsPublishedFile(t *testing.T) {
	s := loginNoticeTestServer(t)
	if w := noticeRequest(s, "POST", "/gm/api/login-notice", `{"expected_revision":0,"enabled":true,"body":"published"}`, true, ""); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	s.settings.path = filepath.Join(s.settings.path+".login-notice.json", "invalid", "settings")
	if w := noticeRequest(s, "POST", "/gm/api/login-notice", `{"expected_revision":0,"enabled":true,"body":"new"}`, true, ""); w.Code != 503 {
		t.Fatal("storage error hidden", w.Code)
	}
}

func TestLoginNoticeStartsUnpublishedAndAcceptsEscapedBoundary(t *testing.T) {
	s := loginNoticeTestServer(t)
	w := noticeRequest(s, "GET", "/api/login-notice", "", false, "")
	var n LoginNotice
	if json.Unmarshal(w.Body.Bytes(), &n) != nil || n.Enabled || n.Title != "" || n.Body != "" {
		t.Fatal("initial text published before approval")
	}
	w = noticeRequest(s, "GET", "/gm/api/login-notice", "", true, "")
	if json.Unmarshal(w.Body.Bytes(), &n) != nil || n.Body != defaultLoginNoticeBody || n.Title != "" || n.Revision != 0 {
		t.Fatal("initial editable text absent")
	}
	payload, _ := json.Marshal(map[string]any{"expected_revision": 0, "enabled": true, "title": "", "body": strings.Repeat("\n", 96<<10)})
	w = noticeRequest(s, "POST", "/gm/api/login-notice", string(payload), true, "")
	if w.Code != 200 {
		t.Fatal("valid escaped boundary rejected", w.Code, w.Body.String())
	}
	if w := noticeRequest(&Server{}, "GET", "/gm/api/login-notice", "", false, ""); w.Code != 503 {
		t.Fatal("unconfigured authentication exposed editor")
	}
}
func TestLoginNoticeAPIRejectsMultilineTitle(t *testing.T) {
	s := loginNoticeTestServer(t)
	for _, title := range []string{"line1\nline2", "line1\rline2", "line1\r\nline2"} {
		payload, _ := json.Marshal(map[string]any{"expected_revision": 0, "enabled": true, "title": title, "body": "valid body"})
		w := noticeRequest(s, "POST", "/gm/api/login-notice", string(payload), true, "")
		if w.Code != 400 {
			t.Fatalf("multiline title accepted: %q code %d", title, w.Code)
		}
	}
	w := noticeRequest(s, "GET", "/gm/api/login-notice", "", true, "")
	var n LoginNotice
	if json.Unmarshal(w.Body.Bytes(), &n) != nil || n.Revision != 0 {
		t.Fatal("rejected title changed published revision")
	}
}
