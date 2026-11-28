package activities

import (
	"encoding/json"
	"testing"
	"time"
)

func TestHalloween2026ConfirmedRules(t *testing.T) {
	c := DefaultConfigs()[0]
	if c.StartsAt.Format(time.RFC3339) != "2026-10-30T00:00:00+08:00" || c.EarnEndsAt.Sub(c.StartsAt) != 21*24*time.Hour || c.ClaimEndsAt.Sub(c.EarnEndsAt) != 3*24*time.Hour || c.Login.Quantity != 3 {
		t.Fatal(c)
	}
	if c.Convert.StartsAt.Format(time.RFC3339) != "2026-11-22T00:00:00+08:00" || c.Convert.EndsAt != c.ClaimEndsAt || c.CleanupAt != c.ClaimEndsAt {
		t.Fatal("cashout/cleanup")
	}
	want := map[uint16]uint32{32001: 30, 32003: 100, 32004: 120, 28081: 40, 28082: 60, 28083: 80}
	if len(c.Offers) != len(want) {
		t.Fatal(c.Offers)
	}
	for _, o := range c.Offers {
		if len(o.Reward.Items) != 1 || o.Reward.Items[0].Quantity != 1 || want[o.Reward.Items[0].ItemID] != o.Costs[0].Quantity {
			t.Fatal(o)
		}
	}
	for _, r := range c.Adventure.Routes {
		candy, box, ok := r.Amounts()
		if !ok {
			t.Fatal(r)
		}
		wantCandy := r.RouteID == 1 || r.RouteID == 3 || r.RouteID == 12
		wantBox := r.RouteID == 4 || r.RouteID == 13
		if r.Enabled != (wantCandy || wantBox) || (r.Enabled && candy.ChanceBPS > 0) != wantCandy || (r.Enabled && box.ChanceBPS > 0) != wantBox {
			t.Fatal(r)
		}
	}
	d, _ := c.Drop(SourceBoss5)
	if d.MinElapsedSeconds != 30 {
		t.Fatal(d)
	}
	for _, tc := range []struct {
		ms uint32
		ok bool
	}{{0, false}, {29999, false}, {30000, false}, {30001, true}, {60000, true}} {
		if d.AllowsElapsedMilliseconds(tc.ms) != tc.ok {
			t.Fatal(tc)
		}
	}
	a, _ := c.AdventureDrop(1, SourceAdventureCandy)
	if a.MinElapsedSeconds != 0 {
		t.Fatal("adventure inherited BOSS timer")
	}
	if len(c.BossSources("first_mate")) != 1 || len(c.BossSources("hook")) != 1 || len(c.BossSources("rooney")) != 1 {
		t.Fatal("all five/ten-HP bosses must participate")
	}
	d.MinElapsedSeconds = 901
	c.DropSources[1] = d
	if c.Validate() == nil {
		t.Fatal("unbounded timer")
	}
}
func TestHalloweenUpdateFillsSparseRouteAndBossConfig(t *testing.T) {
	c := DefaultConfigs()[0]
	c.Adventure.Routes = c.Adventure.Routes[:1]
	c.DropSources[2].ChanceBPS = 0
	c.BossDrops = &BossDropConfig{Bosses: []BossDropRule{{BossID: "ghost_griffin", Enabled: true, MinRealPlayers: 2, Drops: []BossDropItem{{ID: "custom", Enabled: true, QuotaSource: SourceBossHigh, ItemID: GiftBoxID, ChanceBPS: 4321, Quantity: 4}}}}}
	updated := ApplyHalloween2026Rules(c)
	if len(updated.Adventure.Routes) != 13 {
		t.Fatal("missing route definitions")
	}
	for _, id := range []uint32{1, 3, 12} {
		d, ok := updated.AdventureDrop(id, SourceAdventureCandy)
		if !ok || d.ChanceBPS == 0 {
			t.Fatal(id, d)
		}
	}
	for _, id := range []uint32{4, 13} {
		d, ok := updated.AdventureDrop(id, SourceAdventureBox)
		if !ok || d.ChanceBPS == 0 {
			t.Fatal(id, d)
		}
	}
	sources := updated.BossSources("first_mate")
	if len(sources) != 1 {
		t.Fatal(sources)
	}
	d, ok := updated.Drop(sources[0])
	if !ok || d.ChanceBPS != 6000 || d.Quantity != 2 {
		t.Fatal("new boss must use shared-pool migration defaults", d)
	}
}
func TestHalloweenUpdatePreservesGMAmountsAndInput(t *testing.T) {
	c := DefaultConfigs()[0]
	c.Adventure = DefaultAdventureRule()
	c.DropSources[2].DailyLimit = 13
	c.DropSources[2].ChanceBPS = 1234
	c.Adventure.Routes[12].GiftBox.Quantity = 7
	c.BossDrops = &BossDropConfig{Bosses: []BossDropRule{{BossID: "sailor", MinRealPlayers: 2, Enabled: true, Drops: []BossDropItem{{ID: "custom", Enabled: true, ItemID: CandyID, ChanceBPS: 2345, Quantity: 4, QuotaSource: SourceBoss5}}}}}
	before, _ := json.Marshal(c)
	out := ApplyHalloween2026Rules(c)
	after, _ := json.Marshal(c)
	if string(before) != string(after) {
		t.Fatal("input/history mutated")
	}
	if out.DropSources[2].DailyLimit != 13 || out.DropSources[2].ChanceBPS != 1234 || out.Adventure.Routes[12].GiftBox.Quantity != 7 {
		t.Fatal("GM amounts overwritten")
	}
	d, ok := out.Drop(BossDropSource("sailor", "custom"))
	if !ok || d.MinElapsedSeconds != 30 || d.ChanceBPS != 2345 || d.Quantity != 4 {
		t.Fatal(d)
	}
	if len(out.BossSources("first_mate")) != 1 {
		t.Fatal("missing first mate")
	}
	if err := out.Validate(); err != nil {
		t.Fatal(err)
	}
	lucky := DefaultConfigs()[1]
	b, _ := json.Marshal(lucky)
	a, _ := json.Marshal(ApplyHalloween2026Rules(lucky))
	if string(a) != string(b) {
		t.Fatal("lottery changed")
	}
}
