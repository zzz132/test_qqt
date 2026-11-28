package gm

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"qqtang/internal/game/equipment"
	"qqtang/internal/game/itemcatalog"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestGMAllRewardsIncludeOfflineAccountsBeyondSelectionLimit(t *testing.T) {
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	const count = 151
	for index := range count {
		profile := game.DefaultPlayerProfile()
		profile.GameInfo.Money = 100
		profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(20043, 7)}
		profile.Inventory[0].ItemEffect = 3
		if err := store.Save(t.Context(), uint32(1000001+index), profile); err != nil {
			t.Fatal(err)
		}
	}
	catalog, _ := equipment.NewCatalog(nil)
	var reloaded []uint32
	server, err := New(store, []itemcatalog.Entry{{ID: 20043}, {ID: 20044}}, catalog, t.TempDir(), func(uint32) game.PlayerProfile { return game.DefaultPlayerProfile() }, WithProfileReload(func(uin uint32) {
		last, err := store.Load(t.Context(), 1000000+count)
		if err != nil || last.GameInfo.Money != 150 {
			t.Errorf("reload preceded full commit: %+v %v", last.GameInfo, err)
		}
		reloaded = append(reloaded, uin)
	}))
	if err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	// The list's search/pagination must not affect the all-account snapshot.
	server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/gm/api/rewards?q=1000001&page=2", strings.NewReader(`{"all_accounts":true,"money":50,"items":[{"item_id":20043,"quantity":3},{"item_id":20044,"quantity":5}]}`)))
	if response.Code != http.StatusOK {
		t.Fatalf("all grant=%d %s", response.Code, response.Body.String())
	}
	var result struct {
		Count int  `json:"recipient_count"`
		All   bool `json:"all_accounts"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil || result.Count != count || !result.All {
		t.Fatalf("result=%+v %v", result, err)
	}
	if len(reloaded) != count {
		t.Fatalf("reloaded %d accounts", len(reloaded))
	}
	for index, uin := range reloaded {
		if uin != uint32(1000001+index) {
			t.Fatalf("missing or repeated recipient: %v", reloaded)
		}
		profile, err := store.Load(t.Context(), uin)
		if err != nil || profile.GameInfo.Money != 150 {
			t.Fatalf("recipient %d money=%d %v", uin, profile.GameInfo.Money, err)
		}
		item, found, err := store.InventoryItem(t.Context(), uin, 20043)
		if err != nil || !found || item.NumOfItem != 10 || item.ItemEffect != 3 {
			t.Fatalf("recipient %d existing item=%+v %v", uin, item, err)
		}
		item, found, err = store.InventoryItem(t.Context(), uin, 20044)
		if err != nil || !found || item.NumOfItem != 5 {
			t.Fatalf("recipient %d new item=%+v %v", uin, item, err)
		}
	}
}

func TestGMAllRewardsRejectInvalidAndRollBackWholeSnapshot(t *testing.T) {
	server, store := penaltyTestServer(t, nil)
	server.itemByID[20043] = itemcatalog.Entry{ID: 20043}
	first := game.DefaultPlayerProfile()
	first.GameInfo.Money = 100
	first.Inventory = nil
	last := first
	last.GameInfo.Money = game.MaxGameMoney
	for uin, profile := range map[uint32]game.PlayerProfile{1000001: first, 1000002: last} {
		if err := store.Save(t.Context(), uin, profile); err != nil {
			t.Fatal(err)
		}
	}
	reloads := 0
	server.profileReload = func(uint32) { reloads++ }
	for _, test := range []struct {
		body   string
		status int
	}{
		{`{"all_accounts":true,"money":1,"items":[{"item_id":20043,"quantity":2}]}`, http.StatusConflict},
		{`{"all_accounts":true,"uins":[1000001],"money":1}`, http.StatusBadRequest},
		{`{"all_accounts":true}`, http.StatusBadRequest},
		{`{"all_accounts":true,"items":[{"item_id":19999,"quantity":2}]}`, http.StatusBadRequest},
		{`{"all_accounts":true,"items":[{"item_id":20043,"quantity":0}]}`, http.StatusBadRequest},
		{`{"all_accounts":true,"items":[{"item_id":20043,"quantity":1},{"item_id":20043,"quantity":1}]}`, http.StatusBadRequest},
		{`{"all_accounts":false,"money":1}`, http.StatusBadRequest},
	} {
		response := httptest.NewRecorder()
		server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/gm/api/rewards", strings.NewReader(test.body)))
		if response.Code != test.status {
			t.Fatalf("%s: %d %s", test.body, response.Code, response.Body.String())
		}
		profile, err := store.Load(t.Context(), 1000001)
		if err != nil || profile.GameInfo.Money != 100 || len(profile.Inventory) != 0 || reloads != 0 {
			t.Fatalf("partial grant=%+v, reloads=%d, %v", profile, reloads, err)
		}
	}
	// A full money balance must not prevent an item-only all-account grant.
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/gm/api/rewards", strings.NewReader(`{"all_accounts":true,"items":[{"item_id":20043,"quantity":2}]}`)))
	if response.Code != http.StatusOK || reloads != 2 {
		t.Fatalf("item-only all grant=%d %s, reloads=%d", response.Code, response.Body.String(), reloads)
	}
	for _, uin := range []uint32{1000001, 1000002} {
		item, found, err := store.InventoryItem(t.Context(), uin, 20043)
		if err != nil || !found || item.NumOfItem != 2 {
			t.Fatalf("item-only recipient %d=%+v %v", uin, item, err)
		}
	}
}

func TestGMAllRewardsRejectEmptyServer(t *testing.T) {
	server, _ := penaltyTestServer(t, nil)
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/gm/api/rewards", strings.NewReader(`{"all_accounts":true,"money":1}`)))
	if response.Code != http.StatusBadRequest {
		t.Fatalf("empty server=%d %s", response.Code, response.Body.String())
	}
}
