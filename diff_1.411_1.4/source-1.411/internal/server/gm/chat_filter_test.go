package gm

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"qqtang/internal/game/chatfilter"
	"qqtang/internal/server/persistence"
)

func TestChatFilterAPIAuthenticatesPersistsAndUpdatesSharedFilter(t *testing.T) {
	root := t.TempDir()
	legacy := filepath.Join(root, "chat-filter.json")
	original := []byte(`{"custom":["旧词"]}`)
	if err := os.WriteFile(legacy, original, 0600); err != nil {
		t.Fatal(err)
	}
	store, err := persistence.OpenPlayerStore(filepath.Join(root, "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	filter := chatfilter.Default()
	if err = store.InitializeChatFilter(t.Context(), filter, legacy, true); err != nil {
		t.Fatal(err)
	}
	credentials, err := NewCredentials("admin", "fixture-password")
	if err != nil {
		t.Fatal(err)
	}
	server := &Server{store: store, chatFilter: filter, credentials: credentials}
	handler := server.Handler()
	call := func(method, body string, authenticated bool) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, "/gm/api/chat-filter", strings.NewReader(body))
		if authenticated {
			r.SetBasicAuth("admin", "fixture-password")
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	if w := call(http.MethodPost, `{"terms":["测试词"]}`, false); w.Code != http.StatusUnauthorized {
		t.Fatal(w.Code, w.Body.String())
	}
	w := call(http.MethodPost, `{"terms":["测试词","VX","笨","a","测试词"]}`, true)
	var change persistence.ChatFilterChange
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &change) != nil || change.Added != 3 || change.Skipped != 2 || len(change.Custom) != 4 {
		t.Fatal(w.Code, w.Body.String())
	}
	if filter.Mask("旧词测试词vx笨A") != "*********" {
		t.Fatal("shared live filter not updated")
	}
	if change.Storage != "sqlite" || change.Entries[1].CreatedBy != "admin" {
		t.Fatal(change)
	}
	if got, _ := os.ReadFile(legacy); string(got) != string(original) {
		t.Fatal("GM rewrote legacy file")
	}
	for _, invalid := range []string{`{"terms":[" "]}`, `{"terms":["测试词"]} {}`, `{"terms":[]}`, `{}`, `null`, `{"terms":["换\n行"]}`, `{"custom":["覆盖旧词库"]}`, `{"insults":["冒充固定词"]}`} {
		if w := call(http.MethodPost, invalid, true); w.Code != 400 {
			t.Fatalf("invalid %s: %d %s", invalid, w.Code, w.Body.String())
		}
	}
	if w := call(http.MethodPut, `{"custom":[]}`, true); w.Code != 405 {
		t.Fatal("legacy full-list PUT could clear DB", w.Code)
	}
	if filter.Mask("测试词") != "***" {
		t.Fatal("invalid input changed live words")
	}
	if w := call(http.MethodDelete, `{"terms":["测试词"],"revision":1}`, true); w.Code != 409 {
		t.Fatal("stale deletion accepted", w.Code)
	}
	body, _ := json.Marshal(map[string]any{"terms": []string{"测试词"}, "revision": change.Revision})
	w = call(http.MethodDelete, string(body), true)
	if w.Code != 200 || filter.Mask("测试词旧词") != "测试词**" {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := call(http.MethodGet, "", true); w.Code != 200 || !strings.Contains(w.Body.String(), `"storage":"sqlite"`) || strings.Contains(w.Body.String(), "测试词") {
		t.Fatal(w.Code, w.Body.String())
	}
	if filter.Mask("微信") != "**" {
		t.Fatal("fixed word removed")
	}
}

func TestChatFilterAPIUnavailableDatabaseNeverFallsBackToFile(t *testing.T) {
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	filter := chatfilter.Default()
	if err = store.InitializeChatFilter(t.Context(), filter, "", false); err != nil {
		t.Fatal(err)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	server := &Server{store: store, chatFilter: filter}
	w := httptest.NewRecorder()
	server.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/gm/api/chat-filter", strings.NewReader(`{"terms":["不应生效"]}`)))
	if w.Code != 500 || filter.Mask("不应生效") != "不应生效" {
		t.Fatal(w.Code, w.Body.String())
	}
	server.store = nil
	w = httptest.NewRecorder()
	server.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/gm/api/chat-filter", nil))
	if w.Code != 503 {
		t.Fatal(w.Code, w.Body.String())
	}
}
