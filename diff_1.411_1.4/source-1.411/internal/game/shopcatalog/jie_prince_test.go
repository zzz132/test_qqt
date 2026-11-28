package shopcatalog

import (
	"fmt"
	"golang.org/x/text/encoding/simplifiedchinese"
	"qqtang/internal/game/itemcatalog"
	"strings"
	"testing"
)

func TestGoldenArmorTicketsPublishOnePieceSugarOffers(t *testing.T) {
	items := []itemcatalog.RegistryEntry{
		{ItemID: 990, Category: "platform", ResourceID: 90, Name: "黄金甲入场券"},
		{ItemID: 991, Category: "platform", ResourceID: 91, Name: "将军令"},
	}
	var offers []itemcatalog.CommodityEntry
	for _, i := range items {
		offers = append(offers, itemcatalog.CommodityEntry{CommodityID: i.ItemID, Category: i.Category, ResourceID: i.ResourceID, Name: i.Name})
	}
	catalog, err := NewCatalog(848, items, offers, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(catalog.Products()) != 2 {
		t.Fatalf("offers=%+v", catalog.Products())
	}
	for _, i := range items {
		p, ok := catalog.Lookup(i.ItemID)
		if !ok || p.ItemID != uint16(i.ItemID) || p.Category != "platform" || p.Quantity != 1 || p.SugarPrice != 1000 || p.AvailablePeriod != 0 || StorefrontDelisted(i.ItemID, i.ItemID) {
			t.Fatalf("ticket=%+v found=%t", p, ok)
		}
	}
	raw, _, err := BuildCommodityINI(848, items, offers)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := simplifiedchinese.GBK.NewDecoder().Bytes(raw)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []int{990, 991} {
		if !strings.Contains(string(decoded), fmt.Sprintf("COMMODITYID = %d", id)) {
			t.Fatalf("missing client offer %d", id)
		}
	}
	for _, id := range []uint32{32810, 32811} {
		if !StorefrontDelisted(id, id) {
			t.Fatalf("unrelated retired background reopened: %d", id)
		}
	}
}
