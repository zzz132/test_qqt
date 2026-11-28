package game

import (
	"bytes"
	"reflect"
	"testing"
)

func TestCreateNPCBossZeroCoinMarkerStrictContractAndRoundTrip(t *testing.T) {
	valid := CompetitiveBossInfo{BossID: 30001, RoleID: 33, TeamID: 7, HP: 10,
		NormalItems: []BossItemInfo{{ItemID: 88, ItemCount: 9}, {ItemID: 82, ItemCount: 0}},
	}
	for _, reverse := range []bool{false, true} {
		boss := valid
		boss.NormalItems = append([]BossItemInfo(nil), valid.NormalItems...)
		if reverse {
			boss.NormalItems[0], boss.NormalItems[1] = boss.NormalItems[1], boss.NormalItems[0]
		}
		want := CreateNPCBoss{Bosses: []CompetitiveBossInfo{boss}}
		wire, err := want.MarshalNetworkBinary()
		if err != nil || !boss.HasZeroCoinMarker() {
			t.Fatal("native hit-score marker rejected", boss, err)
		}
		got, err := ParseCreateNPCBossNetwork(wire)
		if err != nil || !reflect.DeepEqual(got.Bosses[0].NormalItems, boss.NormalItems) || !got.Bosses[0].HasZeroCoinMarker() {
			t.Fatal("zero coin marker changed order or count on wire", got, err)
		}
		point := bytes.Index(wire, []byte{0, 0, 0, 88, 0, 9, 0, 0})
		if point < 0 {
			t.Fatal("point contract missing from native wire")
		}
		wire[point+5] = 8
		if _, err := ParseCreateNPCBossNetwork(wire); err == nil {
			t.Fatal("decoder accepted a marker without the full hit-point contract")
		}
	}
	for name, change := range map[string]func(*CompetitiveBossInfo){
		"five HP":        func(b *CompetitiveBossInfo) { b.HP = 5 },
		"wrong entity":   func(b *CompetitiveBossInfo) { b.BossID = 1 },
		"wrong coin":     func(b *CompetitiveBossInfo) { b.NormalItems[1].ItemID = 81 },
		"no item ID":     func(b *CompetitiveBossInfo) { b.NormalItems[1].ItemID = 0 },
		"wrong points":   func(b *CompetitiveBossInfo) { b.NormalItems[0].ItemCount = 8 },
		"empty points":   func(b *CompetitiveBossInfo) { b.NormalItems[0].ItemCount = 0 },
		"delayed points": func(b *CompetitiveBossInfo) { b.NormalItems[0].DropTime = 1 },
		"delayed marker": func(b *CompetitiveBossInfo) { b.NormalItems[1].DropTime = 1 },
		"single slot":    func(b *CompetitiveBossInfo) { b.NormalItems = b.NormalItems[1:] },
		"extra slot": func(b *CompetitiveBossInfo) {
			b.NormalItems = append(b.NormalItems, BossItemInfo{ItemID: 86, ItemCount: 1})
		},
		"zero outfit": func(b *CompetitiveBossInfo) { b.OutfitItems = []BossItemInfo{{ItemID: 82, ItemCount: 0}} },
	} {
		t.Run(name, func(t *testing.T) {
			boss := valid
			boss.NormalItems = append([]BossItemInfo(nil), valid.NormalItems...)
			change(&boss)
			if _, err := (CreateNPCBoss{Bosses: []CompetitiveBossInfo{boss}}).MarshalNetworkBinary(); err == nil {
				t.Fatal("unrelated zero-count inventory accepted", boss)
			}
		})
	}
}

func TestCreateNPCBossRoundTrip(t *testing.T) {
	// This is a codec-only fixture. Use a visibly arbitrary value so it cannot
	// be confused with the native rule-8 producer's local 60-second timer; the
	// native wire template carries Time=0.
	want := CreateNPCBoss{Time: 0x11223344, Bosses: []CompetitiveBossInfo{{
		Label: 30_001, BossID: 17, RoleID: 10, TeamID: 7, AIType: 1,
		Row: 5, Col: 9, HP: 500, Rate: 3, Bubble: 2, Power: 501,
		NormalItems: []BossItemInfo{{ItemID: 402, ItemCount: 1, DropTime: 2}},
		OutfitItems: []BossItemInfo{{ItemID: 404, ItemCount: 1, DropTime: 0}},
		Skills:      []uint32{11, 12}, Metadata: []byte{1, 2, 3},
	}}}
	encoded, err := want.MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	got, err := ParseCreateNPCBossNetwork(encoded)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("round trip = %#v, want %#v", got, want)
	}
}

func TestCreateNPCBossRejectsCountAndTrailingBytes(t *testing.T) {
	if _, err := (CreateNPCBoss{}).MarshalNetworkBinary(); err == nil {
		t.Fatal("empty boss table was accepted")
	}
	valid := CreateNPCBoss{Time: 1, Bosses: []CompetitiveBossInfo{{
		Label: 1, BossID: 1, RoleID: 1, TeamID: 1, Row: 1, Col: 1, HP: 1,
	}}}
	encoded, err := valid.MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = ParseCreateNPCBossNetwork(append(encoded, 0)); err == nil {
		t.Fatal("trailing byte was accepted")
	}
}

func TestCreateNPCBossAcceptsNativeRule8ZeroLabelAndHP(t *testing.T) {
	want := CreateNPCBoss{Bosses: []CompetitiveBossInfo{{
		BossID: 20_001, RoleID: 25, TeamID: 7, AIType: 2, Row: 5, Col: 9,
		NormalItems: []BossItemInfo{}, OutfitItems: []BossItemInfo{{ItemID: 500, ItemCount: 3}, {ItemID: 501, ItemCount: 2}}, Skills: []uint32{},
	}}}
	encoded, err := want.MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	got, err := ParseCreateNPCBossNetwork(encoded)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("native rule-8 round trip = %#v, want %#v", got, want)
	}
}

func TestCreateNPCBossAcceptsRule1LocalSpawnCoordinates(t *testing.T) {
	want := CreateNPCBoss{Bosses: []CompetitiveBossInfo{{
		BossID: 30_001, RoleID: 10, TeamID: 7, AIType: 1, Rate: 3, Bubble: 3, Power: 3,
		NormalItems: []BossItemInfo{},
		OutfitItems: []BossItemInfo{{ItemID: 500, ItemCount: 3}, {ItemID: 501, ItemCount: 2}},
		Skills:      []uint32{},
	}}}
	encoded, err := want.MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	got, err := ParseCreateNPCBossNetwork(encoded)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("native rule-1 round trip = %#v, want %#v", got, want)
	}
}

func TestCreateNPCBossPreservesNativeSkillPlaceholder(t *testing.T) {
	want := CreateNPCBoss{Bosses: []CompetitiveBossInfo{{
		BossID: 30_001, RoleID: 35, TeamID: 7, AIType: 5,
		NormalItems: []BossItemInfo{}, OutfitItems: []BossItemInfo{}, Skills: []uint32{0, 11, 12},
	}}}
	encoded, err := want.MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	got, err := ParseCreateNPCBossNetwork(encoded)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("placeholder round trip = %#v, want %#v", got, want)
	}
}
