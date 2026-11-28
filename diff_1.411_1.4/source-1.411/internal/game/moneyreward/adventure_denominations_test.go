package moneyreward

import "testing"

func TestAdventureDenominationsAllRoutesAndHistoricalPolicies(t *testing.T) {
	c := Default()
	for route := uint32(1); route <= 13; route++ {
		p := c.Adventure(route)
		want, scene := uint32(200), GroundCoinID
		if route == 12 {
			want = 100
		}
		if route == 4 || route == 13 {
			want, scene = 500, GroundGoldCoinID
		}
		if p.Ground || p.UnitValue() != want || p.CoinSceneID() != scene || !p.ValidCoinValue() || p.N != c.AdventureCoinRoutes[route] {
			t.Fatalf("route %d: %+v value=%d scene=%d", route, p, p.UnitValue(), p.CoinSceneID())
		}
	}
	legacy := Adventure{Ground: true, N: 4}
	if legacy.UnitValue() != 100 || legacy.CoinSceneID() != GroundCoinID {
		t.Fatal("historical policy changed")
	}
	for _, invalid := range []uint32{1, 99, 201, 499, 501, 0xffffffff} {
		if (Adventure{CoinValue: invalid}).ValidCoinValue() {
			t.Fatalf("invalid denomination %d", invalid)
		}
	}
}
