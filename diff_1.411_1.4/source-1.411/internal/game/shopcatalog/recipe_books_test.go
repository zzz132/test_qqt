package shopcatalog

import (
	"encoding/json"
	"os"
	"testing"

	"qqtang/internal/game/itemcatalog"
)

func TestRecipeBookOffersMatchImplementedRecipes(t *testing.T) {
	data, err := os.ReadFile("../../../data/qqt_combine_recipes.json")
	if err != nil {
		t.Fatal(err)
	}
	var source struct {
		Recipes []struct {
			BookID uint32 `json:"book_item_id"`
			Name string `json:"name"`
		} `json:"recipes"`
	}
	if err := json.Unmarshal(data, &source); err != nil {
		t.Fatal(err)
	}
	if len(source.Recipes) != len(recipeBookItems) {
		t.Fatalf("recipe/catalog book counts differ: %d/%d", len(source.Recipes), len(recipeBookItems))
	}
	items := make([]itemcatalog.RegistryEntry, 0, len(source.Recipes))
	for _, recipe := range source.Recipes {
		if !recipeBookItems[recipe.BookID] {
			t.Fatalf("implemented book %d is missing", recipe.BookID)
		}
		items = append(items, itemcatalog.RegistryEntry{ItemID: recipe.BookID, Category: "item", ResourceID: recipe.BookID, Name: recipe.Name + "合成书"})
	}
	catalog, err := NewCatalog(850, items, nil, DefaultCommodityLimit)
	if err != nil {
		t.Fatal(err)
	}
	if len(catalog.Products()) != len(source.Recipes) {
		t.Fatalf("published %d books, want %d", len(catalog.Products()), len(source.Recipes))
	}
	for _, recipe := range source.Recipes {
		product, found := catalog.Lookup(recipe.BookID)
		if !found || uint32(product.ItemID) != recipe.BookID || product.Quantity != 1 || product.SugarPrice != 1000 || product.AvailablePeriod != 0 || product.Type != 0x0203 {
			t.Fatalf("invalid book offer %d: %+v", recipe.BookID, product)
		}
	}
	// Icons also exist for retired IDs; only implemented recipes are sold.
	for _, id := range []uint32{24002, 24004, 24005, 24029, 24041, 24046} {
		if storefrontPolicyFor(id, id, "item", "retired book").Available {
			t.Fatalf("unimplemented book %d was published", id)
		}
	}
	if storefrontPolicyFor(24003, 124003, "item", "unreviewed bundle").Available {
		t.Fatal("unreviewed book bundle was published")
	}
}
