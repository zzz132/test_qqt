package game

import (
	"fmt"
	"reflect"
	"testing"
)

func TestInventoryPagesPreserveOwnershipAndNativeBound(t *testing.T) {
	for _, count := range []int{499, 500, 501, 799, 800, 999, 1000} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			profile := DefaultPlayerProfile()
			for i := range count {
				profile.Inventory = append(profile.Inventory, NewPermanentItemInfo(uint16(1000+i), uint32(i+1)))
			}
			profile.Inventory[count-1].ItemStatus = ItemStatusActive
			profile.Inventory[count-1].ItemRoleID = profile.GameInfo.RoleID
			before := append([]ItemInfo(nil), profile.Inventory...)
			if err := profile.Validate(); err != nil {
				t.Fatal(err)
			}
			seen := map[uint16]ItemInfo{}
			for n := 0; n < profile.ClientInventoryPage(0).Pages; n++ {
				page := profile.ClientInventoryPage(n)
				if len(page.Items) > MaxItemInfoCount || page.Total != count || page.Index != n {
					t.Fatalf("invalid page: %+v", page)
				}
				present := map[uint16]bool{}
				for _, item := range page.Items {
					if present[item.ItemID] {
						t.Fatalf("duplicate page item %d", item.ItemID)
					}
					present[item.ItemID] = true
					seen[item.ItemID] = item
				}
				if !present[profile.Inventory[count-1].ItemID] {
					t.Fatal("current equipped item disappeared on a page")
				}
			}
			if len(seen) != count || !reflect.DeepEqual(profile.Inventory, before) || len(profile.ToLocalLoginConfig().Items) != count {
				t.Fatal("paging dropped or changed durable ownership")
			}
			for _, item := range before {
				if seen[item.ItemID] != item {
					t.Fatalf("item metadata changed: %d", item.ItemID)
				}
			}
			payload, err := BuildLocalLoginPayload(1, profile.ToClientLoginConfig())
			if err != nil {
				t.Fatal(err)
			}
			decoded, err := ParseLoginResponseNetwork(payload)
			if err != nil || len(decoded.Items) != min(count, MaxItemInfoCount) {
				t.Fatalf("retail login bounds: items=%d err=%v", len(decoded.Items), err)
			}
		})
	}
}

func TestInventoryPagesValidateHiddenRowsAnd1001stKind(t *testing.T) {
	profile := DefaultPlayerProfile()
	for i := range MaxInventoryKindCount {
		profile.Inventory = append(profile.Inventory, NewPermanentItemInfo(uint16(1000+i), 1))
	}
	for _, invalid := range []ItemInfo{{ItemID: 2500, AvailPeriod: LocalPermanentAvailablePeriod}, NewPermanentItemInfo(1000, 1), NewPermanentItemInfo(0, 1)} {
		p := profile
		p.Inventory = append([]ItemInfo(nil), profile.Inventory...)
		p.Inventory[999] = invalid
		if p.Validate() == nil {
			t.Fatalf("invalid hidden inventory was accepted: %+v", invalid)
		}
	}
	if err := profile.SetPermanentInventoryItem(4000, 1); err == nil || len(profile.Inventory) != 1000 {
		t.Fatal("1001st kind was appended")
	}
	if err := profile.SetPermanentInventoryItem(1000, 2); err != nil {
		t.Fatal("full inventory rejected existing stack")
	}
	profile.Inventory = append(profile.Inventory, NewPermanentItemInfo(4000, 1))
	if profile.Validate() == nil {
		t.Fatal("oversized profile was accepted")
	}
}
