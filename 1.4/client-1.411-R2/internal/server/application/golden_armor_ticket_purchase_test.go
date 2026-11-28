package application

import (
	"path/filepath"
	"qqtang/internal/game/itemcatalog"
	"qqtang/internal/game/shopcatalog"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
	"strconv"
	"testing"
)

// Exercise the authoritative service and durable SQLite wallet/inventory, then
// reopen both store and catalog as on restart. No fake settlement or grants.
func TestGoldenArmorTicketPurchaseAndInsufficientFundsPersist(t *testing.T) {
	for _, id := range []uint32{990, 991} {
		t.Run(strconv.FormatUint(uint64(id), 10), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "tickets.sqlite")
			store, err := persistence.OpenPlayerStore(path)
			if err != nil {
				t.Fatal(err)
			}
			catalogFor := func() *shopcatalog.Catalog {
				c, e := shopcatalog.NewCatalog(848, []itemcatalog.RegistryEntry{{ItemID: id, Category: "platform", ResourceID: id - 900, Name: "门票"}}, []itemcatalog.CommodityEntry{{CommodityID: id, Category: "platform", ResourceID: id - 900, Name: "门票"}}, 0)
				if e != nil {
					t.Fatal(e)
				}
				return c
			}
			service, err := NewPlayerService(store, nil)
			if err != nil {
				t.Fatal(err)
			}
			const rich uint32 = 1000900
			const poor uint32 = 1000901
			for uin, money := range map[uint32]uint32{rich: 1500, poor: 999} {
				p := game.DefaultPlayerProfile()
				p.Inventory = nil
				p.GameInfo.Money = money
				if err = store.Save(t.Context(), uin, p); err != nil {
					t.Fatal(err)
				}
			}
			result, err := service.PurchaseCommodityQuantity(t.Context(), rich, catalogFor(), id, PaymentGameMoney, false, 1)
			if err != nil || result.Status != PurchaseSuccess || result.BalanceLeft != 500 || result.Product.Quantity != 1 || result.Product.SugarPrice != 1000 {
				t.Fatalf("purchase=%+v err=%v", result, err)
			}
			result, err = service.PurchaseCommodityQuantity(t.Context(), poor, catalogFor(), id, PaymentGameMoney, false, 1)
			if err != nil || result.Status != PurchaseInsufficientFunds {
				t.Fatalf("insufficient=%+v err=%v", result, err)
			}
			if err = store.Close(); err != nil {
				t.Fatal(err)
			}
			store, err = persistence.OpenPlayerStore(path)
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			if _, ok := catalogFor().Lookup(id); !ok {
				t.Fatal("offer lost on rebuild")
			}
			for uin, money := range map[uint32]uint32{rich: 500, poor: 999} {
				p, e := store.Load(t.Context(), uin)
				if e != nil {
					t.Fatal(e)
				}
				if p.GameInfo.Money != money {
					t.Fatalf("money=%d want=%d", p.GameInfo.Money, money)
				}
				if uin == poor {
					if len(p.Inventory) != 0 {
						t.Fatalf("insufficient granted=%+v", p.Inventory)
					}
				} else if len(p.Inventory) != 1 || p.Inventory[0].ItemID != uint16(id) || p.Inventory[0].NumOfItem != 1 || p.Inventory[0].AvailPeriod != ^uint32(0) {
					t.Fatalf("inventory=%+v", p.Inventory)
				}
			}
		})
	}
}
