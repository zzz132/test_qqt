package probe

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestLoginNoticeContentListenerWhitelist(t *testing.T) {
	called := 0
	h := activityContentOnlyHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called++; w.WriteHeader(204) }))
	for _, tc := range []struct {
		method, path string
		want         int
	}{
		{"GET", "/api/login-notice", 204}, {"HEAD", "/api/login-notice", 204}, {"POST", "/api/login-notice", 405},
		{"GET", "/api/login-notice/", 404}, {"GET", "/api/login-notice/../gm/api/login-notice", 404},
		{"GET", "/gm/api/login-notice", 404}, {"POST", "/gm/api/login-notice", 404}, {"GET", "/api/login-notice-other", 404},
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, nil))
		if w.Code != tc.want {
			t.Fatalf("%s %s: %d", tc.method, tc.path, w.Code)
		}
	}
	if called != 2 {
		t.Fatalf("unexpected forwarded %d", called)
	}
}
