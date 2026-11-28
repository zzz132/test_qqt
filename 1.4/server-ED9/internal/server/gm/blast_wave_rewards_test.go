package gm

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"qqtang/internal/game/authoreditems"
	"qqtang/internal/game/equipment"
	"qqtang/internal/game/itemcatalog"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestGMCanGrantDelistedBlastWaves(t *testing.T) {
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	const uin = 1000001
	ctx := t.Context()
	if err := store.Save(ctx, uin, game.DefaultPlayerProfile()); err != nil {
		t.Fatal(err)
	}
	items := []itemcatalog.Entry{{ID: 34008, RegistryCategory: "blastwave"}, {ID: 34009, RegistryCategory: "blastwave"}}
	catalog, err := equipment.NewCatalog(items)
	if err != nil {
		t.Fatal(err)
	}
	reloaded := false
	server, err := New(store, items, catalog, t.TempDir(), func(uint32) game.PlayerProfile { return game.DefaultPlayerProfile() }, WithProfileReload(func(uint32) { reloaded = true }))
	if err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/gm/api/rewards", strings.NewReader(`{"uins":[1000001],"items":[{"item_id":34008,"quantity":1,"available_period":2592000},{"item_id":34009,"quantity":1}]}`)))
	if response.Code != http.StatusOK || !reloaded {
		t.Fatalf("grant = %d, reloaded=%t: %s", response.Code, reloaded, response.Body.String())
	}
	for id, period := range map[uint16]uint32{34008: 2592000, 34009: game.LocalPermanentAvailablePeriod} {
		owned, found, err := store.InventoryItem(ctx, uin, id)
		if err != nil || !found || !authoreditems.GMOnly(uint32(id)) || owned.NumOfItem != 1 || owned.AvailPeriod != period || !owned.ActiveAt(time.Now()) {
			t.Fatalf("event-only item %d: %+v/%t, %v", id, owned, found, err)
		}
	}
	if worn, err := store.LoadEquipment(ctx, uin); err != nil || len(worn) != 0 {
		t.Fatalf("grant must not auto-equip: %+v, %v", worn, err)
	}
}
