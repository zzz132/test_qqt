package gm

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"qqtang/internal/game/activities"
	"qqtang/internal/game/equipment"
	"qqtang/internal/game/itemcatalog"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
	"testing"
)

func TestActivityBossGMConfigCatalogAndValidation(t *testing.T) {
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	entries := []itemcatalog.Entry{}
	for _, id := range []uint32{32001, 32003, 32004, 32005, 32006, 28081, 28082, 28083, 28084, 20065} {
		entries = append(entries, itemcatalog.Entry{ID: id, Name: "材料"})
	}
	catalog, _ := equipment.NewCatalog(nil)
	server, err := New(store, entries, catalog, "", func(uint32) game.PlayerProfile { return game.DefaultPlayerProfile() })
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	server.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/gm/api/activities/boss-catalog", nil))
	var bosses []struct {
		ID   string
		Name string
		HP   uint16
	}
	if err = json.Unmarshal(w.Body.Bytes(), &bosses); err != nil || len(bosses) != 12 {
		t.Fatal(w.Code, w.Body.String(), err)
	}
	c, _ := store.GetActivityConfig(t.Context(), activities.HalloweenID)
	for _, b := range bosses {
		sources := c.BossSources(b.ID)
		if b.ID == "golden_prince" {
			if b.Name != "杰王子战士" || b.HP != 10 || len(sources) != 0 {
				t.Fatal("unexpected inner prince defaults", b, sources)
			}
			continue
		}
		if b.ID == "jie_prince" {
			if b.Name != "杰王子" || b.HP != 5 || len(sources) != 0 {
				t.Fatal("unexpected Jie Prince catalog or default activity rule", b, sources)
			}
			continue
		}
		if len(sources) != 1 {
			t.Fatal("missing catalog boss", b)
		}
		d, ok := c.Drop(sources[0])
		if !ok || (b.HP == 5 && d.ItemID != activities.CandyID) || (b.HP == 10 && d.ItemID != activities.GiftBoxID) || (b.HP != 5 && b.HP != 10) {
			t.Fatal(b, d)
		}
	}

	c.BossDrops = &activities.BossDropConfig{Bosses: []activities.BossDropRule{{BossID: "sailor", Enabled: true, MinElapsedSeconds: 30, MinRealPlayers: 1, Drops: []activities.BossDropItem{{ID: "box", Enabled: true, ItemID: activities.GiftBoxID, QuotaSource: activities.SourceBoss5, ChanceBPS: 1725, Quantity: 4}}}}}
	save := func(c activities.Config) *httptest.ResponseRecorder {
		b, _ := json.Marshal(c)
		w := httptest.NewRecorder()
		server.Handler().ServeHTTP(w, httptest.NewRequest("PUT", "/gm/api/activities", bytes.NewReader(b)))
		return w
	}
	w = save(c)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	var saved activities.Config
	json.Unmarshal(w.Body.Bytes(), &saved)
	if saved.BossDrops == nil || saved.BossDrops.Bosses[0].MinElapsedSeconds != 30 || saved.BossDrops.Bosses[0].Drops[0].ChanceBPS != 1725 || saved.BossDrops.Bosses[0].MinRealPlayers != 1 {
		t.Fatal(saved)
	}
	saved.BossDrops.Bosses[0].Drops[0].ItemID = 28083
	if w = save(saved); w.Code != 400 {
		t.Fatal("pet allowed as ground material", w.Code)
	}
	saved.BossDrops.Bosses[0].Drops[0].ItemID = activities.GiftBoxID
	saved.BossDrops.Bosses[0].BossID = "not-a-boss"
	if w = save(saved); w.Code != 400 {
		t.Fatal("unknown boss accepted", w.Code)
	}
	history, _ := store.ListActivityConfigHistory(t.Context(), c.ID)
	if len(history) < 2 || history[0].Config.BossDrops == nil || history[1].Config.BossDrops == nil || len(history[1].Config.BossDrops.Bosses) != 10 {
		t.Fatal("history changed")
	}
}

func TestStarfleeceActivityGMMapAndOfferEdits(t *testing.T) {
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "stars.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	c, err := store.GetActivityConfig(t.Context(), activities.StarfleeceActivityID)
	if err != nil {
		t.Fatal(err)
	}
	entries := []itemcatalog.Entry{{ID: uint32(activities.StarfleeceStarID), Name: "星星", RegistryCategory: "platform"}}
	for _, offer := range c.Offers {
		entries = append(entries, itemcatalog.Entry{ID: uint32(offer.Reward.Items[0].ItemID), Name: offer.Title})
	}
	catalog, _ := equipment.NewCatalog(nil)
	server, err := New(store, entries, catalog, "", func(uint32) game.PlayerProfile { return game.DefaultPlayerProfile() })
	if err != nil {
		t.Fatal(err)
	}
	save := func(c activities.Config) *httptest.ResponseRecorder {
		data, err := json.Marshal(c)
		if err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		server.Handler().ServeHTTP(w, httptest.NewRequest("PUT", "/gm/api/activities", bytes.NewReader(data)))
		return w
	}
	c.BossDrops.Bosses[0].Drops[0].Enabled = false
	c.BossDrops.Bosses[0].Drops[1].ChanceBPS = 4321
	c.BossDrops.Bosses[0].Drops[1].Quantity = 3
	c.Offers[0].MaxPerPeriod = 3
	c.Offers[1].DurationDays = 45
	if got := save(c); got.Code != 200 {
		t.Fatal(got.Code, got.Body.String())
	}
	stored, err := store.GetActivityConfig(t.Context(), c.ID)
	if err != nil {
		t.Fatal(err)
	}
	names := stored.BossSourcesForMap("jie_prince", 311)
	if len(names) != 1 || len(stored.BossSourcesForMap("jie_prince", 217)) != 0 || stored.Offers[0].PeriodLimit() != 3 || stored.Offers[1].DurationDays != 45 {
		t.Fatal(stored)
	}
	rule, ok := stored.Drop(names[0])
	if !ok || rule.ChanceBPS != 4321 || rule.Quantity != 3 {
		t.Fatal(rule)
	}
	stored.BossDrops.Bosses[0].Drops[1].MapID = 218
	if got := save(stored); got.Code != 400 {
		t.Fatal(got.Code, got.Body.String())
	}
}
