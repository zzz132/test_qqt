package gm

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"qqtang/internal/game/equipment"
	"qqtang/internal/game/itemcatalog"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func gmItemTermsFixture(t *testing.T) (*persistence.PlayerStore, *Server, game.ItemInfo) {
	t.Helper()
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	owned := game.ItemInfo{ItemID: 32998, NumOfItem: 1, ItemStatus: 1, ItemRoleID: 9, ItemEffect: 20, ItemColor: 18,
		BuyTime: uint32(time.Now().Add(-2 * time.Hour).Unix()), AvailPeriod: persistence.GMThirtyDayPeriod}
	profile := game.DefaultPlayerProfile()
	profile.Nickname = "GM期限验收"
	profile.Inventory = []game.ItemInfo{owned}
	if err := store.Save(t.Context(), 1000001, profile); err != nil {
		t.Fatal(err)
	}
	catalog, _ := equipment.NewCatalog(nil)
	server, err := New(store, []itemcatalog.Entry{{ID: 32998, Name: "金红虎魂·游走雷电", Kind: "avatar-cosmetic"}, {ID: 32999, Name: "银紫虎魂·游走雷电", Kind: "avatar-cosmetic"}}, catalog, t.TempDir(), func(uint32) game.PlayerProfile { return game.DefaultPlayerProfile() })
	if err != nil {
		t.Fatal(err)
	}
	return store, server, owned
}

func gmItemTermsCall(t *testing.T, server *Server, method, path, body string, status int) {
	t.Helper()
	r := httptest.NewRecorder()
	server.Handler().ServeHTTP(r, httptest.NewRequest(method, path, strings.NewReader(body)))
	if r.Code != status {
		t.Fatalf("%s %s: %d %s", method, path, r.Code, r.Body.String())
	}
}

func gmTermsOwned(t *testing.T, store *persistence.PlayerStore, id uint16) game.ItemInfo {
	t.Helper()
	item, found, err := store.InventoryItem(t.Context(), 1000001, id)
	if err != nil || !found {
		t.Fatalf("item %d: %+v %v %v", id, item, found, err)
	}
	return item
}

func TestGMItemTermsRewardsPreserveForgeAndExtendRental(t *testing.T) {
	store, server, before := gmItemTermsFixture(t)
	gmItemTermsCall(t, server, "POST", "/gm/api/rewards", `{"uins":[1000001],"items":[{"item_id":32998,"quantity":2,"available_period":2592000},{"item_id":32999,"quantity":1,"available_period":4294967295}]}`, 200)
	after := gmTermsOwned(t, store, 32998)
	if after.NumOfItem != 3 || after.ItemEffect != before.ItemEffect || after.ItemColor != before.ItemColor || after.ItemRoleID != before.ItemRoleID || after.ItemStatus != before.ItemStatus {
		t.Fatalf("metadata changed: %+v -> %+v", before, after)
	}
	if uint64(after.BuyTime)+uint64(after.AvailPeriod) != uint64(before.BuyTime)+uint64(before.AvailPeriod)+uint64(persistence.GMThirtyDayPeriod) {
		t.Fatalf("rental not extended once: %+v -> %+v", before, after)
	}
	permanent := gmTermsOwned(t, store, 32999)
	if permanent.BuyTime != 0 || permanent.AvailPeriod != game.LocalPermanentAvailablePeriod {
		t.Fatalf("permanent: %+v", permanent)
	}
	gmItemTermsCall(t, server, "POST", "/gm/api/rewards", `{"uins":[1000001],"items":[{"item_id":32999,"quantity":1,"available_period":2592000}]}`, 200)
	if item := gmTermsOwned(t, store, 32999); item.NumOfItem != 2 || item.BuyTime != 0 || item.AvailPeriod != game.LocalPermanentAvailablePeriod {
		t.Fatalf("permanent shortened: %+v", item)
	}
	gmItemTermsCall(t, server, "POST", "/gm/api/rewards", `{"uins":[1000001],"items":[{"item_id":32998,"quantity":1}]}`, 200)
	if item := gmTermsOwned(t, store, 32998); item.ItemEffect != 20 || item.ItemColor != 18 || item.AvailPeriod != game.LocalPermanentAvailablePeriod {
		t.Fatalf("default permanent cleared forge: %+v", item)
	}
	history, err := store.ListGMHistory(t.Context(), "rewards", 1, 20)
	if err != nil || len(history.Records) != 3 || history.Records[2].Details.Items[0].AvailablePeriod != persistence.GMThirtyDayPeriod {
		t.Fatalf("term audit: %+v %v", history, err)
	}
}

