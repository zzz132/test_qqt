package gm

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"qqtang/internal/game/itemcatalog"
	"qqtang/internal/protocol/game"
)

func TestGMOnlineRewardsSnapshotBeyondSelectionLimit(t *testing.T) {
	const count = 151
	users := make([]OnlineUser, count)
	server, store, _ := onlineTestServer(t, &users)
	server.itemByID[20043] = itemcatalog.Entry{ID: 20043}
	for index := range count + 1 {
		uin := uint32(1000001 + index)
		profile := game.DefaultPlayerProfile()
		profile.GameInfo.Money = 100
		profile.Inventory = nil
		if err := store.Save(t.Context(), uin, profile); err != nil {
			t.Fatal(err)
		}
		if index < count {
			users[index] = OnlineUser{UIN: uin}
		}
	}
	users = append(users, users[0], OnlineUser{})
	reads := 0
	server.onlineUsers = func() []OnlineUser {
		reads++
		return users
	}
	var reloaded []uint32
	server.profileReload = func(uin uint32) {
		// A user logging in after the snapshot must not join this grant.
		users = append(users, OnlineUser{UIN: 1000001 + count})
		reloaded = append(reloaded, uin)
	}
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/gm/api/rewards?q=1000001&page=2", strings.NewReader(`{"all_online":true,"money":50,"items":[{"item_id":20043,"quantity":2}]}`)))
	if response.Code != http.StatusOK {
		t.Fatalf("grant=%d %s", response.Code, response.Body.String())
	}
	var result struct {
		Count  int  `json:"recipient_count"`
		Online bool `json:"all_online"`
		All    bool `json:"all_accounts"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil || result.Count != count || !result.Online || result.All {
		t.Fatalf("result=%+v %v", result, err)
	}
	if reads != 1 || len(reloaded) != count {
		t.Fatalf("reads=%d reloads=%d", reads, len(reloaded))
	}
	for index, uin := range reloaded {
		if uin != uint32(1000001+index) {
			t.Fatalf("unexpected recipient %d", uin)
		}
		profile, err := store.Load(t.Context(), uin)
		if err != nil || profile.GameInfo.Money != 150 {
			t.Fatalf("recipient %d money=%d %v", uin, profile.GameInfo.Money, err)
		}
		item, found, err := store.InventoryItem(t.Context(), uin, 20043)
		if err != nil || !found || item.NumOfItem != 2 {
			t.Fatalf("recipient %d item=%+v %v", uin, item, err)
		}
	}
	offline, err := store.Load(t.Context(), 1000001+count)
	if err != nil || offline.GameInfo.Money != 100 || len(offline.Inventory) != 0 {
		t.Fatalf("offline account changed: %+v %v", offline, err)
	}
}

func TestGMOnlineRewardsRejectInvalidAndRollback(t *testing.T) {
	users := []OnlineUser{{UIN: 1000002}, {UIN: 1000001}}
	server, store, _ := onlineTestServer(t, &users)
	server.itemByID[20043] = itemcatalog.Entry{ID: 20043}
	for _, uin := range []uint32{1000001, 1000002} {
		profile := game.DefaultPlayerProfile()
		profile.GameInfo.Money = 100
		profile.Inventory = nil
		if uin == 1000002 {
			profile.GameInfo.Money = game.MaxGameMoney
		}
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
		{`{"all_online":true,"money":1,"items":[{"item_id":20043,"quantity":2}]}`, http.StatusConflict},
		{`{"all_online":true,"all_accounts":true,"money":1}`, http.StatusBadRequest},
		{`{"all_online":true,"uins":[1000001],"money":1}`, http.StatusBadRequest},
		{`{"all_online":true}`, http.StatusBadRequest},
		{`{"all_online":true,"items":[{"item_id":19999,"quantity":1}]}`, http.StatusBadRequest},
	} {
		response := httptest.NewRecorder()
		server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/gm/api/rewards", strings.NewReader(test.body)))
		if response.Code != test.status {
			t.Fatalf("%s: %d %s", test.body, response.Code, response.Body.String())
		}
		profile, err := store.Load(t.Context(), 1000001)
		if err != nil || profile.GameInfo.Money != 100 || len(profile.Inventory) != 0 || reloads != 0 {
			t.Fatalf("partial grant=%+v reloads=%d %v", profile, reloads, err)
		}
	}
	users = nil
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/gm/api/rewards", strings.NewReader(`{"all_online":true,"money":1}`)))
	if response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), "当前没有在线用户") {
		t.Fatalf("empty online roster=%d %s", response.Code, response.Body.String())
	}
}
