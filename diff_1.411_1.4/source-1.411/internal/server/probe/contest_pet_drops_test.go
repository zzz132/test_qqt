package probe

import (
	"fmt"
	"path/filepath"
	"reflect"
	"testing"

	"qqtang/internal/game/contests"
	"qqtang/internal/game/mapdata"
	"qqtang/internal/protocol/game"
)

func TestContestSAPetStageScopeAndNativeInventory(t *testing.T) {
	rules, err := mapdata.LoadAdventureRules(filepath.Join("..", "..", "..", "configs", "adventure-rules.json"))
	if err != nil {
		t.Fatal(err)
	}
	server := &Server{adventureRules: rules}
	owner := &connectionSession{UIN: 1000001, RoomID: 1, CurrentGameID: 99, Profile: game.DefaultPlayerProfile()}
	ordinary := &connectionSession{UIN: 1000002, RoomID: 2, CurrentGameID: 100, Profile: game.DefaultPlayerProfile()}
	for _, kind := range []contests.Kind{contests.Speedrun, contests.LowTier, contests.Damage} {
		for _, live := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/live=%v", kind, live), func(t *testing.T) {
				server.contestRooms = nil
				server.contestRuns = nil
				if live {
					server.contestRuns = map[uint32]*contestRuntime{99: {gameID: 99, kind: kind}}
				} else {
					server.contestRooms = map[uint16]*contestPlan{1: {UIN: owner.UIN, Kind: kind, MapID: 1622}}
				}
				for _, mapID := range []uint32{1611, 1622, 1634, 1804} {
					raw, _ := server.adventureStageRule(mapID)
					derived, ok := server.adventureStageRuleForSession(owner, mapID)
					if !ok {
						t.Fatal("missing derived stage")
					}
					expected := raw.WithDropQuantityBonuses(0, false).WithContestSAPetDropBonus()
					normal, ok := server.adventureStageRuleForSession(ordinary, mapID)
					if !ok {
						t.Fatal("missing ordinary stage")
					}
					baseNormal := raw.WithDropQuantityBonuses(0, true)
					changed := 0
					for seed := uint32(1); seed <= 500; seed++ {
						data := adventurePVEBossData(derived, seed)
						if !reflect.DeepEqual(data, adventurePVEBossData(expected, seed)) {
							t.Fatal("shared start/next-stage view lost bonus")
						}
						if !reflect.DeepEqual(data, adventurePVEBossData(raw, seed)) {
							changed++
						}
						if !reflect.DeepEqual(adventurePVEBossData(normal, seed), adventurePVEBossData(baseNormal, seed)) {
							t.Fatal("ordinary room acquired contest bonus")
						}
						if seed <= 5 {
							body, err := data.MarshalNetworkBinary()
							if err != nil {
								t.Fatal(err)
							}
							decoded, err := game.ParseCreatePVENPCBossNetwork(body)
							if err != nil || !reflect.DeepEqual(data, decoded) {
								t.Fatal("native inventory codec changed", err)
							}
						}
					}
					if changed == 0 {
						t.Fatalf("map%d contest bonus was not used", mapID)
					}
					baseAgain, _ := rules.Stage(mapID)
					if !reflect.DeepEqual(raw, baseAgain) {
						t.Fatal("shared catalog changed")
					}
				}
				// The fixed damage challenge still has no loot or mortal boss.
				damage, _ := server.adventureStageRuleForSession(owner, contests.DamageClientMapID)
				for seed := uint32(1); seed <= 32; seed++ {
					for _, boss := range adventurePVEBossData(damage, seed).Bosses {
						if len(boss.NormalItems) != 0 {
							t.Fatal("damage challenge gained drops")
						}
					}
				}
			})
		}
	}
}
