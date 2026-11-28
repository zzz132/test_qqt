package gm

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"qqtang/internal/game/equipment"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestQQT1SecurityStatsEndpointExists(t *testing.T) {
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "synthetic.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	catalog, err := equipment.NewCatalog(nil)
	if err != nil {
		t.Fatal(err)
	}
	server, err := New(store, nil, catalog, t.TempDir(), func(uint32) game.PlayerProfile { return game.DefaultPlayerProfile() })
	if err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/gm/api/security-observations", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("security statistics unavailable: %d: %s", response.Code, response.Body.String())
	}
	var result struct {
		Enabled      bool  `json:"enabled"`
		AutomaticBan bool  `json:"automatic_ban"`
		Coverage     []any `json:"coverage"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Enabled || result.AutomaticBan || len(result.Coverage) != 5 {
		t.Fatalf("incorrect disabled/default coverage: %+v", result)
	}
}

func TestQQT1SecurityStatsAuthenticationAndGMUnban(t *testing.T) {
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "synthetic.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err = store.Save(t.Context(), 1, game.DefaultPlayerProfile()); err != nil {
		t.Fatal(err)
	}
	if _, err = store.ApplyAdventureGuardBan(t.Context(), "gm-endpoint-test-action", 7, []uint32{1}, "关卡规则合成记录"); err != nil {
		t.Fatal(err)
	}
	old, err := store.Load(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	catalog, _ := equipment.NewCatalog(nil)
	credentials, _ := NewCredentials("reviewer", "synthetic-secret")
	server, err := New(store, nil, catalog, t.TempDir(), func(uint32) game.PlayerProfile { return game.DefaultPlayerProfile() }, WithCredentials(credentials))
	if err != nil {
		t.Fatal(err)
	}
	call := func(method, path, body string, auth bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if auth {
			r.SetBasicAuth("reviewer", "synthetic-secret")
		}
		w := httptest.NewRecorder()
		server.Handler().ServeHTTP(w, r)
		return w
	}
	if got := call("GET", "/gm/api/security-observations", "", false); got.Code != 401 {
		t.Fatal(got.Code)
	}
	for _, url := range []string{"/gm/api/security-observations?uin=bad", "/gm/api/security-observations?kind=bad", "/gm/api/security-observations?page=-1"} {
		if got := call("GET", url, "", true); got.Code != 400 {
			t.Fatal(url, got.Code)
		}
	}
	if got := call("POST", "/gm/api/security-observations", "{}", true); got.Code != 405 {
		t.Fatal(got.Code)
	}
	if got := call("DELETE", "/gm/api/penalties", `{"uin":1,"kind":"ban"}`, true); got.Code != 200 {
		t.Fatal(got.Code, got.Body.String())
	}
	if err = store.Save(t.Context(), 1, old); err != nil {
		t.Fatal(err)
	}
	current, err := store.Load(t.Context(), 1)
	if err != nil || current.BanActive(time.Now()) {
		t.Fatal("GM unban did not survive old save", err)
	}
	if got := call("PUT", "/gm/api/penalties", `{"uin":1,"kind":"ban","permanent":true,"reason":"GM人工复核"}`, true); got.Code != 200 {
		t.Fatal(got.Code, got.Body.String())
	}
	current, err = store.Load(t.Context(), 1)
	if err != nil || !current.BanPermanent() || current.BanReason != "GM人工复核" {
		t.Fatal(current, err)
	}
}
