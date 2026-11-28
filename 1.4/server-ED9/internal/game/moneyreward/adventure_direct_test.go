package moneyreward

import (
	"encoding/json"
	"testing"
)

func TestAdventureDirectAmountAllRoutesCapsAndInvalidPolicies(t *testing.T) {
	c := Default()
	for route := uint32(1); route <= 13; route++ {
		want := uint32(1200)
		switch route {
		case 4, 13:
			want = 4000
		case 5:
			want = 1600
		case 12:
			want = 400
		}
		p := c.Adventure(route)
		if p.Ground || p.DirectAmount() != want {
			t.Fatalf("route %d: %+v amount %d want %d", route, p, p.DirectAmount(), want)
		}
		p.RoundLimit = 123
		if p.DirectAmount() != 123 {
			t.Fatal("per-player round cap ignored", route, p)
		}
		// Remaining daily allowance is applied by persistence, not here.
		p.DailyLimit = 1
		if p.DirectAmount() != 123 {
			t.Fatal("nominal amount treated as remaining daily allowance", p)
		}
	}
	valid := c.Adventure(13)
	cases := map[string]func(*Adventure){
		"ground history":          func(p *Adventure) { p.Ground = true },
		"no denomination history": func(p *Adventure) { p.CoinValue = 0 },
		"invalid denomination":    func(p *Adventure) { p.CoinValue = 201 },
		"zero N":                  func(p *Adventure) { p.N = 0 },
		"excess N":                func(p *Adventure) { p.N = 9 },
		"overflow N":              func(p *Adventure) { p.N = ^uint32(0) },
		"disabled daily":          func(p *Adventure) { p.DailyLimit = 0 },
		"invalid daily":           func(p *Adventure) { p.DailyLimit = 1000000001 },
		"disabled round":          func(p *Adventure) { p.RoundLimit = 0 },
		"invalid round":           func(p *Adventure) { p.RoundLimit = 100001 },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			p := valid
			change(&p)
			if p.DirectAmount() != 0 {
				t.Fatal("invalid or historical policy paid directly", p)
			}
		})
	}
	for _, route := range []uint32{0, 14, ^uint32(0)} {
		c.AdventureCoinRoutes[route] = 8
		if p := c.Adventure(route); p != (Adventure{}) {
			t.Fatal("non-route map entry produced a policy", route, p)
		}
	}
	delete(c.AdventureCoinRoutes, 12)
	if p := c.Adventure(12); p != (Adventure{}) {
		t.Fatal("missing route produced a policy", p)
	}
	c.AdventureCoinRoutes[12] = 9
	if p := c.Adventure(12); p != (Adventure{}) {
		t.Fatal("unbounded route produced a policy", p)
	}
}

func TestAdventureHistoricalGroundPolicyRoundTripNeverPaysDirect(t *testing.T) {
	for _, wire := range []string{
		`{"daily_limit":50000,"round_limit":5000,"ground":true,"n":8}`,
		`{"daily_limit":50000,"round_limit":5000,"ground":true,"n":8,"coin_value":500}`,
		`{"daily_limit":50000,"round_limit":5000,"ground":false,"n":8}`,
	} {
		var p Adventure
		if err := json.Unmarshal([]byte(wire), &p); err != nil {
			t.Fatal(err)
		}
		before := p
		if p.DirectAmount() != 0 {
			t.Fatal("historical snapshot paid directly", p)
		}
		raw, err := json.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		if err = json.Unmarshal(raw, &p); err != nil || p != before {
			t.Fatal("historical snapshot changed", p, err)
		}
	}
}
