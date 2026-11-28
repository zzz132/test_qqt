package probe

import (
	"reflect"
	"slices"
	"testing"

	"qqtang/internal/clientdata/sceneelement"
	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

func TestCompetitiveDirectCoinPoolsSeparateSourcesAndPreserveNonMoney(t *testing.T) {
	begin := game.GameBeginData{GameID: 77, MapID: 1401, ItemSeed: 12345, SpawnSeed: 98765,
		Items: []game.GameItemType{{ItemID: 1, Quantity: 2}, {ItemID: uint32(sceneelement.SugarCoin50), Quantity: 2}, {ItemID: 91, Quantity: 1}},
		NewItems: []game.GameItemType{{ItemID: uint32(sceneelement.SugarCoin200), Quantity: 3}, {ItemID: uint32(sceneelement.Experience100), Quantity: 4},
			{ItemID: uint32(sceneelement.SugarChest1000), Quantity: 1}, {ItemID: 150, Quantity: 2}},
	}
	bosses := game.CreateNPCBoss{Bosses: []game.CompetitiveBossInfo{
		{BossID: 30001, RoleID: 32, HP: 5, Row: 4, Col: 7, Skills: []uint32{1, 2},
			NormalItems: []game.BossItemInfo{{ItemID: uint32(sceneelement.SugarCoin100), ItemCount: 2, DropTime: 9}, {ItemID: 86, ItemCount: 3, DropTime: 11}},
			OutfitItems: []game.BossItemInfo{{ItemID: 451, ItemCount: 1, DropTime: 15}, {ItemID: uint32(sceneelement.SugarBag500), ItemCount: 2}}},
		{BossID: 30002, RoleID: 33, HP: 10,
			NormalItems: []game.BossItemInfo{{ItemID: uint32(sceneelement.SugarCoin200), ItemCount: 3}},
			OutfitItems: []game.BossItemInfo{{ItemID: uint32(sceneelement.Experience100), ItemCount: 4}}},
	}}
	wantBegin := begin
	wantBegin.Items = []game.GameItemType{{ItemID: 1, Quantity: 2}, {ItemID: 91, Quantity: 1}}
	wantBegin.NewItems = []game.GameItemType{{ItemID: uint32(sceneelement.Experience100), Quantity: 4}, {ItemID: 150, Quantity: 2}}
	wantBosses := bosses
	wantBosses.Bosses = append([]game.CompetitiveBossInfo(nil), bosses.Bosses...)
	wantBosses.Bosses[0].NormalItems = []game.BossItemInfo{{ItemID: 86, ItemCount: 3, DropTime: 11}}
	wantBosses.Bosses[0].OutfitItems = []game.BossItemInfo{{ItemID: 451, ItemCount: 1, DropTime: 15}}
	wantBosses.Bosses[1].NormalItems = []game.BossItemInfo{}
	pool, perBoss, err := competitiveDirectCoinPools(&begin, &bosses, 1)
	if err != nil || pool != 1700 || !reflect.DeepEqual(perBoss, map[uint16]uint32{30001: 1200, 30002: 600}) {
		t.Fatalf("pools %d %+v %v", pool, perBoss, err)
	}
	if !reflect.DeepEqual(begin, wantBegin) || !reflect.DeepEqual(bosses, wantBosses) {
		t.Fatalf("non-money source or seed changed: begin %+v bosses %+v", begin, bosses)
	}
}

func TestCompetitiveDirectCoinPoolsFollowActualBossSeedAndRoster(t *testing.T) {
	s := &Server{config: Config{CompetitiveBossRewards: map[string][]CompetitiveBossRewardConfig{
		"sailor": {{ItemID: uint32(sceneelement.SugarCoin50), ItemCount: 100}, {ItemID: 451, ItemCount: 1, ChancePercent: 20}},
	}}}
	for _, name := range []string{"sailor", "first_mate", "golden_prince", "jie_prince"} {
		candidate, ok := mapdata.LookupCompetitiveBossCandidate(name)
		if !ok {
			t.Fatal("missing candidate", name)
		}
		for _, mapID := range []uint32{11, 124} {
			for players := 1; players <= 5; players++ {
				for seed := uint32(1); seed <= 8; seed++ {
					data, enabled, err := s.competitiveBossStartData(competitiveMatchActivation{MapID: mapID, Candidate: candidate, Active: true}, seed, players)
					if err != nil || !enabled || len(data.Bosses) != 1 {
						t.Fatalf("%s map%d seed%d roster%d: %+v %v", name, mapID, seed, players, data, err)
					}
					original := data.Bosses[0]
					begin := game.GameBeginData{ItemSeed: seed}
					team, pools, err := competitiveDirectCoinPools(&begin, &data, 1)
					want := uint32(600 * players)
					if mapID == 11 {
						want = 300
					}
					if name == "golden_prince" || name == "jie_prince" {
						want = 0 // Special encounters account only real later events.
					}
					if err != nil || team != 0 || len(pools) != 1 || pools[original.BossID] != want || begin.ItemSeed != seed {
						t.Fatalf("%s map%d seed%d roster%d pool=%d/%+v want=%d err=%v", name, mapID, seed, players, team, pools, want, err)
					}
					keep := func(items []game.BossItemInfo) []game.BossItemInfo {
						var out []game.BossItemInfo
						for _, item := range items {
							r, ok := sceneelement.NativeReward(sceneelement.ID(item.ItemID))
							if !ok || r.Kind != sceneelement.RewardMatchSugar {
								out = append(out, item)
							}
						}
						return out
					}
					wantNormal := keep(original.NormalItems)
					if name == "first_mate" {
						wantNormal = []game.BossItemInfo{{ItemID: 88, ItemCount: 9}, {ItemID: 82, ItemCount: 0}}
						if !data.Bosses[0].HasZeroCoinMarker() {
							t.Fatal("large Boss lost native hit-score dispatch marker", data.Bosses[0])
						}
					}
					if !slices.Equal(data.Bosses[0].NormalItems, wantNormal) || !slices.Equal(data.Bosses[0].OutfitItems, keep(original.OutfitItems)) ||
						!slices.Equal(data.Bosses[0].Skills, original.Skills) || data.Bosses[0].HP != original.HP {
						t.Fatal("seed-dependent non-money rewards or Boss profile changed", name, mapID, seed)
					}
				}
			}
		}
	}
}

func TestCompetitiveDirectCoinPoolsUseCompletedMapRoll(t *testing.T) {
	s := &Server{}
	participants := []match.CompetitiveParticipant{{PlayerID: 1, RoleID: 7, TeamID: 1}, {PlayerID: 2, RoleID: 8, TeamID: 2}}
	entry := mapdata.CompetitiveMap{ID: 1101, NativeRule: 5, Rule: mapdata.CompetitiveRuleTreasure,
		WallItemRules:   []mapdata.CompetitiveWallItemRule{{SceneID: uint32(sceneelement.SugarCoin100), Minimum: 3, Maximum: 3, Probability: 1}, {SceneID: 1, Minimum: 2, Maximum: 2, Probability: 1}},
		HiddenItemCells: competitiveTestHiddenCells(40),
	}
	begin, err := s.newCompetitiveGameData(&connectionSession{CurrentGameID: 77}, entry, roomstate.CompetitiveFieldNoItem, 1, participants, false)
	if err != nil {
		t.Fatal(err)
	}
	roll, err := entry.RollCompetitiveWallItems(mapdata.CompetitiveWallItemRollOptions{ItemSeed: begin.ItemSeed, ParticipantCount: 2, LargestTeamSize: 1})
	if err != nil || !slices.Equal(begin.NewItems, mergeCompetitiveSceneItems(roll.FinalItems)) {
		t.Fatal("live producer did not retain its completed seed roll", err)
	}
	seed, spawn := begin.ItemSeed, begin.SpawnSeed
	var bosses game.CreateNPCBoss
	pool, _, err := competitiveDirectCoinPools(&begin, &bosses, 5)
	if err != nil || pool != 300 || begin.ItemSeed != seed || begin.SpawnSeed != spawn {
		t.Fatalf("completed map pool=%d seeds=%d/%d err=%v", pool, begin.ItemSeed, begin.SpawnSeed, err)
	}
	for _, item := range begin.NewItems {
		if item.ItemID == uint32(sceneelement.SugarCoin100) {
			t.Fatal("coin remained in native first packet", begin.NewItems)
		}
	}
}

func TestCompetitiveDirectCoinRealBoxRollFirstPacket(t *testing.T) {
	catalog := teamBalanceClientCatalog(t)
	s := &Server{}
	for mapID := uint32(1401); mapID <= 1409; mapID++ {
		entry, ok := catalog.CompetitiveMap(mapID)
		if !ok {
			t.Fatal("missing real box map", mapID)
		}
		for count := 2; count <= int(entry.PlayerLimit); count += 2 {
			participants := make([]match.CompetitiveParticipant, count)
			for i := range participants {
				participants[i] = match.CompetitiveParticipant{PlayerID: uint16(i + 1), RoleID: 7, TeamID: byte(i%2 + 1)}
			}
			begin, err := s.newCompetitiveGameData(&connectionSession{CurrentGameID: 77}, entry, roomstate.CompetitiveFieldNoItem, 1, participants, false)
			if err != nil {
				t.Fatal(mapID, count, err)
			}
			if len(begin.Items) == 0 || len(begin.NewItems) != 0 {
				t.Fatal("box source no longer matches pending-item protocol", begin)
			}
			var want uint32
			var keep []game.GameItemType
			for _, item := range begin.Items {
				r, known := sceneelement.NativeReward(sceneelement.ID(item.ItemID))
				if known && r.Kind == sceneelement.RewardMatchSugar {
					want += r.Value * uint32(item.Quantity)
				} else {
					keep = append(keep, item)
				}
			}
			seed, spawn := begin.ItemSeed, begin.SpawnSeed
			var bosses game.CreateNPCBoss
			pool, _, err := competitiveDirectCoinPools(&begin, &bosses, 8)
			if err != nil || pool != want || !slices.Equal(begin.Items, keep) || begin.ItemSeed != seed || begin.SpawnSeed != spawn {
				t.Fatal("real box roll changed non-money source or seed", mapID, count, pool, want, err)
			}
			wire, err := begin.MarshalLengthPrefixedNetworkBinary()
			if err != nil {
				t.Fatal(err)
			}
			parsed, err := game.ParseLengthPrefixedGameBeginDataNetwork(wire)
			if err != nil || !slices.Equal(parsed.Items, keep) || len(parsed.NewItems) != 0 || parsed.ItemSeed != seed {
				t.Fatal("first packet reintroduced money or changed its retained items", mapID, count, parsed, err)
			}
		}
	}
}

func TestCompetitiveDirectCoinPoolsRejectDuplicateBossAndOverflowAtomically(t *testing.T) {
	for _, bosses := range []game.CreateNPCBoss{
		{Bosses: []game.CompetitiveBossInfo{{BossID: 30001}, {BossID: 30001}}},
		{Bosses: []game.CompetitiveBossInfo{{BossID: 0}}},
	} {
		begin := game.GameBeginData{Items: []game.GameItemType{{ItemID: uint32(sceneelement.SugarCoin100), Quantity: 3}}}
		before := begin
		if _, _, err := competitiveDirectCoinPools(&begin, &bosses, 1); err == nil || !reflect.DeepEqual(begin, before) {
			t.Fatal("invalid Boss identity accepted or source partially filtered", err, begin)
		}
	}
	begin := game.GameBeginData{}
	for range 132 {
		begin.NewItems = append(begin.NewItems, game.GameItemType{ItemID: uint32(sceneelement.SugarChest1000), Quantity: 32767})
	}
	before := begin
	var bosses game.CreateNPCBoss
	if _, _, err := competitiveDirectCoinPools(&begin, &bosses, 1); err == nil || !reflect.DeepEqual(begin, before) {
		t.Fatal("overflow accepted or source partially filtered", err)
	}
}

func TestCompetitiveDirectCoinMarkerOnlyOriginalTenHPContract(t *testing.T) {
	for _, rule := range []uint32{1, 2, 8} {
		for _, reverse := range []bool{false, true} {
			boss := game.CompetitiveBossInfo{BossID: 30001, RoleID: 33, TeamID: 7, HP: 10,
				NormalItems: []game.BossItemInfo{{ItemID: 88, ItemCount: 9}, {ItemID: 82, ItemCount: 24}},
				OutfitItems: []game.BossItemInfo{{ItemID: 88, ItemCount: 8}},
			}
			if reverse {
				boss.NormalItems[0], boss.NormalItems[1] = boss.NormalItems[1], boss.NormalItems[0]
			}
			before := append([]game.BossItemInfo(nil), boss.NormalItems...)
			data := game.CreateNPCBoss{Bosses: []game.CompetitiveBossInfo{boss}}
			var begin game.GameBeginData
			_, pool, err := competitiveDirectCoinPools(&begin, &data, rule)
			if err != nil || pool[30001] != 2400 {
				t.Fatal("zero marker changed original Boss pool", rule, reverse, pool, err)
			}
			if rule == 8 {
				if len(data.Bosses[0].NormalItems) != 1 || data.Bosses[0].HasZeroCoinMarker() {
					t.Fatal("native rule without paired hook received a marker")
				}
				continue
			}
			if !data.Bosses[0].HasZeroCoinMarker() {
				t.Fatal("native hit-score marker missing", rule, reverse, data)
			}
			for i, item := range data.Bosses[0].NormalItems {
				want := before[i]
				if want.ItemID == 82 {
					want.ItemCount = 0
				}
				if item != want {
					t.Fatal("normal-vector order or unrelated field changed", i, item, want)
				}
			}
		}
	}
}
