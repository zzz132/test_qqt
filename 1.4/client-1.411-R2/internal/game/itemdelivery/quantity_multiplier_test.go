package itemdelivery

import "testing"

func TestEnlargedQuotaKeepsBossRulesAndFitsDeliveryCapacity(t *testing.T) {
	m := Map{ID: 104, Family: "field", NativeRule: 1, HiddenCapacity: 80, BossAvailable: true,
		BaseQuota: []Count{{1, 8}, {2, 8}, {3, 8}, {4, 1}, {24, 1}, {81, 1}}}
	options := Options{ItemSeed: 3, Participants: 4, BossActive: true}
	old, err := Build(m, options)
	if err != nil {
		t.Fatal(err)
	}
	m.QuantityMultiplier = 2
	p, err := Build(m, options)
	if err != nil {
		t.Fatal(err)
	}
	for scene, count := range countMap(old.Quota) {
		want := 2 * count
		if scene >= 101 && scene <= 115 || scene >= 6 && scene <= 8 {
			want = count
		}
		if countMap(p.Quota)[scene] != want {
			t.Fatalf("scene %d did not double: %v -> %v", scene, old.Quota, p.Quota)
		}
	}
	// A 4x original basic pool must not exceed wall + 64 delayed slots.
	m.HiddenCapacity = 42
	m.BaseQuota = []Count{{1, 8}, {2, 8}, {3, 8}, {4, 8}, {81, 8}}
	p, err = Build(m, options)
	if err != nil || sumCounts(p.Quota) != 106 || len(p.Pending) != 64 || p.Validate() != nil {
		t.Fatalf("capacity-limited enlarged Boss quota: %+v / %v", p, err)
	}
	// Unrelated maps retain the original strict overflow rejection.
	m.QuantityMultiplier = 0
	m.BaseQuota = []Count{{1, 100}}
	if _, err := Build(m, options); err == nil {
		t.Fatal("default quota silently clipped")
	}
}
