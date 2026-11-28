package loginnotice

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestUpdateAndFailurePreservation(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, filepath.FromSlash(CachePath))
	payload := `{"version":1,"revision":2,"enabled":true,"title":"更新","body":"第一行\r\n第二行","updated_at":"today"}`
	status := 200
	delay := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/login-notice" {
			t.Errorf("path %s", r.URL.Path)
		}
		if delay {
			select {
			case <-r.Context().Done():
				return
			case <-time.After(time.Second):
			}
		}
		w.WriteHeader(status)
		w.Write([]byte(payload))
	}))
	defer server.Close()
	update := func(ctx context.Context) error {
		return Update(ctx, server.Client(), server.URL+"/content/activities", root)
	}
	if e := update(context.Background()); e != nil {
		t.Fatal(e)
	}
	expected := "1\n更新\n第一行\n第二行"
	check := func() {
		t.Helper()
		b, e := os.ReadFile(target)
		if e != nil || string(b) != expected {
			t.Fatalf("cache %q %v", b, e)
		}
	}
	check()
	good := payload
	for _, bad := range []string{`{}`, `{"version":2}`, `not json`, strings.Repeat("x", MaxResponse+1), strings.Replace(good, `"更新"`, `"bad\nheader"`, 1), strings.Replace(good, `"revision":2`, `"revision":-1`, 1), strings.Replace(good, `"enabled":true`, `"enabled":null`, 1)} {
		payload = bad
		if e := update(context.Background()); e == nil {
			t.Fatalf("accepted bad payload %.40s", bad)
		}
		check()
	}
	payload = good
	status = 503
	if e := update(context.Background()); e == nil {
		t.Fatal("accepted HTTP failure")
	}
	check()
	status = 200
	delay = true
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	start := time.Now()
	if e := update(ctx); e == nil {
		t.Fatal("accepted timeout")
	}
	if time.Since(start) > 500*time.Millisecond {
		t.Fatal("timeout not bounded")
	}
	check()
	delay = false
	var n Notice
	json.Unmarshal([]byte(good), &n)
	n.Enabled = false
	n.Body = ""
	raw, _ := json.Marshal(n)
	payload = string(raw)
	if e := update(context.Background()); e != nil {
		t.Fatal(e)
	}
	expected = "0\n更新\n"
	check()
}
func TestFieldLimitsAndURL(t *testing.T) {
	for _, u := range []string{"", "file:///tmp/x", "http://user:secret@host/content", "http://host/x?q=1"} {
		if _, e := Endpoint(u); e == nil {
			t.Fatalf("accepted %q", u)
		}
	}
	root := t.TempDir()
	n := Notice{Version: 1, Enabled: true}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { json.NewEncoder(w).Encode(n) }))
	defer s.Close()
	for _, body := range []string{strings.Repeat("x", (96<<10)+1), "a\x00b"} {
		n.Body = body
		if e := Update(context.Background(), s.Client(), s.URL, root); e == nil {
			t.Fatal("accepted invalid body")
		}
	}
	n.Body = "ok"
	n.Title = strings.Repeat("x", 513)
	if e := Update(context.Background(), s.Client(), s.URL, root); e == nil {
		t.Fatal("accepted long title")
	}
}

func TestLegalEscapedMaximum(t *testing.T) {
	for _, character := range []string{`"`, "<"} {
		t.Run(character, func(t *testing.T) {
			root := t.TempDir()
			n := Notice{Version: 1, Revision: 1, Enabled: true, Title: strings.Repeat(character, 512), Body: strings.Repeat(character, 96*1024)}
			raw, err := json.Marshal(n)
			if err != nil {
				t.Fatal(err)
			}
			if len(raw) <= 128*1024 {
				t.Fatal("test must exceed the old HTTP limit")
			}
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(raw) }))
			defer s.Close()
			if err := Update(context.Background(), s.Client(), s.URL, root); err != nil {
				t.Fatal(err)
			}
			cached, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(CachePath)))
			if err != nil || string(cached) != "1\n"+n.Title+"\n"+n.Body {
				t.Fatal("escaped boundary did not round trip", err)
			}
		})
	}
}
