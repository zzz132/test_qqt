package gm

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"qqtang/internal/game/activities"
	"qqtang/internal/game/equipment"
	"qqtang/internal/game/itemcatalog"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
	"testing"
	"time"
)

func TestLuckyStarGMIndependentConfigAndHistory(t *testing.T) {
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	catalog, _ := equipment.NewCatalog(nil)
	items := []itemcatalog.Entry{}
	for _, prize := range activities.DefaultConfigs()[1].Lottery.Prizes {
		for _, item := range prize.Reward.Items {
			items = append(items, itemcatalog.Entry{ID: uint32(item.ItemID), Name: "奖品"})
		}
	}
	server, err := New(store, items, catalog, "", func(uint32) game.PlayerProfile { return game.DefaultPlayerProfile() })
	if err != nil {
		t.Fatal(err)
	}
	request := func(method, path string, value any) *httptest.ResponseRecorder {
		var b []byte
		if value != nil {
			b, _ = json.Marshal(value)
		}
		w := httptest.NewRecorder()
		server.Handler().ServeHTTP(w, httptest.NewRequest(method, path, bytes.NewReader(b)))
		return w
	}
	w := request("GET", "/gm/api/lotteries", nil)
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	var cfgs []activities.Config
	if err = json.Unmarshal(w.Body.Bytes(), &cfgs); err != nil || len(cfgs) != 1 || cfgs[0].Kind != "lottery" {
		t.Fatal(cfgs, err)
	}
	c := cfgs[0]
	template := request("GET", "/gm/api/lotteries/template", nil)
	var defaults activities.Config
	if template.Code != 200 || json.Unmarshal(template.Body.Bytes(), &defaults) != nil || len(defaults.Lottery.Prizes) != 13 || defaults.Lottery.RarePrizeID != "night-cat" {
		t.Fatal(template.Code, template.Body.String())
	}
	untouched, _ := store.ListActivityConfigHistory(context.Background(), c.ID)
	if len(untouched) != 1 {
		t.Fatal("template changed saved history")
	}
	c.Lottery.Prizes[0].Grade = "A"
	c.Lottery.Price = 6000
	c.Lottery.Prizes[3].UniquePerRound = true
	w = request("PUT", "/gm/api/lotteries", c)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	var saved activities.Config
	json.Unmarshal(w.Body.Bytes(), &saved)
	if saved.Revision != c.Revision+1 || saved.Lottery.Prizes[0].Grade != "A" || !saved.Lottery.Prizes[3].UniquePerRound {
		t.Fatal(saved)
	}
	if w = request("PUT", "/gm/api/lotteries", c); w.Code != 409 {
		t.Fatal("stale revision", w.Code)
	}
	h, _ := store.GetActivityConfig(context.Background(), activities.HalloweenID)
	if w = request("PUT", "/gm/api/lotteries", h); w.Code != 400 {
		t.Fatal("accepted exchange", w.Code)
	}
	changed := saved
	changed.ID = h.ID
	changed.Revision = h.Revision
	if w = request("PUT", "/gm/api/lotteries", changed); w.Code != 400 {
		t.Fatal("overwrote exchange", w.Code)
	}
	history, _ := store.ListActivityConfigHistory(context.Background(), saved.ID)
	if len(history) != 2 {
		t.Fatal(len(history))
	}
	if w = request("GET", "/gm/lucky-star.html", nil); w.Code != 200 || !bytes.Contains(w.Body.Bytes(), []byte("S／A／B／C／D")) {
		t.Fatal("page", w.Code)
	}
}

func TestBubbleLotteryGMManualPeriodAndTimedBubbleValidation(t *testing.T) {
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "bubble.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	catalog, _ := equipment.NewCatalog(nil)
	var items []itemcatalog.Entry
	for _, p := range activities.BubbleLotteryTemplate().Lottery.Prizes {
		items = append(items, itemcatalog.Entry{ID: uint32(p.Reward.Items[0].ItemID), Name: p.Title, RegistryCategory: "bomb"})
	}
	items = append(items, itemcatalog.Entry{ID: 294, Name: "小喇叭", RegistryCategory: "platform"})
	server, err := New(store, items, catalog, "", func(uint32) game.PlayerProfile { return game.DefaultPlayerProfile() })
	if err != nil {
		t.Fatal(err)
	}
	req := func(method, path string, c *activities.Config) *httptest.ResponseRecorder {
		var data []byte
		if c != nil {
			data, _ = json.Marshal(c)
		}
		w := httptest.NewRecorder()
		server.Handler().ServeHTTP(w, httptest.NewRequest(method, path, bytes.NewReader(data)))
		return w
	}
	const route = "/gm/api/lotteries?kind=bubble_lottery"
	w := req("GET", route, nil)
	if w.Code != 200 || w.Body.String() != "[]\n" {
		t.Fatal(w.Code, w.Body.String())
	}
	w = req("GET", "/gm/api/lotteries/template?kind=bubble_lottery", nil)
	var c activities.Config
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &c) != nil || len(c.Lottery.Prizes) != 14 {
		t.Fatal(w.Code, w.Body.String())
	}
	c.ID = "gm-manual-bubble"
	c.Lottery.FirstRarePity = 35
	c.Lottery.Prizes[0].DurationDays = 90
	w = req("PUT", route, &c)
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &c) != nil || c.Revision != 1 {
		t.Fatal(w.Code, w.Body.String())
	}
	c.Lottery.FirstRarePity = 17
	w = req("PUT", route, &c)
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &c) != nil || c.Revision != 2 {
		t.Fatal(w.Code, w.Body.String())
	}
	c.Lottery.Prizes[0].Reward.Items[0].ItemID = 294
	if w = req("PUT", route, &c); w.Code != 400 {
		t.Fatal(w.Code, w.Body.String())
	}
	w = req("GET", "/gm/api/lotteries", nil)
	if bytes.Contains(w.Body.Bytes(), []byte(c.ID)) {
		t.Fatal("bubble card showed in Lucky Star list")
	}
}

