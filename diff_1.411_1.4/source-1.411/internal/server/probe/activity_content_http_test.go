package probe

import (
	"net/http"
	"net/http/httptest"
	"qqtang/internal/server/networksetup"
	"testing"
)

func TestActivityContentListenerNeverExposesGM(t *testing.T) {
	forwarded := 0
	handler := activityContentOnlyHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { forwarded++; w.WriteHeader(204) }))
	for _, tc := range []struct {
		method, path string
		want         int
	}{
		{"GET", "/content/activities/current.json", 204},
		{"HEAD", "/content/activities/current.json", 204},
		{"POST", "/content/activities/current.json", 405},
		{"PUT", "/content/activities/version/file.img", 405},
		{"GET", "/gm/api/activities", 404},
		{"GET", "/gm/api/accounts", 404},
		{"GET", "/content/activities/../../gm/api/activities", 404},
		{"GET", "/content/activities/%2e%2e/%2e%2e/gm/api/activities", 404},
	} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, nil))
		if w.Code != tc.want {
			t.Fatalf("%s %s: %d want %d", tc.method, tc.path, w.Code, tc.want)
		}
	}
	if forwarded != 2 {
		t.Fatalf("unexpected forwarded requests: %d", forwarded)
	}
}

func TestActivityResourceNetworkBindingKeepsGMPrivate(t *testing.T) {
	settings := networksetup.Default()
	settings.Mode = networksetup.ModeRemoteHost
	settings.ServerIP = "152.136.174.65"
	cfg := Config{NetworkSettings: settings, ActivityContentHTTPAddress: "127.0.0.1:18101", GMHTTPAddress: "127.0.0.1:18100"}
	if err := cfg.applyNetworkSettings(); err != nil {
		t.Fatal(err)
	}
	if cfg.GMHTTPAddress != "127.0.0.1:18100" {
		t.Fatalf("GM exposed: %s", cfg.GMHTTPAddress)
	}
	if cfg.ActivityContentHTTPAddress != "0.0.0.0:18101" {
		t.Fatalf("resource bind: %s", cfg.ActivityContentHTTPAddress)
	}
}
