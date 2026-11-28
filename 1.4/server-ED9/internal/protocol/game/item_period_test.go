package game

import (
	"testing"
	"time"
)

func TestClientItemPeriodPreservesExpiryAndDisplaysDays(t *testing.T) {
	const bought = uint32(1_800_000_000)
	for _, seconds := range []uint32{180 * ItemPeriodSecondsPerDay, 30 * ItemPeriodSecondsPerDay, 60, 3600, 180*ItemPeriodSecondsPerDay + 1234} {
		item := ItemInfo{ItemID: 2067, NumOfItem: 1, BuyTime: bought, AvailPeriod: seconds, ItemStatus: 1, ItemRoleID: 3}
		client := item.ToClientItemInfo()
		if int64(client.BuyTime)+int64(client.AvailPeriod)*86400 != int64(bought)+int64(seconds) {
			t.Fatalf("expiry shifted: durable=%+v client=%+v", item, client)
		}
		for _, elapsed := range []uint32{0, seconds / 2, seconds - 1, seconds} {
			// This is QQTSection's native day calculation, proved separately on
			// its original x86 instructions by test-native-item-period.py.
			left := int64(client.AvailPeriod) - (int64(bought)+int64(elapsed)-int64(client.BuyTime))/86400
			want := (int64(seconds-elapsed) + 86399) / 86400
			if left != want {
				t.Fatalf("seconds=%d elapsed=%d native days=%d want=%d", seconds, elapsed, left, want)
			}
			if item.ExpiredAt(time.Unix(int64(bought)+int64(elapsed), 0)) != (elapsed == seconds) {
				t.Fatal("server exact-second expiry changed")
			}
		}
		if item.BuyTime != bought || item.AvailPeriod != seconds || client.ItemRoleID != 3 || client.ItemStatus != 1 {
			t.Fatal("projection modified the durable term or equipment state")
		}
	}
	permanent := NewPermanentItemInfo(9026, 1)
	if permanent.ToClientItemInfo() != permanent {
		t.Fatal("permanent marriage ring changed")
	}
	untimed := ItemInfo{ItemID: 81, NumOfItem: 1, AvailPeriod: 30}
	if untimed.ToClientItemInfo().AvailPeriod != LocalPermanentAvailablePeriod {
		t.Fatal("legacy untimed ownership became a rental")
	}
	if (ItemInfo{ItemID: 81, NumOfItem: 1, BuyTime: 1, AvailPeriod: 1}).ToClientItemInfo().Active() {
		t.Fatal("epoch expiry underflowed into an active item")
	}
}

func TestLoginAndInventoryRefreshPublishSameRentalDays(t *testing.T) {
	profile := DefaultPlayerProfile()
	item := ItemInfo{ItemID: 2067, NumOfItem: 1, BuyTime: 1_800_000_000, AvailPeriod: 180 * ItemPeriodSecondsPerDay}
	profile.Inventory = []ItemInfo{item}
	login, err := NewLocalLoginResponse(1000001, profile.ToClientLoginConfig()).MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := ParseLoginResponseNetwork(login)
	if err != nil {
		t.Fatal(err)
	}
	want := item.ToClientItemInfo()
	if len(parsed.Items) != 1 || parsed.Items[0] != want || want.AvailPeriod != 180 {
		t.Fatalf("login rental=%+v", parsed.Items)
	}
	refresh, err := (PlayerItemAddNotification{UIN: 1000001, SourceUIN: 1000001, Items: []ItemInfo{item}}).MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	notification, err := ParsePlayerItemAddNotification(refresh)
	if err != nil {
		t.Fatal(err)
	}
	if notification.Items[0] != want || profile.Inventory[0].AvailPeriod != 15552000 {
		t.Fatalf("inventory refresh differs from login or mutated persistence: %+v", notification.Items)
	}
}
