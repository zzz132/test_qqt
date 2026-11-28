package activitycontent

import (
	"strings"
	"testing"
)

func TestVIPBundleOnlyAcceptsUnstartedCards(t *testing.T) {
	for _, id := range []uint16{121, 30121, 30122} {
		c := Catalog{Schema: SchemaVersion, Bundles: []Bundle{{ID: "vip-gift", Name: "VIP礼包", Items: []BundleItem{{ItemID: id, Quantity: 1}}}}}
		err := c.Validate(func(uint16) bool { return true })
		if id == 121 {
			if err == nil || !strings.Contains(err.Error(), "30121") {
				t.Fatalf("active VIP accepted: %v", err)
			}
		} else if err != nil {
			t.Fatalf("stock %d rejected: %v", id, err)
		}
	}
}
