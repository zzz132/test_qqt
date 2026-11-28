package shopcatalog

import (
	"fmt"
	"strings"
	"testing"

	"qqtang/internal/game/activities"
	"qqtang/internal/game/authoreditems"
	"qqtang/internal/game/itemcatalog"
	"qqtang/internal/game/itemeffect"
)

func TestAuthoredItemsStorefrontPolicy(t *testing.T) {
	var items []itemcatalog.RegistryEntry
	var commodities []itemcatalog.CommodityEntry
	var importedEquipment []itemcatalog.Entry
	for _, item := range authoreditems.List() {
		items = append(items, itemcatalog.RegistryEntry{ItemID: item.ID, Category: item.Category, ResourceID: item.ResourceID, Name: item.Name, Description: item.Description})
		if item.ReferenceText {
			importedEquipment = append(importedEquipment, itemcatalog.Entry{ID: item.ID, RegistryCategory: item.Category, Name: item.Name, Description: item.Description})
		}
		if item.Storefront {
			commodities = append(commodities, itemcatalog.CommodityEntry{CommodityID: item.ID, Category: item.Category, ResourceID: item.ResourceID, Name: item.Name})
			continue
		}
		// Even an accidentally injected commodity or differently numbered offer
		// pointing to this resource must remain unavailable for purchase.
		for _, id := range []uint32{item.ID, item.ID + 100000} {
			commodities = append(commodities, itemcatalog.CommodityEntry{CommodityID: id, Category: item.Category, ResourceID: item.ResourceID, Name: item.Name})
		}
	}
	if len(importedEquipment) != 1082 {
		t.Fatalf("got %d historical descriptions, want 1082", len(importedEquipment))
	}
	if effects := itemeffect.Discover(importedEquipment); len(effects) != 0 {
		t.Fatalf("historical storefront text changed equipment effects: %+v", effects)
	}
	rows, err := buildRows(items, commodities, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 0 {
		t.Fatalf("retired authored merchandise includes %d storefront rows, first: %+v", len(rows), rows[0])
	}
}

func TestLuckyMonthlyBubblesAreDelistedFromStorefront(t *testing.T) {
	legacy := activities.ReleaseNoHalloween && !activities.ReleaseActivity14
	// The three original bubbles follow the release gate. The two imported
	// SuperBomb bubbles remain off sale in every profile.
	for _, id := range []uint32{32014, 4034, 1487, 32102, 1365} {
		want := legacy && id != 32014 && id != 32102
		if policy := storefrontPolicyFor(id, id, "bomb", "legacy[180天"); policy.Available != want {
			t.Fatalf("lucky monthly bubble %d availability must follow the release profile: %+v", id, policy)
		}
		// buildRows resolves the canonical item before applying the policy;
		// a duration bundle's commodity ID need not equal its item ID.
		if policy := storefrontPolicyFor(id, id+100000, "bomb", "renumbered"); policy.Available != want {
			t.Fatalf("renumbered commodity for %d ignored its canonical item: %+v", id, policy)
		}
	}
	for _, id := range []uint32{32010, 32011, 32012, 28084, 28086, 32990, 34001, 1366} {
		if LuckyMonthlyBubbleDelisted(id, id) {
			t.Fatalf("monthly delisting must not include unrelated appearance %d", id)
		}
	}
}

func TestBlastWavesAreDelistedEvenWithLegacyOffers(t *testing.T) {
	var items []itemcatalog.RegistryEntry
	var offers []itemcatalog.CommodityEntry
	for _, item := range authoreditems.List() {
		if !authoreditems.IsBlastWave(item.ID) {
			continue
		}
		items = append(items, itemcatalog.RegistryEntry{ItemID: item.ID, Category: item.Category, ResourceID: item.ResourceID, Name: item.Name, Description: item.Description})
		offers = append(offers, itemcatalog.CommodityEntry{CommodityID: item.ID, Category: item.Category, ResourceID: item.ResourceID, Name: item.Name})
	}
	catalog, err := NewCatalog(848, items, offers, 0)
	if err != nil {
		t.Fatal(err)
	}
	data, _, err := BuildCommodityINI(848, items, offers)
	if err != nil {
		t.Fatal(err)
	}
	raw := decodeCommodityINI(t, data)
	for _, id := range []uint32{34008, 34009} {
		if product, ok := catalog.Lookup(id); ok {
			t.Fatalf("delisted blast wave %d remains purchasable: %+v", id, product)
		}
		if !authoreditems.GMOnly(id) || strings.Contains(raw, fmt.Sprintf("COMMODITYID = %d\r", id)) {
			t.Fatalf("blast wave %d is not restricted to event distribution", id)
		}
	}
}
