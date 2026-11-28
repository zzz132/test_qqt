package shopcatalog

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"qqtang/internal/game/itemcatalog"
)

func TestCosmeticEquipmentRemainsAvailableAtReviewedPrices(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "itemeffect", "cosmetic_equipment.json"))
	if err != nil {
		t.Fatal(err)
	}
	var reviewed []struct {
		ID          uint32 `json:"item_id"`
		Category    string `json:"category"`
		ResourceID  uint32 `json:"resource_id"`
		Name        string `json:"name"`
		Description string `json:"description"`
	}
	if err := json.Unmarshal(data, &reviewed); err != nil {
		t.Fatal(err)
	}
	var items []itemcatalog.RegistryEntry
	var commodities []itemcatalog.CommodityEntry
	for _, item := range reviewed {
		items = append(items, itemcatalog.RegistryEntry{ItemID: item.ID, Category: item.Category, ResourceID: item.ResourceID, Name: item.Name, Description: item.Description})
		commodities = append(commodities, itemcatalog.CommodityEntry{CommodityID: item.ID, Category: item.Category, ResourceID: item.ResourceID, Name: item.Name, Description: item.Description})
	}
	catalog, err := NewCatalog(848, items, commodities, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(reviewed) != 143 || len(catalog.Products()) != len(reviewed) {
		t.Fatalf("cosmetic equipment was removed from the shop: %d products", len(catalog.Products()))
	}
	for _, item := range reviewed {
		product, found := catalog.Lookup(item.ID)
		price, period := uint32(10000), CosmeticPurchasePeriodSeconds
		if item.Category == "card" {
			price = explicitCommodityOffers[item.ID].SugarPrice * BonusItemPriceMultiplier
			period = 0
		}
		if !found || product.SugarPrice != price || product.AvailablePeriod != period || product.Description != item.Description {
			t.Fatalf("cosmetic item %d changed its offer: %+v, found=%t", item.ID, product, found)
		}
	}
}
