package gm

import (
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"qqtang/internal/game/activities"
	"qqtang/internal/game/equipment"
	"qqtang/internal/game/itemcatalog"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestGMVIPRewardPickerAndConfiguration(t *testing.T) {
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "vip.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	entries := []itemcatalog.Entry{{ID: 121, Name: "VIP卡"}, {ID: 30121, Name: "VIP卡[1日"}, {ID: 30122, Name: "VIP卡[7日"}, {ID: 30123, Name: "VIP卡[3日"}}
	catalog, _ := equipment.NewCatalog(nil)
	server, err := New(store, entries, catalog, "", func(uint32) game.PlayerProfile { return game.DefaultPlayerProfile() })
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	server.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/gm/api/items?ids=121,30121,30122,30123", nil))
	var result struct {
		Items []itemView `json:"items"`
	}
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Items) != 4 {
		t.Fatal(result.Items)
	}
	for _, item := range result.Items {
		if item.ID == 121 {
			if item.RewardBlockedReason == "" || !strings.Contains(item.Name, "权益") {
				t.Fatal(item)
			}
		} else if item.RewardBlockedReason != "" || !strings.Contains(item.Name, "待使用") {
			t.Fatal(item)
		}
	}
	for _, id := range []uint16{121, 30121, 30122, 30123} {
		cfg := activities.Config{ID: "vip-test", Title: "VIP礼包", Kind: "gift", Status: "draft",
			Offers: []activities.Offer{{ID: "vip", Title: "VIP", OncePerPeriod: true, Reward: activities.Reward{Items: []activities.ItemAmount{{ItemID: id, Quantity: 1}}}}}}
		err := server.validateActivityItems(cfg)
		if (err != nil) != (id == 121) {
			t.Fatalf("gift %d: %v", id, err)
		}
		cfg.Offers = nil
		cfg.Kind = "lottery"
		cfg.Lottery = &activities.LotteryRule{Prizes: []activities.Prize{{ID: "vip", Title: "VIP", Reward: activities.Reward{Items: []activities.ItemAmount{{ItemID: id, Quantity: 1}}}}}}
		err = server.validateActivityItems(cfg)
		if (err != nil) != (id == 121) {
			t.Fatalf("lottery %d: %v", id, err)
		}
	}
}
