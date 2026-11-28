package gm

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"qqtang/internal/game/equipment"
	"qqtang/internal/game/itemcatalog"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestGMRewardsAddToMultipleAccountsAndReloadAfterCommit(t *testing.T) {
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx := context.Background()
	for _, uin := range []uint32{1000001, 1000002} {
		profile := game.DefaultPlayerProfile()
		profile.GameInfo.Money = 100
		profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(20043, 7)}
		profile.Inventory[0].ItemEffect = 3
		if err := store.Save(ctx, uin, profile); err != nil {
			t.Fatal(err)
		}
	}
	catalog, _ := equipment.NewCatalog(nil)
	var reloaded []uint32
	server, err := New(store, []itemcatalog.Entry{{ID: 20043}, {ID: 20044}}, catalog, t.TempDir(), func(uint32) game.PlayerProfile { return game.DefaultPlayerProfile() }, WithProfileReload(func(uin uint32) {
		// A hook must observe the entire batch, not a partially committed grant.
		for _, target := range []uint32{1000001, 1000002} {
			profile, err := store.Load(ctx, target)
			if err != nil || profile.GameInfo.Money != 150 {
				t.Errorf("reload sees incomplete reward for %d: %+v, %v", target, profile.GameInfo, err)
			}
		}
		reloaded = append(reloaded, uin)
	}))
	if err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/gm/api/rewards", strings.NewReader(`{"uins":[1000001,1000002],"money":50,"items":[{"item_id":20043,"quantity":3},{"item_id":20044,"quantity":5}]}`))
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("grant = %d: %s", response.Code, response.Body.String())
	}
	var result struct {
		OK    bool `json:"ok"`
		Count int  `json:"recipient_count"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil || !result.OK || result.Count != 2 {
		t.Fatalf("result = %+v, %v", result, err)
	}
	if !reflect.DeepEqual(reloaded, []uint32{1000001, 1000002}) {
		t.Fatalf("reloads = %v", reloaded)
	}
	for _, uin := range reloaded {
		owned, found, err := store.InventoryItem(ctx, uin, 20043)
		if err != nil || !found || owned.NumOfItem != 10 || owned.ItemEffect != 3 {
			t.Fatalf("existing item = %+v/%v, %v", owned, found, err)
		}
		owned, found, err = store.InventoryItem(ctx, uin, 20044)
		if err != nil || !found || owned.NumOfItem != 5 || owned.AvailPeriod != game.LocalPermanentAvailablePeriod {
			t.Fatalf("new item = %+v/%v, %v", owned, found, err)
		}
	}
}

func TestGMRewardsRejectInvalidBatchesWithoutPartialGrants(t *testing.T) {
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx := context.Background()
	first := game.DefaultPlayerProfile()
	first.GameInfo.Money = 100
	first.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(20043, 7)}
	second := game.DefaultPlayerProfile()
	second.GameInfo.Money = game.MaxGameMoney
	for uin, profile := range map[uint32]game.PlayerProfile{1000001: first, 1000002: second} {
		if err := store.Save(ctx, uin, profile); err != nil {
			t.Fatal(err)
		}
	}
	catalog, _ := equipment.NewCatalog(nil)
	reloads := 0
	server, err := New(store, []itemcatalog.Entry{{ID: 20043}, {ID: 20044}}, catalog, t.TempDir(), func(uint32) game.PlayerProfile { return game.DefaultPlayerProfile() }, WithProfileReload(func(uint32) { reloads++ }))
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name, body string
		status     int
	}{
		{"empty recipients", `{"uins":[],"money":1}`, http.StatusBadRequest},
		{"zero recipient", `{"uins":[0],"money":1}`, http.StatusBadRequest},
		{"duplicate recipients", `{"uins":[1000001,1000001],"money":1}`, http.StatusBadRequest},
		{"empty reward", `{"uins":[1000001],"money":0}`, http.StatusBadRequest},
		{"negative money", `{"uins":[1000001],"money":-1}`, http.StatusBadRequest},
		{"large money", `{"uins":[1000001],"money":100000000}`, http.StatusBadRequest},
		{"zero quantity", `{"uins":[1000001],"items":[{"item_id":20043,"quantity":0}]}`, http.StatusBadRequest},
		{"large quantity", `{"uins":[1000001],"items":[{"item_id":20043,"quantity":100000}]}`, http.StatusBadRequest},
		{"duplicate items", `{"uins":[1000001],"items":[{"item_id":20043,"quantity":1},{"item_id":20043,"quantity":1}]}`, http.StatusBadRequest},
		{"unknown item", `{"uins":[1000001],"money":1,"items":[{"item_id":19999,"quantity":1}]}`, http.StatusBadRequest},
		{"wide item id", `{"uins":[1000001],"items":[{"item_id":65536,"quantity":1}]}`, http.StatusBadRequest},
		{"missing last recipient", `{"uins":[1000001,1000003],"money":1,"items":[{"item_id":20044,"quantity":2}]}`, http.StatusNotFound},
		{"last recipient balance full", `{"uins":[1000001,1000002],"money":1,"items":[{"item_id":20044,"quantity":2}]}`, http.StatusConflict},
	} {
		t.Run(test.name, func(t *testing.T) {
			response := httptest.NewRecorder()
			server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/gm/api/rewards", strings.NewReader(test.body)))
			if response.Code != test.status {
				t.Fatalf("status = %d: %s", response.Code, response.Body.String())
			}
			profile, err := store.Load(ctx, 1000001)
			if err != nil || profile.GameInfo.Money != 100 || len(profile.Inventory) != 1 || profile.Inventory[0].NumOfItem != 7 {
				t.Fatalf("failed grant changed first recipient: %+v, %v", profile, err)
			}
			if reloads != 0 {
				t.Fatalf("failed grant reloaded %d profiles", reloads)
			}
		})
	}
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/gm/api/rewards", nil))
	if response.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET status = %d", response.Code)
	}

	// Inventory saturation must roll back earlier recipients and currency too.
	second.GameInfo.Money = 0
	second.Inventory = nil
	for id := uint16(1); id <= game.MaxInventoryKindCount; id++ {
		second.Inventory = append(second.Inventory, game.NewPermanentItemInfo(id, 1))
	}
	if err := store.Save(ctx, 1000002, second); err != nil {
		t.Fatal(err)
	}
	response = httptest.NewRecorder()
	server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/gm/api/rewards", strings.NewReader(`{"uins":[1000001,1000002],"money":1,"items":[{"item_id":20044,"quantity":2}]}`)))
	if response.Code != http.StatusConflict {
		t.Fatalf("full inventory = %d: %s", response.Code, response.Body.String())
	}
	profile, _ := store.Load(ctx, 1000001)
	if profile.GameInfo.Money != 100 || len(profile.Inventory) != 1 || reloads != 0 {
		t.Fatalf("full inventory partially granted: %+v", profile)
	}
}

func TestGMRewardPermanentItemsHandleExpiredRowsAndOverflow(t *testing.T) {
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx := context.Background()
	profile := game.DefaultPlayerProfile()
	profile.Inventory = []game.ItemInfo{
		{ItemID: 22, NumOfItem: 9, BuyTime: uint32(time.Now().Add(-time.Hour).Unix()), AvailPeriod: 60},
		game.NewPermanentItemInfo(20043, math.MaxUint32),
	}
	if err := store.Save(ctx, 1000001, profile); err != nil {
		t.Fatal(err)
	}
	grant := persistence.RewardGrant{UINs: []uint32{1000001}, Items: []persistence.RewardItem{{ItemID: 22, Quantity: 2}}}
	if err := store.GrantRewards(ctx, grant); err != nil {
		t.Fatal(err)
	}
	item, found, err := store.InventoryItem(ctx, 1000001, 22)
	if err != nil || !found || item.NumOfItem != 2 || item.BuyTime != 0 || item.AvailPeriod != game.LocalPermanentAvailablePeriod {
		t.Fatalf("expired reward row = %+v/%v, %v", item, found, err)
	}
	grant.Items = []persistence.RewardItem{{ItemID: 22, Quantity: 1}, {ItemID: 20043, Quantity: 1}}
	if err := store.GrantRewards(ctx, grant); err == nil {
		t.Fatal("quantity overflow accepted")
	}
	item, _, _ = store.InventoryItem(ctx, 1000001, 22)
	if item.NumOfItem != 2 {
		t.Fatalf("overflow partially granted: %+v", item)
	}
}
