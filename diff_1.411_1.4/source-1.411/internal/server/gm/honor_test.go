package gm

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"qqtang/internal/protocol/game"
)

func TestGMHonorEditPersistsAndReloads(t *testing.T) {
	reloads := 0
	server, store := penaltyTestServer(t, func(uin uint32) {
		if uin != 1000001 {
			t.Fatalf("unexpected reload account %d", uin)
		}
		reloads++
	})
	profile := game.DefaultPlayerProfile()
	profile.Honor = 42
	profile.GameInfo.Money = 321
	if err := store.Save(t.Context(), 1000001, profile); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		body   string
		status int
		honor  uint32
	}{
		{`{"honor":12345}`, 200, 12345},
		{`{"honor":0}`, 200, 0},
		{`{"honor":4294967295}`, 200, 4294967295},
		{`{"nickname":"声望测试"}`, 200, 4294967295},
		{`{"honor":-1}`, 400, 4294967295},
		{`{"honor":4294967296}`, 400, 4294967295},
		{`{"honor":1.5}`, 400, 4294967295},
		{`{"honor":"12"}`, 400, 4294967295},
	}
	for _, tc := range cases {
		t.Run(tc.body, func(t *testing.T) {
			response := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodPut, "/gm/api/accounts/1000001", bytes.NewBufferString(tc.body))
			request.Header.Set("Content-Type", "application/json")
			before := reloads
			server.Handler().ServeHTTP(response, request)
			if response.Code != tc.status {
				t.Fatalf("status %d: %s", response.Code, response.Body.String())
			}
			loaded, err := store.Load(t.Context(), 1000001)
			if err != nil {
				t.Fatal(err)
			}
			if loaded.Honor != tc.honor || loaded.GameInfo.Money != 321 || loaded.GameInfo.Point != profile.GameInfo.Point {
				t.Fatalf("unexpected saved profile: %+v", loaded)
			}
			wantReloads := before
			if tc.status == http.StatusOK {
				wantReloads++
			}
			if reloads != wantReloads {
				t.Fatalf("reloads %d, want %d", reloads, wantReloads)
			}
			read := httptest.NewRecorder()
			server.Handler().ServeHTTP(read, httptest.NewRequest(http.MethodGet, "/gm/api/accounts/1000001", nil))
			var detail accountDetail
			if err := json.Unmarshal(read.Body.Bytes(), &detail); err != nil {
				t.Fatal(err)
			}
			if read.Code != http.StatusOK || detail.Profile.Honor != tc.honor {
				t.Fatalf("read: %s", read.Body.String())
			}
		})
	}
}
