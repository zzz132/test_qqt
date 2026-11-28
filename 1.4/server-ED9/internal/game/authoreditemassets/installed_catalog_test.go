package authoreditemassets

import (
	"os"
	"testing"

	"qqtang/internal/game/authoreditems"
	"qqtang/internal/game/equipment"
	"qqtang/internal/game/itemcatalog"
	"qqtang/internal/game/shopcatalog"
)

func TestAuthoredInstalledCatalog(t *testing.T) {
	root := os.Getenv("QQT_AUTHORED_CLIENT_ROOT")
	if root == "" {
		t.Skip("set QQT_AUTHORED_CLIENT_ROOT to a staged client for catalog integration")
	}
	_, registry, err := itemcatalog.LoadItemRegistry(root)
	if err != nil {
		t.Fatal(err)
	}
	version, commodities, err := itemcatalog.LoadCommodityRegistry(root)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := itemcatalog.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	equipped, err := equipment.NewCatalog(entries)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range authoreditems.List() {
		found := false
		for _, row := range registry {
			if row.ItemID != item.ID {
				continue
			}
			if found || row.Category != item.Category || row.ResourceID != item.ResourceID || row.Name != item.Name || row.Description != item.Description {
				t.Fatalf("installed registry mismatch: %+v", row)
			}
			found = true
		}
		if !found {
			t.Fatalf("installed registry missing item %d", item.ID)
		}
		_, ok := equipped.Lookup(uint16(item.ID))
		if ok != (item.Category != "platform") {
			t.Fatalf("installed item %d equipment classification", item.ID)
		}
		for _, row := range commodities {
			if row.CommodityID == item.ID || (row.Category == item.Category && row.ResourceID == item.ResourceID) {
				if !item.Storefront || row.CommodityID != item.ID || row.Category != item.Category || row.ResourceID != item.ResourceID || row.Name != item.Name || row.Description != item.Description {
					t.Fatalf("unexpected authored commodity registered: %+v", row)
				}
			}
		}
	}
	shop, err := shopcatalog.NewCatalog(version, registry, commodities, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range authoreditems.List() {
		if !item.Storefront {
			continue
		}
		product, ok := shop.Lookup(item.ID)
		if !ok || product.ItemID != uint16(item.ID) || product.Category != item.Category ||
			product.AvailablePeriod != shopcatalog.CosmeticPurchasePeriodSeconds ||
			product.SugarPrice != shopcatalog.LocalSugarPrice || product.Quantity != 1 {
			t.Fatalf("authored item %d is missing its ordinary offer: %+v", item.ID, product)
		}
	}
	for _, product := range shop.Products() {
		if authoreditems.GMOnly(uint32(product.ItemID)) {
			t.Fatalf("installed GM-only item appears in shop: %+v", product)
		}
	}
}
