package gm

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"qqtang/internal/game/equipment"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestGMCollectionResetConfirmationAuthForceAndHistory(t *testing.T) {
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	profile := game.DefaultPlayerProfile()
	profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(22, 3)}
	profile.GameInfo.Money = 321
	if err = store.Save(t.Context(), 1, profile); err != nil {
		t.Fatal(err)
	}
	credentials, err := NewCredentials("test-gm", "password")
	if err != nil {
		t.Fatal(err)
	}
	var online = true
	var kicks int
	var failure error
	catalog, _ := equipment.NewCatalog(nil)
	server, err := New(store, nil, catalog, t.TempDir(), func(uint32) game.PlayerProfile { return profile },
		WithCredentials(credentials), WithAccountOnlineCheck(func(uint32) bool { return online }),
		WithCollectionResetBoundary(func(ctx context.Context, uin uint32, reset func(context.Context) error) error {
			kicks++
			if failure != nil {
				return failure
			}
			online = false
			return reset(ctx)
		}))
	if err != nil {
		t.Fatal(err)
	}
	handler := server.Handler()
	call := func(method, body, origin string, auth bool) *httptest.ResponseRecorder {
		request := httptest.NewRequest(method, "http://gm.test/gm/api/accounts/1/reset-collections", strings.NewReader(body))
		if auth {
			request.SetBasicAuth("test-gm", "password")
		}
		if origin != "" {
			request.Header.Set("Origin", origin)
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		return response
	}
	for _, tc := range []struct {
		method, body, origin string
		auth                 bool
		status               int
	}{
		{http.MethodPost, `{"confirm_uin":1}`, "", false, 401},
		{http.MethodPost, `{"confirm_uin":1}`, "https://other.test", true, 403},
		{http.MethodGet, "", "", true, 200},
		{http.MethodDelete, "", "", true, 405},
		{http.MethodPost, `{"confirm_uin":2}`, "", true, 400},
		{http.MethodPost, `{"confirm_uin":1,"codex_scope":"a"}`, "", true, 400},
	} {
		if got := call(tc.method, tc.body, tc.origin, tc.auth); got.Code != tc.status {
			t.Fatalf("%s status=%d: %s", tc.method, got.Code, got.Body.String())
		}
	}
	if kicks != 0 {
		t.Fatal("invalid/read-only request kicked a player")
	}
	response := call(http.MethodPost, `{"confirm_uin":1,"codex_scope":"s"}`, "", true)
	if response.Code != 200 || kicks != 1 || online {
		t.Fatalf("force reset: %d %s kicks=%d", response.Code, response.Body.String(), kicks)
	}
	profile, err = store.Load(t.Context(), 1)
	if err != nil || len(profile.Inventory) != 0 || profile.GameInfo.Money != 321 {
		t.Fatalf("reset profile: %+v %v", profile, err)
	}
	response = call(http.MethodGet, "", "", true)
	if response.Code != 200 || !strings.Contains(response.Body.String(), `"actor":"test-gm"`) || !strings.Contains(response.Body.String(), `"codex_scope":"s"`) || !strings.Contains(response.Body.String(), `"inventory_kinds":1`) {
		t.Fatalf("history: %d %s", response.Code, response.Body.String())
	}
	failure = errors.New("old session cleanup timeout")
	response = call(http.MethodPost, `{"confirm_uin":1,"codex_scope":"all"}`, "", true)
	if response.Code != 500 {
		t.Fatalf("failed force status=%d", response.Code)
	}
	logs, err := store.ListCollectionResetHistory(t.Context(), 1)
	if err != nil || len(logs) != 2 || logs[0].Status != "failed" || logs[1].Status != "success" || logs[0].Error != failure.Error() {
		t.Fatalf("failure log: %v %v", logs, err)
	}
}

func TestGMCollectionResetMissingBoundaryDoesNotClear(t *testing.T) {
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	profile := game.DefaultPlayerProfile()
	profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(22, 1)}
	if err = store.Save(t.Context(), 1, profile); err != nil {
		t.Fatal(err)
	}
	catalog, _ := equipment.NewCatalog(nil)
	server, err := New(store, nil, catalog, t.TempDir(), func(uint32) game.PlayerProfile { return profile }, WithAccountOnlineCheck(func(uint32) bool { return false }))
	if err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/gm/api/accounts/1/reset-collections", strings.NewReader(`{"confirm_uin":1}`)))
	if response.Code != 503 {
		t.Fatalf("missing boundary status=%d", response.Code)
	}
	profile, err = store.Load(t.Context(), 1)
	if err != nil || len(profile.Inventory) != 1 {
		t.Fatal("missing boundary cleared storage")
	}
}
