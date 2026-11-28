package authoreditems

import "testing"

func TestTigerArmorPoolsMatchReviewedCatalog(t *testing.T) {
	items := map[uint32]Item{}
	for _, item := range List() {
		items[item.ID] = item
	}
	seen := map[uint32]bool{}
	for _, inner := range []bool{false, true} {
		categories := map[string]bool{}
		for _, id := range TigerArmorPool(inner) {
			item, ok := items[id]
			if !ok || !IsTigerArmor(id) || seen[id] || item.Storefront {
				t.Fatalf("invalid tiger identity %d", id)
			}
			seen[id] = true
			categories[item.Category] = true
		}
		for _, category := range []string{"cap", "cladorn", "fpack", "npack", "bomb", "bg"} {
			if !categories[category] {
				t.Fatalf("missing %s", category)
			}
		}
	}
	if IsTigerArmor(32989) || IsTigerArmor(33000) || IsTigerArmor(34002) {
		t.Fatal("tiger whitelist widened")
	}
}
