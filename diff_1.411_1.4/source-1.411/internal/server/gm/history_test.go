package gm

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"qqtang/internal/game/equipment"
	"qqtang/internal/game/itemcatalog"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestGMHistoryPersistsBroadcastAndRewardSnapshots(t *testing.T) {
	path := filepath.Join(t.TempDir(), "players.sqlite")
	store, err := persistence.OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	for _, uin := range []uint32{1000001, 1000002} {
		profile := game.DefaultPlayerProfile()
		profile.GameInfo.Money = 100
		if err := store.Save(t.Context(), uin, profile); err != nil {
			t.Fatal(err)
		}
	}
	credentials, err := NewCredentials("history-gm", "secret")
	if err != nil {
		t.Fatal(err)
	}
	catalog, _ := equipment.NewCatalog(nil)
	sent := 0
	server, err := New(store, []itemcatalog.Entry{{ID: 20043, Name: "奖励道具"}}, catalog, t.TempDir(), func(uint32) game.PlayerProfile { return game.DefaultPlayerProfile() },
		WithCredentials(credentials), WithBroadcast(func(string) { sent++ }),
		WithOnlineUsers(func() []OnlineUser { return []OnlineUser{{UIN: 1000002}, {UIN: 1000002}} }))
	if err != nil {
		t.Fatal(err)
	}
	call := func(method, url, body string, auth bool) *httptest.ResponseRecorder {
		t.Helper()
		request := httptest.NewRequest(method, url, strings.NewReader(body))
		if auth {
			request.SetBasicAuth("history-gm", "secret")
		}
		response := httptest.NewRecorder()
		server.Handler().ServeHTTP(response, request)
		return response
	}
	for _, kind := range []string{"broadcast", "rewards"} {
		if response := call(http.MethodGet, "/gm/api/"+kind+"/history", "", false); response.Code != http.StatusUnauthorized {
			t.Fatalf("unauthenticated history: %d", response.Code)
		}
	}
	for _, body := range []string{`{"message":" 第一条通知 "}`, `{"message":"第二条通知"}`} {
		if response := call(http.MethodPost, "/gm/api/broadcast", body, true); response.Code != http.StatusOK {
			t.Fatal(response.Body.String())
		}
	}
	if response := call(http.MethodPost, "/gm/api/broadcast", `{"message":" "}`, true); response.Code != http.StatusBadRequest {
		t.Fatal(response.Body.String())
	}
	if sent != 2 {
		t.Fatalf("broadcast count = %d", sent)
	}
	for _, body := range []string{
		`{"uins":[1000001],"money":1,"items":[{"item_id":20043,"quantity":2}]}`,
		`{"all_online":true,"money":2}`,
		`{"all_accounts":true,"money":3}`,
	} {
		if response := call(http.MethodPost, "/gm/api/rewards", body, true); response.Code != http.StatusOK {
			t.Fatal(response.Body.String())
		}
	}
	if response := call(http.MethodPost, "/gm/api/rewards", `{"uins":[1000001,9999999],"money":1}`, true); response.Code == http.StatusOK {
		t.Fatal("missing account grant succeeded")
	}
	// Reopening the database must retain history and recipient snapshots.
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = persistence.OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	server.store = store
	response := call(http.MethodGet, "/gm/api/broadcast/history?page=2&page_size=1", "", true)
	var page persistence.GMHistoryPage
	if err := json.Unmarshal(response.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if page.TotalCount != 2 || page.TotalPages != 2 || len(page.Records) != 1 || page.Records[0].Details.Message != "第一条通知" || page.Records[0].Actor != "history-gm" {
		t.Fatalf("broadcast history: %+v", page)
	}
	response = call(http.MethodGet, "/gm/api/rewards/history", "", true)
	if err := json.Unmarshal(response.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if page.TotalCount != 3 || len(page.Records) != 3 {
		t.Fatalf("rewards history: %+v", page)
	}
	for index, scope := range []string{"all", "online", "selected"} {
		record := page.Records[index]
		if record.Details.Scope != scope || record.Actor != "history-gm" || len(record.UINs) != 0 {
			t.Fatalf("summary: %+v", record)
		}
		detail, err := store.GMHistory(t.Context(), "rewards", record.ID)
		if err != nil {
			t.Fatal(err)
		}
		want := []uint32{1000001, 1000002}
		if scope == "online" {
			want = []uint32{1000002}
		}
		if scope == "selected" {
			want = []uint32{1000001}
		}
		if !reflect.DeepEqual(detail.UINs, want) || detail.Details.RecipientCount != len(want) {
			t.Fatalf("snapshot: %+v", detail)
		}
		if scope == "selected" && (len(detail.Details.Items) != 1 || detail.Details.Items[0].Name != "奖励道具" || detail.Details.Items[0].Quantity != 2) {
			t.Fatalf("items: %+v", detail)
		}
	}
	for _, query := range []string{"page=0", "page_size=101", "id=abc"} {
		if response := call(http.MethodGet, "/gm/api/rewards/history?"+query, "", true); response.Code != http.StatusBadRequest {
			t.Fatalf("%s: %d", query, response.Code)
		}
	}
	if response := call(http.MethodPost, "/gm/api/rewards/history", "", true); response.Code != http.StatusMethodNotAllowed {
		t.Fatalf("method: %d", response.Code)
	}
	if response := call(http.MethodGet, "/gm/api/rewards/history?id=99999", "", true); response.Code != http.StatusNotFound {
		t.Fatalf("missing: %d", response.Code)
	}
}
