package moneyreward

import (
	"encoding/json"
	"testing"
	"time"
)

func TestDirectMoneyConfigMigrationBoundsAndClone(t *testing.T) {
	legacy := Config{Routes: map[uint32]uint32{12: 750}, GroundRoutes: map[uint32]uint32{12: 1}}
	c := legacy.WithAdventureCoinDefaults()
	if p := c.Adventure(12); p.Ground || p.N != 4 || p.DirectAmount() != 0 {
		t.Fatal("historical configuration used instead of initial defaults", p)
	}
	if c.Routes[12] != 750 || c.GroundRoutes[12] != 1 || legacy.AdventureCoinRoutes != nil {
		t.Fatal("historical settings changed")
	}
	if c.Adventure(0) != (Adventure{}) || c.Adventure(14) != (Adventure{}) {
		t.Fatal("unknown route")
	}
	copy := c.Clone()
	copy.AdventureCoinRoutes[12] = 9
	if c.AdventureCoinRoutes[12] != 4 || copy.Validate() == nil {
		t.Fatal("config alias or unbounded N")
	}
	delete(copy.AdventureCoinRoutes, 12)
	if copy.Validate() == nil {
		t.Fatal("partial config accepted")
	}
	c.AdventureCoinRoutes[12] = 0
	raw, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	var decoded Config
	if err = json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	if p := decoded.WithAdventureCoinDefaults().Adventure(12); p.Ground || p.N != 0 || p.DirectAmount() != 0 {
		t.Fatal("explicit zero remigrated", p)
	}
}

func TestMoneyDefaultsAndBeijingBoundary(t *testing.T) {
	c := Default()
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[uint32]uint32{1: 6, 2: 6, 3: 6, 4: 8, 5: 8, 6: 6, 7: 6, 8: 6, 9: 6, 10: 6, 11: 6, 12: 4, 13: 8} {
		if p := c.Adventure(id); p.Ground || p.N != want || p.DailyLimit != 50000 || p.RoundLimit != 5000 {
			t.Fatal(id, p)
		}
	}
	if Day(time.Date(2026, 10, 27, 15, 59, 59, 0, time.UTC)) != "2026-10-27" || Day(time.Date(2026, 10, 27, 16, 0, 0, 0, time.UTC)) != "2026-10-28" {
		t.Fatal("Beijing day")
	}
}
