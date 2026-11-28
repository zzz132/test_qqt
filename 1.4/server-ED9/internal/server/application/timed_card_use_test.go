package application

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/game/itemcatalog"
	"qqtang/internal/game/shopcatalog"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestTimedCardsPurchaseStockThenConsumeOnUse(t *testing.T) {
	for _, id := range []uint16{4052, 4055, 4058, 4061, 4062} {
		t.Run(fmt.Sprint(id), func(t *testing.T) {
			store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			service, err := NewPlayerService(store, nil)
			if err != nil {
				t.Fatal(err)
			}
			const uin uint32 = 1000001
			seed := game.DefaultPlayerProfile()
			seed.GameInfo.Money = 300000
			if _, err = service.LoadOrCreate(t.Context(), uin, seed); err != nil {
				t.Fatal(err)
			}
			commodity := uint32(id)
			if id == 4062 {
				commodity = 104061
			}
			catalog, err := shopcatalog.NewCatalog(850, []itemcatalog.RegistryEntry{{ItemID: uint32(id), Category: "card", ResourceID: uint32(id), Name: "card"}}, []itemcatalog.CommodityEntry{{CommodityID: commodity, Category: "card", ResourceID: uint32(id), Name: "card"}}, 10)
			if err != nil {
				t.Fatal(err)
			}
			bought, err := service.PurchaseCommodityQuantity(t.Context(), uin, catalog, commodity, PaymentGameMoney, false, 2)
			if err != nil || bought.Status != PurchaseSuccess || len(bought.Profile.Inventory) != 1 || bought.Profile.Inventory[0].NumOfItem != 2 {
				t.Fatalf("purchase: %+v %v", bought, err)
			}
			kind, duration, _ := persistence.TimedEffectSpec(id)
			now := time.Now().Truncate(time.Second)
			if _, _, active, err := store.ActiveTimedEffect(t.Context(), uin, kind, now); err != nil || active {
				t.Fatalf("purchase activated: %t %v", active, err)
			}
			profile, changed, expiry, err := service.ActivateTimedCard(t.Context(), uin, id, now)
			wantExpiry := time.Unix(now.Add(duration).Unix(), 0)
			if kind == persistence.TimedEffectChatTome {
				wantExpiry = persistence.ChatTomeDayStart(now).Add(duration)
			}
			if err != nil || len(changed) != 1 || changed[0].NumOfItem != 1 || profile.Inventory[0].NumOfItem != 1 || !expiry.Equal(wantExpiry) {
				t.Fatalf("use: %+v %v %v", changed, expiry, err)
			}
			if _, _, _, err = service.ActivateTimedCard(t.Context(), uin, id, now); err == nil {
				t.Fatal("overlap consumed stock")
			}
			profile, changed, _, err = service.ActivateTimedCard(t.Context(), uin, id, expiry)
			if err != nil || len(profile.Inventory) != 0 || len(changed) != 1 || changed[0].NumOfItem != 0 {
				t.Fatalf("final consumption: %+v %+v %v", profile.Inventory, changed, err)
			}
		})
	}
}
