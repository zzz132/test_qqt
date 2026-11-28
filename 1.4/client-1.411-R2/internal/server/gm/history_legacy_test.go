package gm

// Legacy reward-history rows were written by an earlier build that could store
// a negative item quantity. The read path must keep those rows visible with
// their original value, while the grant API keeps rejecting negative requests.

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"qqtang/internal/game/equipment"
	"qqtang/internal/game/itemcatalog"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

const legacyNegativeHistoryDetails = `{"scope":"selected","recipient_count":1,"money":10,"items":[{"item_id":20043,"quantity":-1,"name":"旧版负数道具"},{"item_id":20044,"quantity":5,"available_period":4294967295,"name":"永久道具"}]}`

func TestGMRewardHistoryKeepsLegacyNegativeQuantityReadable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "players.sqlite")
	store, err := persistence.OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	profile := game.DefaultPlayerProfile()
	profile.GameInfo.Money = 100
	profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(20043, 7)}
	if err := store.Save(t.Context(), 1000001, profile); err != nil {
		t.Fatal(err)
	}
	// A real legacy row: only the historical read model may accept this value.
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	result, err := db.Exec(`INSERT INTO gm_operation_history(kind, actor, created_utc, details_json, recipients_json)
		VALUES('rewards', '旧版GM', ?, ?, '[1000001]')`, time.Now().UTC().Format(time.RFC3339Nano), legacyNegativeHistoryDetails)
	if err != nil {
		t.Fatal(err)
	}
	legacyID, err := result.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}

	credentials, err := NewCredentials("legacy-history-gm", "secret")
	if err != nil {
		t.Fatal(err)
	}
	catalog, _ := equipment.NewCatalog(nil)
	server, err := New(store, []itemcatalog.Entry{{ID: 20043, Name: "旧版负数道具"}, {ID: 20044, Name: "永久道具"}}, catalog, t.TempDir(),
		func(uint32) game.PlayerProfile { return game.DefaultPlayerProfile() }, WithCredentials(credentials))
	if err != nil {
		t.Fatal(err)
	}
	call := func(method, url, body string) *httptest.ResponseRecorder {
		t.Helper()
		request := httptest.NewRequest(method, url, strings.NewReader(body))
		request.SetBasicAuth("legacy-history-gm", "secret")
		response := httptest.NewRecorder()
		server.Handler().ServeHTTP(response, request)
		return response
	}

	list := call(http.MethodGet, "/gm/api/rewards/history?page=1&page_size=20", "")
	if list.Code != http.StatusOK {
		t.Fatalf("reward history list = %d: %s", list.Code, list.Body.String())
	}
	detail := call(http.MethodGet, "/gm/api/rewards/history?id="+strconv.FormatInt(legacyID, 10), "")
	if detail.Code != http.StatusOK {
		t.Fatalf("reward history detail = %d: %s", detail.Code, detail.Body.String())
	}
	if !strings.Contains(list.Body.String(), `"quantity":-1`) || !strings.Contains(detail.Body.String(), `"quantity":-1`) {
		t.Fatalf("legacy negative quantity was not preserved: list=%s detail=%s", list.Body.String(), detail.Body.String())
	}
	var page persistence.GMHistoryPage
	if err := json.Unmarshal(list.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if page.TotalCount != 1 || len(page.Records) != 1 || page.Records[0].ID != legacyID {
		t.Fatalf("legacy page = %+v", page)
	}
	record := page.Records[0]
	if record.Details.Scope != "selected" || record.Details.Money != 10 || record.Details.RecipientCount != 1 || len(record.Details.Items) != 2 {
		t.Fatalf("legacy details = %+v", record.Details)
	}
	if record.Details.Items[0].ItemID != 20043 || int64(record.Details.Items[0].Quantity) != -1 || record.Details.Items[0].Name != "旧版负数道具" {
		t.Fatalf("legacy negative item = %+v", record.Details.Items[0])
	}
	if record.Details.Items[1].Quantity != 5 || record.Details.Items[1].AvailablePeriod != game.LocalPermanentAvailablePeriod {
		t.Fatalf("legacy permanent item = %+v", record.Details.Items[1])
	}

	// A new legal grant must still commit exactly once and keep its own history.
	grant := call(http.MethodPost, "/gm/api/rewards", `{"uins":[1000001],"money":7,"items":[{"item_id":20043,"quantity":2,"available_period":4294967295}]}`)
	if grant.Code != http.StatusOK {
		t.Fatalf("legal grant = %d: %s", grant.Code, grant.Body.String())
	}
	updated, err := store.Load(t.Context(), 1000001)
	if err != nil || updated.GameInfo.Money != 107 {
		t.Fatalf("granted money = %d, %v", updated.GameInfo.Money, err)
	}
	owned, found, err := store.InventoryItem(t.Context(), 1000001, 20043)
	if err != nil || !found || owned.NumOfItem != 9 {
		t.Fatalf("granted item = %+v/%t, %v", owned, found, err)
	}
	var mixed persistence.GMHistoryPage
	mixedResponse := call(http.MethodGet, "/gm/api/rewards/history?page=1&page_size=20", "")
	if mixedResponse.Code != http.StatusOK {
		t.Fatalf("mixed history = %d: %s", mixedResponse.Code, mixedResponse.Body.String())
	}
	if err := json.Unmarshal(mixedResponse.Body.Bytes(), &mixed); err != nil {
		t.Fatal(err)
	}
	if mixed.TotalCount != 2 || len(mixed.Records) != 2 {
		t.Fatalf("mixed page = %+v", mixed)
	}
	newest := mixed.Records[0]
	if newest.ID == legacyID || newest.Details.Money != 7 || len(newest.Details.Items) != 1 || newest.Details.Items[0].Quantity != 2 || newest.Details.Items[0].AvailablePeriod != game.LocalPermanentAvailablePeriod {
		t.Fatalf("newest record = %+v", newest)
	}
	mixedDetail := call(http.MethodGet, "/gm/api/rewards/history?id="+strconv.FormatInt(legacyID, 10), "")
	if mixedDetail.Code != http.StatusOK || !strings.Contains(mixedDetail.Body.String(), `"quantity":-1`) {
		t.Fatalf("mixed legacy detail = %d: %s", mixedDetail.Code, mixedDetail.Body.String())
	}
	var stored string
	if err := db.QueryRow(`SELECT details_json FROM gm_operation_history WHERE id = ?`, legacyID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored != legacyNegativeHistoryDetails {
		t.Fatalf("legacy row was rewritten: %s", stored)
	}

	// Negative quantities stay invalid on the write path and grant nothing.
	beforeHistory := mixed.TotalCount
	for _, body := range []string{
		`{"uins":[1000001],"money":0,"items":[{"item_id":20043,"quantity":-1}]}`,
		`{"uins":[1000001],"money":-5,"items":[]}`,
	} {
		response := call(http.MethodPost, "/gm/api/rewards", body)
		if response.Code != http.StatusBadRequest {
			t.Fatalf("negative grant %s = %d: %s", body, response.Code, response.Body.String())
		}
	}
	afterReject, err := store.Load(t.Context(), 1000001)
	if err != nil || afterReject.GameInfo.Money != 107 {
		t.Fatalf("rejected grant changed money = %d, %v", afterReject.GameInfo.Money, err)
	}
	afterItem, found, err := store.InventoryItem(t.Context(), 1000001, 20043)
	if err != nil || !found || afterItem.NumOfItem != 9 {
		t.Fatalf("rejected grant changed item = %+v/%t, %v", afterItem, found, err)
	}
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM gm_operation_history`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != beforeHistory {
		t.Fatalf("rejected grant wrote history: %d -> %d", beforeHistory, count)
	}
}
