package shopcatalog

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/transform"
	"qqtang/internal/game/itemcatalog"
)

func TestReviewedTomeRingSkillAndPotionOffersMatchPublishedRows(t *testing.T) {
	root := filepath.Join("..", "..", "..", "deployment", "9yue15", "runtime", "client-patched")
	version, items, err := itemcatalog.LoadItemRegistry(root)
	if err != nil {
		t.Fatal(err)
	}
	_, commodities, err := itemcatalog.LoadCommodityRegistry(root)
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := NewCatalog(version, items, commodities, 0)
	if err != nil {
		t.Fatal(err)
	}
	encoded, _, err := BuildCommodityINIWithLimit(version, items, commodities, 0)
	if err != nil {
		t.Fatal(err)
	}
	decoded, _, err := transform.String(simplifiedchinese.GBK.NewDecoder(), string(encoded))
	if err != nil {
		t.Fatal(err)
	}
	want := map[uint32]uint32{
		// Latest explicit tome prices; rings and skills retain their reviewed
		// reduction. The shared multiplier still applies once to each base.
		4052: 6000, 4055: 10000, 4058: 15000,
		9021: 80000, 9022: 130000, 9023: 180000, 9024: 240000, 9025: 320000, 9026: 520000,
		473: 1000, 20044: 10000, 121: 10000, 100121: 50000,
	}
	for id := uint32(27001); id <= 27080; id++ {
		want[id] = 5000
	}
	for id, price := range want {
		product, found := catalog.Lookup(id)
		quantity := uint32(1)
		if id == 20044 {
			quantity = 500
			if product.Name != "小体力药水[500瓶" {
				t.Fatalf("small potion bundle name=%q", product.Name)
			}
		}
		grantID := id
		if id == 121 {
			grantID = VIPOneDayStockItemID
		} else if id == 100121 {
			grantID = VIPSevenDayStockItemID
		}
		if !found || product.SugarPrice != price || product.Quantity != quantity {
			t.Fatalf("offer %d = %+v found=%v want price=%d quantity=%d", id, product, found, price, quantity)
		}
		matches := 0
		for _, section := range strings.Split(decoded, "[COMMODITY.")[1:] {
			if !strings.Contains(section, fmt.Sprintf("\rCOMMODITYID = %d\r", id)) {
				continue
			}
			matches++
			for key, value := range map[string]uint32{"QQTANGPRICE": price, "ITEM.1.ID": grantID, "ITEM.1.NUM": quantity} {
				if !strings.Contains(section, fmt.Sprintf("\r%s = %d\r", key, value)) {
					t.Errorf("offer %d INI differs at %s", id, key)
				}
			}
		}
		if matches != 1 {
			t.Errorf("offer %d published %d times", id, matches)
		}
	}
	feather, _ := catalog.Lookup(473)
	if feather.Name != "精灵之羽" || feather.AvailablePeriod != 0 {
		t.Fatalf("feather display/grant = %+v", feather)
	}
}
