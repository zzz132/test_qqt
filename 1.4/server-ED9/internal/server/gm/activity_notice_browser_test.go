package gm

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"qqtang/internal/game/activities"
	"qqtang/internal/game/equipment"
	"qqtang/internal/game/itemcatalog"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
	"testing"
	"time"
)

// Opt-in isolated HTTP fixture for the real embedded GM pages. No player DB or
// running game is used. The browser test creates a .stop file when finished.
func TestNoticeBrowserFixture(t *testing.T) {
	file := os.Getenv("QQT_NOTICE_BROWSER_FIXTURE")
	if file == "" {
		t.Skip("opt-in browser fixture")
	}
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	entries := []itemcatalog.Entry{}
	for _, id := range []uint32{32001, 32003, 32004, 32005, 32006, 28081, 28082, 28083, 28084, 20055, 20056, 20057, 20065} {
		entries = append(entries, itemcatalog.Entry{ID: id, Name: map[uint32]string{32005: "节日糖果", 32006: "礼盒", 28083: "霜月猫爵", 20055: "青水晶", 20056: "蓝水晶", 20057: "紫水晶"}[id]})
	}
	for _, p := range activities.BubbleLotteryTemplate().Lottery.Prizes {
		entries = append(entries, itemcatalog.Entry{ID: uint32(p.Reward.Items[0].ItemID), Name: p.Title, RegistryCategory: "bomb"})
	}
	eq, err := equipment.NewCatalog(nil)
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(store, entries, eq, "", func(uint32) game.PlayerProfile { return game.DefaultPlayerProfile() })
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 10, 24, 0, 0, 0, 0, activities.Beijing)
	end := time.Date(2099, 1, 1, 0, 0, 0, 0, activities.Beijing)
	exchange := activities.Config{ID: "notice-exchange-test", Title: "圣诞节公告测试", Kind: "exchange", Status: "published", DisplayEnabled: true, ClaimEnabled: true, StartsAt: start, EarnEndsAt: end, ClaimEndsAt: end, Login: &activities.LoginRule{ItemID: 32005, Quantity: 1}, Buy: &activities.BuyRule{ItemID: 32005, UnitPrice: 5000, DailyLimit: 2}, Offers: []activities.Offer{{ID: "reward", Title: "节日礼物", Costs: []activities.ItemAmount{{ItemID: 32005, Quantity: 20}}, Reward: activities.Reward{Items: []activities.ItemAmount{{ItemID: 20055, Quantity: 1}}}, OncePerPeriod: true}}}
	lottery := activities.DefaultConfigs()[1]
	lottery.ID = "notice-lottery-test"
	lottery.Title = "圣诞欢乐星测试"
	lottery.StartsAt = start
	lottery.EarnEndsAt = end
	lottery.ClaimEndsAt = end
	for _, c := range []activities.Config{exchange, lottery} {
		c.Revision = 0
		if _, err := store.SaveActivityConfig(t.Context(), c, "ui-fixture"); err != nil {
			t.Fatal(err)
		}
	}
	http := httptest.NewServer(s.Handler())
	defer http.Close()
	b, _ := json.Marshal(map[string]string{"url": http.URL, "exchange": exchange.ID, "lottery": lottery.ID})
	if err := os.WriteFile(file, b, 0600); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(180 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(file + ".stop"); err == nil {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("browser fixture timed out")
}
