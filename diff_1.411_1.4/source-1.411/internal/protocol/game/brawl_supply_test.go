package game

import "testing"

func TestBrawlLargeReserveWireScope(t *testing.T) {
	d := GameBeginData{GameID: 1, MapID: 1018, SpawnSeed: 1, ItemSeed: 123, GameTime: 180000, ArbitratorPlayerID: 1, Players: []PlayerGameInfo{{PlayerID: 1, RoleID: 7, TeamID: 1}}, Items: []GameItemType{{ItemID: 1, Quantity: 67}}}
	wire, err := d.MarshalLengthPrefixedNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	got, err := ParseLengthPrefixedGameBeginDataNetwork(wire)
	if err != nil || len(got.Items) != 1 || got.Items[0].Quantity != 67 {
		t.Fatal("67-item reserve lost", err)
	}
	d.MapID = 1112
	if err = d.Validate(); err == nil {
		t.Fatal("treasure/ordinary limit widened")
	}
	d.MapID = 1018
	d.Items[0].Quantity = 129
	if err = d.Validate(); err == nil {
		t.Fatal("unbounded reserve")
	}
}
