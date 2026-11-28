package gm

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"qqtang/internal/game/activities"
	"qqtang/internal/game/equipment"
	"qqtang/internal/game/itemcatalog"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
	"testing"
)

func TestActivityGMConfigRevisionHistoryAndValidation(t *testing.T) {
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ids := []uint32{32001, 32003, 32004, 32005, 32006, 28081, 28082, 28083, 28084, 20055, 20056, 20057, 20065}
	entries := make([]itemcatalog.Entry, 0, len(ids))
	for _, id := range ids {
		entries = append(entries, itemcatalog.Entry{ID: id, Name: "测试物品"})
	}
	catalog, err := equipment.NewCatalog(nil)
	if err != nil {
		t.Fatal(err)
	}
	server, err := New(store, entries, catalog, "", func(uint32) game.PlayerProfile { return game.DefaultPlayerProfile() })
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := store.GetActivityConfig(context.Background(), activities.HalloweenID)
	if err != nil {
		t.Fatal(err)
	}
	save := func(c activities.Config) *httptest.ResponseRecorder {
		body, _ := json.Marshal(c)
		r := httptest.NewRequest(http.MethodPut, "/gm/api/activities", bytes.NewReader(body))
		w := httptest.NewRecorder()
		server.Handler().ServeHTTP(w, r)
		return w
	}
	templateResponse := httptest.NewRecorder()
	server.Handler().ServeHTTP(templateResponse, httptest.NewRequest("GET", "/gm/api/activities/adventure-template", nil))
	if templateResponse.Code != 200 {
		t.Fatal(templateResponse.Body.String())
	}
	cfg.Adventure.Routes[0].Candy.ChanceBPS = 1725
	cfg.Adventure.Routes[0].GiftBox.Quantity = 7
	cfg.ClaimEndsAt = cfg.ClaimEndsAt.AddDate(0, 0, 2)
	cfg.DropEnabled = false
	cfg.Offers[0].Costs[0].Quantity = 37
	cfg.Offers[0].Reward.Items[0].Quantity = 2
	cfg.DropSources[1].MinElapsedSeconds = 45
	cfg.DropSources[2].DailyLimit = 12
	cfg.Adventure.MinRealPlayers = 1
	for i := range cfg.DropSources {
		cfg.DropSources[i].MinRealPlayers = 1
	}
	w := save(cfg)
	if w.Code != 200 {
		t.Fatalf("save: %d %s", w.Code, w.Body.String())
	}
	var saved activities.Config
	if err = json.Unmarshal(w.Body.Bytes(), &saved); err != nil {
		t.Fatal(err)
	}
	if !saved.CleanupAt.Equal(cfg.ClaimEndsAt) || !saved.Convert.EndsAt.Equal(cfg.ClaimEndsAt) || !saved.Convert.StartsAt.Equal(cfg.ClaimEndsAt.AddDate(0, 0, -1)) {
		t.Fatal("GM deadline did not link", saved)
	}
	if saved.Adventure.Routes[0].Candy.ChanceBPS != 1725 || saved.Adventure.Routes[0].GiftBox.Quantity != 7 {
		t.Fatal("route amounts did not round trip")
	}
	if saved.Offers[0].Costs[0].Quantity != 37 || saved.Offers[0].Reward.Items[0].Quantity != 2 || saved.DropSources[1].MinElapsedSeconds != 45 || saved.DropSources[2].DailyLimit != 12 {
		t.Fatal("GM numeric configuration lost", saved)
	}
	if saved.Adventure.MinRealPlayers != 1 {
		t.Fatal("single-player adventure minimum lost")
	}
	for _, d := range saved.DropSources {
		if d.MinRealPlayers != 1 {
			t.Fatal("single-player drop minimum lost")
		}
	}
	if saved.Revision != cfg.Revision+1 || saved.DropEnabled || !saved.ClaimEnabled || !saved.DisplayEnabled {
		t.Fatalf("switches/revision %+v", saved)
	}
	if w = save(cfg); w.Code != 409 {
		t.Fatalf("stale edit accepted: %d", w.Code)
	}
	history := httptest.NewRecorder()
	server.Handler().ServeHTTP(history, httptest.NewRequest("GET", "/gm/api/activities/history?id="+cfg.ID, nil))
	var versions []activities.ConfigHistory
	if err = json.Unmarshal(history.Body.Bytes(), &versions); err != nil || len(versions) < 2 {
		t.Fatalf("history %s %v", history.Body.String(), err)
	}
	invalid := saved
	invalid.Offers = append([]activities.Offer(nil), saved.Offers...)
	invalid.Offers[0].Reward = activities.Reward{Items: []activities.ItemAmount{{ItemID: 33999, Quantity: 1}}}
	if w = save(invalid); w.Code != 400 {
		t.Fatalf("unpublished item accepted: %d %s", w.Code, w.Body.String())
	}
	invalid = saved
	invalid.CleanupItemIDs = []uint16{28081}
	if w = save(invalid); w.Code != 400 {
		t.Fatalf("pet cleanup accepted: %d", w.Code)
	}
	invalid = saved
	invalid.Title = "不能显示🙂"
	if w = save(invalid); w.Code != 400 {
		t.Fatalf("non-GBK accepted: %d", w.Code)
	}
}
