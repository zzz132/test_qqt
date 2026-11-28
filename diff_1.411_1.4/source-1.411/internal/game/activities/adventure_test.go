package activities

import (
	"encoding/json"
	"testing"
)

func legacyAdventureRoute() AdventureRouteRule {
	r := AdventureRouteRule{RouteID: 1, Enabled: true}
	// Deliberately reversed: the old difficulty 0 row is not array index 0.
	for i := 9; i >= 0; i-- {
		r.Levels = append(r.Levels, AdventureLevel{Difficulty: uint32(i), Candy: AdventureDropAmount{ChanceBPS: uint32(1700 + i), Quantity: uint32(2 + i)}, GiftBox: AdventureDropAmount{ChanceBPS: uint32(4300 + i), Quantity: uint32(3 + i)}})
	}
	return r
}

func TestActivityAdventureTemplateAndValidation(t *testing.T) {
	cfg := DefaultConfigs()[0]
	cfg.Adventure = DefaultAdventureRule() // Generic template covers all routes.
	if len(cfg.Adventure.Routes) != 13 {
		t.Fatal("missing formal routes")
	}
	for _, r := range cfg.Adventure.Routes {
		if len(r.Levels) != 0 || r.Candy == nil || r.GiftBox == nil {
			t.Fatal("template retains difficulty matrix")
		}
		for _, source := range []string{SourceAdventureCandy, SourceAdventureBox} {
			d, ok := cfg.AdventureDrop(r.RouteID, source)
			if !ok || d.Quantity < 2 || d.Quantity > 13 {
				t.Fatal(r, d)
			}
			cap := uint32(4000)
			if source == SourceAdventureBox {
				cap = 6000
			}
			if d.ChanceBPS > cap {
				t.Fatal("initial probability ceiling")
			}
		}
	}
	for _, mutate := range []func(*Config){
		func(c *Config) { c.Adventure.Routes[0].RouteID = 999 },
		func(c *Config) { c.Adventure.Routes[0].Candy = nil },
		func(c *Config) { c.Adventure.Routes[0].Candy.Quantity = 33 },
		func(c *Config) { c.Adventure.Routes[0].GiftBox.ChanceBPS = 10001 },
		func(c *Config) { c.Adventure.Routes = append(c.Adventure.Routes, c.Adventure.Routes[0]) },
		func(c *Config) { c.Adventure.Routes[0].Levels = legacyAdventureRoute().Levels },
	} {
		c := DefaultConfigs()[0]
		mutate(&c)
		if c.Validate() == nil {
			t.Fatal("invalid route accepted")
		}
	}
	cfg.Adventure.Routes[0].Enabled = false
	if _, ok := cfg.AdventureDrop(1, SourceAdventureCandy); ok {
		t.Fatal("disabled route emits")
	}
	cfg.Adventure.Enabled = false
	if _, ok := cfg.Drop(SourceAdventureBox); ok {
		t.Fatal("disabled adventure permits pickup")
	}
	if !DefaultAdventureRule().Enabled {
		t.Fatal("shared template pointer")
	}
}

func TestAdventureLegacyRouteUsesOnlyZeroWithoutChangingSnapshot(t *testing.T) {
	cfg := DefaultConfigs()[0]
	cfg.Adventure.Routes = []AdventureRouteRule{legacyAdventureRoute()}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	before, _ := json.Marshal(cfg)
	for _, test := range []struct {
		source           string
		chance, quantity uint32
	}{{SourceAdventureCandy, 1700, 2}, {SourceAdventureBox, 4300, 3}} {
		for _, c := range []Config{cfg, cfg.WithRouteAdventure()} {
			d, ok := c.AdventureDrop(1, test.source)
			if !ok || d.ChanceBPS != test.chance || d.Quantity != test.quantity {
				t.Fatal(d)
			}
		}
	}
	converted := cfg.WithRouteAdventure()
	if err := converted.Validate(); err != nil {
		t.Fatal(err)
	}
	if len(converted.Adventure.Routes[0].Levels) != 0 {
		t.Fatal("not converted")
	}
	converted.Adventure.Routes[0].Candy.Quantity = 8
	after, _ := json.Marshal(cfg)
	if string(before) != string(after) {
		t.Fatal("history mutated")
	}
	for _, mutate := range []func(*AdventureRouteRule){
		func(r *AdventureRouteRule) { r.Levels = r.Levels[:9] },
		func(r *AdventureRouteRule) { r.Levels[0].Difficulty = 0 },
		func(r *AdventureRouteRule) { r.Levels[0].Difficulty = 10 },
	} {
		c := DefaultConfigs()[0]
		r := legacyAdventureRoute()
		mutate(&r)
		c.Adventure.Routes = []AdventureRouteRule{r}
		if c.Validate() == nil {
			t.Fatal("broken legacy accepted")
		}
	}
}

func TestAdventureRouteDefaultsPreserveOriginalZero(t *testing.T) {
	expected := [][4]uint32{
		{2930, 3, 4400, 3},
		{2800, 3, 4200, 3},
		{3400, 2, 5100, 2},
		{2800, 3, 4200, 3},
		{2400, 2, 3600, 2},
		{2600, 2, 3900, 2},
		{2200, 2, 3300, 2},
		{2930, 3, 4400, 3},
		{1400, 2, 2100, 2},
		{1400, 2, 2100, 2},
		{1600, 2, 2400, 2},
		{1200, 2, 1800, 2},
		{1200, 2, 1800, 2},
	}
	for i, r := range DefaultAdventureRule().Routes {
		if [4]uint32{r.Candy.ChanceBPS, r.Candy.Quantity, r.GiftBox.ChanceBPS, r.GiftBox.Quantity} != expected[i] {
			t.Fatal("baseline changed", r.RouteID)
		}
	}
}