func TestWingLotteryGMDraftAndIndependentSwitch(t *testing.T) {
	path := filepath.Join(t.TempDir(), "wing.sqlite")
	store, err := persistence.OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	catalog, _ := equipment.NewCatalog(nil)
	items := []itemcatalog.Entry{{ID: 1863, RegistryCategory: "fpack"}, {ID: 2005, RegistryCategory: "fpack"},
		{ID: 84, RegistryCategory: "cap"}, {ID: 1138, RegistryCategory: "bomb"}}
	s, err := New(store, items, catalog, "", func(uint32) game.PlayerProfile { return game.DefaultPlayerProfile() })
	if err != nil {
		t.Fatal(err)
	}
	request := func(method, url string, body any) *httptest.ResponseRecorder {
		t.Helper()
		var data []byte
		if body != nil {
			data, _ = json.Marshal(body)
		}
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, httptest.NewRequest(method, url, bytes.NewReader(data)))
		return w
	}
	const wingRoute = "/gm/api/lotteries?kind=wing_lottery"
	const wingSwitch = "/gm/api/lotteries/switch?kind=wing_lottery"
	const bubbleSwitch = "/gm/api/lotteries/switch?kind=bubble_lottery"
	w := request("GET", wingRoute, nil)
	var configs []activities.Config
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &configs) != nil || len(configs) != 1 {
		t.Fatal(w.Code, w.Body.String())
	}
	c := configs[0]
	if c.Status != "draft" || c.DisplayEnabled || c.ClaimEnabled || len(c.Lottery.Prizes) != 3 {
		t.Fatal(c)
	}
	for _, p := range c.Lottery.Prizes {
		if p.Weight != 0 || p.DurationDays != 0 || p.Grade != "" {
			t.Fatal("draft filled an unconfigured value", p)
		}
	}
	w = request("PUT", wingRoute, c)
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &c) != nil {
		t.Fatal(w.Code, w.Body.String())
	}
	invalid := c
	invalid.Status = "published"
	invalid.StartsAt, invalid.EarnEndsAt, invalid.ClaimEndsAt = time.Now().Add(-time.Hour), time.Now().Add(time.Hour), time.Now().Add(time.Hour)
	if w = request("PUT", wingRoute, invalid); w.Code != 400 {
		t.Fatal("published incomplete pool", w.Code, w.Body.String())
	}
	checkSwitch := func(url string, want bool) {
		t.Helper()
		w := request("GET", url, nil)
		var data map[string]bool
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &data) != nil || len(data) != 1 || data["enabled"] != want {
			t.Fatal(url, w.Code, w.Body.String())
		}
	}
	checkSwitch(wingSwitch, false)
	checkSwitch(bubbleSwitch, true)
	if w = request("PUT", wingSwitch, map[string]bool{"enabled": true}); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w = request("PUT", bubbleSwitch, map[string]bool{"enabled": false}); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	checkSwitch(wingSwitch, true)
	checkSwitch(bubbleSwitch, false)
	if w = request("PUT", wingSwitch, map[string]bool{}); w.Code != 400 {
		t.Fatal("missing enabled field", w.Code, w.Body.String())
	}
	c.Lottery.Prizes[0].Reward.Items[0].ItemID = 1138
	if w = request("PUT", wingRoute, c); w.Code != 400 {
		t.Fatal("accepted a bubble as a wing award", w.Code, w.Body.String())
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := persistence.OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	for _, kind := range []string{activities.WingLotteryKind, activities.BubbleLotteryKind} {
		if enabled, err := reopened.CardLotteryEnabled(t.Context(), kind); err != nil || enabled != (kind == activities.WingLotteryKind) {
			t.Fatal("switch after reopening", kind, enabled, err)
		}
	}
}