func TestGMItemTermsInventoryPatchKeepsMetadataAndHonorsSelectedTerm(t *testing.T) {
	store, server, before := gmItemTermsFixture(t)
	reloads := 0
	server.profileReload = func(uint32) { reloads++ }
	gmItemTermsCall(t, server, "PUT", "/gm/api/accounts/1000001/inventory/32998", `{"quantity":7}`, 200)
	want := before
	want.NumOfItem = 7
	if item := gmTermsOwned(t, store, 32998); item != want {
		t.Fatalf("quantity patch erased metadata: %+v want %+v", item, want)
	}
	gmItemTermsCall(t, server, "PUT", "/gm/api/accounts/1000001/inventory/32998", `{"quantity":7,"available_period":2592000}`, 200)
	item := gmTermsOwned(t, store, 32998)
	if item.AvailPeriod != persistence.GMThirtyDayPeriod || item.BuyTime < uint32(time.Now().Add(-5*time.Second).Unix()) || item.ItemEffect != 20 || item.ItemColor != 18 {
		t.Fatalf("30 day setting: %+v", item)
	}
	gmItemTermsCall(t, server, "PUT", "/gm/api/accounts/1000001/inventory/32998", `{"quantity":7,"available_period":4294967295}`, 200)
	item = gmTermsOwned(t, store, 32998)
	if item.BuyTime != 0 || item.AvailPeriod != game.LocalPermanentAvailablePeriod || item.ItemEffect != 20 || item.ItemColor != 18 || reloads != 3 {
		t.Fatalf("permanent setting: %+v reloads=%d", item, reloads)
	}
	for _, body := range []string{`{"quantity":8,"available_period":60}`, `{"quantity":0,"available_period":2592000}`, `{"quantity":8,"effect":0,"color":0}`} {
		gmItemTermsCall(t, server, "PUT", "/gm/api/accounts/1000001/inventory/32998", body, 400)
		if got := gmTermsOwned(t, store, 32998); got != item {
			t.Fatalf("invalid patch mutated record: %+v", got)
		}
	}
}

func TestGMItemTermsBatchRejectsInvalidTermsAndRevivesExpiredQuantity(t *testing.T) {
	store, server, before := gmItemTermsFixture(t)
	gmItemTermsCall(t, server, "POST", "/gm/api/rewards", `{"uins":[1000001],"money":1,"items":[{"item_id":32999,"quantity":1},{"item_id":32998,"quantity":1,"available_period":60}]}`, 400)
	if got := gmTermsOwned(t, store, 32998); got != before {
		t.Fatalf("partial batch: %+v", got)
	}
	profile, err := store.Load(t.Context(), 1000001)
	if err != nil {
		t.Fatal(err)
	}
	profile.Inventory[0].BuyTime = 1
	if err := store.Save(t.Context(), 1000001, profile); err != nil {
		t.Fatal(err)
	}
	gmItemTermsCall(t, server, "POST", "/gm/api/rewards", `{"uins":[1000001],"items":[{"item_id":32998,"quantity":2,"available_period":2592000}]}`, 200)
	item := gmTermsOwned(t, store, 32998)
	if item.NumOfItem != 2 || item.AvailPeriod != persistence.GMThirtyDayPeriod || item.ItemEffect != 20 || item.ItemColor != 18 {
		t.Fatalf("expired record revived wrong: %+v", item)
	}
}

// Real browser opt-in: only a temporary SQLite DB and loopback HTTP listener.
func TestGMItemTermsBrowserFixture(t *testing.T) {
	file := os.Getenv("QQT_GM_ITEM_TERMS_BROWSER_FIXTURE")
	if file == "" {
		t.Skip("opt-in browser fixture")
	}
	store, server, _ := gmItemTermsFixture(t)
	httpServer := httptest.NewServer(server.Handler())
	defer httpServer.Close()
	info, _ := json.Marshal(map[string]string{"url": httpServer.URL})
	if err := os.WriteFile(file, info, 0600); err != nil {
		t.Fatal(err)
	}
	fmt.Println("GM item terms browser fixture ready")
	deadline := time.Now().Add(10 * time.Minute)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(file + ".stop"); err == nil {
			profile, err := store.Load(t.Context(), 1000001)
			if err != nil {
				t.Fatal(err)
			}
			raw, _ := json.MarshalIndent(profile.Inventory, "", "  ")
			if err := os.WriteFile(file+".inventory.json", raw, 0600); err != nil {
				t.Fatal(err)
			}
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("GM item terms browser fixture timed out")
}
