package mapdata

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestMinendaDragonOnlyAtMagicKingdomTwoFinal(t *testing.T) {
	for _, path := range []string{
		filepath.Join("..", "..", "..", "configs", "adventure-rules.json"),
		filepath.Join("..", "..", "..", "deployment", "9yue15", "configs", "adventure-rules.json"),
	} {
		rules, err := LoadAdventureRules(path)
		if err != nil {
			t.Fatal(err)
		}
		found := 0
		for _, stage := range rules.Maps {
			for _, group := range stage.NPCDropGroups {
				if group.PetDrop == nil || group.PetDrop.ItemID != 28041 {
					continue
				}
				want := []AdventureNPCCombatProfile{{Count: 1, AdventureNPCCombat: AdventureNPCCombat{Health: 32000, Damage: 700, Defense: 1000, Speed: 3, IsBoss: false}}}
				if stage.MapID != 1611 || group.BossID != 30060 || group.BossCount != 1 || group.PetDrop.ChancePercent != 1 ||
					group.DropPoolID != "route-2-normal" || !reflect.DeepEqual(group.CombatProfiles, want) {
					t.Fatalf("unexpected dragon target or changed attributes: map %d %+v", stage.MapID, group)
				}
				found++
			}
		}
		if found != 1 {
			t.Fatalf("%s: found %d targets, want one Minenda", path, found)
		}
		stage, _ := rules.Stage(1611)
		npcs, _, err := LoadAdventureDamageNPCs(filepath.Join("..", "..", "..", "deployment", "9yue15", "runtime", "client-patched"), stage)
		if err != nil || len(npcs) != 8 {
			t.Fatalf("original client roster/attributes mismatch: %v %v", npcs, err)
		}
	}
}

func TestMinendaDragonRatesAndUnchangedFallback(t *testing.T) {
	rules, err := LoadAdventureRules(filepath.Join("..", "..", "..", "configs", "adventure-rules.json"))
	if err != nil {
		t.Fatal(err)
	}
	base, _ := rules.Stage(1611)
	ordinary := base.WithDropQuantityBonuses(0, true)
	contest := base.WithDropQuantityBonuses(0, false).WithContestSAPetDropBonus()
	group, _ := ordinary.NPCDropGroup(30060)
	boosted, _ := contest.NPCDropGroup(30060)
	if group.PetDrop.ChancePercent != 1 || boosted.PetDrop.ChancePercent != 2 {
		t.Fatal("ordinary/contest rates changed")
	}
	const samples = uint32(100000)
	counts := [2]int{}
	for seed := uint32(0); seed < samples; seed++ {
		ordinaryHit := false
		for index, stage := range []AdventureStageRule{ordinary, contest} {
			g, _ := stage.NPCDropGroup(30060)
			fallback := g
			fallback.PetDrop = nil
			got := stage.SelectNPCDropInventory(g, seed)
			hit := len(got) == 1 && got[0].ItemID == 28041
			if hit {
				if got[0].Quantity != 1 || got[0].DropTime != 0 {
					t.Fatalf("not one native permanent card: %+v", got)
				}
				counts[index]++
			} else if !reflect.DeepEqual(got, stage.SelectNPCDropInventory(fallback, seed)) {
				t.Fatalf("seed %d mode %d changed failed-roll loot", seed, index)
			}
			if index == 0 {
				ordinaryHit = hit
			} else if ordinaryHit && !hit {
				t.Fatal("contest removed an ordinary success")
			}
			if seed%997 == 0 && !reflect.DeepEqual(got, stage.SelectNPCDropInventory(g, seed)) {
				t.Fatal("peers disagree for the same stage seed")
			}
		}
	}
	for index, count := range counts {
		rate, want := 100*float64(count)/float64(samples), float64(index+1)
		if math.Abs(rate-want) > 0.15 {
			t.Fatalf("mode %d rate %.3f%%, want %.0f%%", index, rate, want)
		}
		t.Logf("mode %d: %d/%d, %.3f%%", index, count, samples, rate)
	}
}

func TestMinendaDragonExceptionDoesNotAllowOtherNormalNPCs(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "configs", "adventure-rules.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, which := range []string{"map", "npc", "card", "count"} {
		t.Run(which, func(t *testing.T) {
			var raw AdventureRules
			if err := json.Unmarshal(data, &raw); err != nil {
				t.Fatal(err)
			}
			for si := range raw.Maps {
				stage := &raw.Maps[si]
				if stage.MapID != 1611 {
					continue
				}
				for gi := range stage.NPCDropGroups {
					g := &stage.NPCDropGroups[gi]
					if g.BossID != 30060 {
						continue
					}
					switch which {
					case "map":
						stage.MapID = 991611
					case "npc":
						g.BossID = 30061
					case "card":
						g.PetDrop.ItemID = 28049
					case "count":
						g.BossCount, g.CombatProfiles[0].Count = 2, 2
						stage.ExpectedNPCDeaths++
					}
				}
			}
			encoded, err := json.Marshal(raw)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(t.TempDir(), "rules.json")
			if err = os.WriteFile(path, encoded, 0600); err != nil {
				t.Fatal(err)
			}
			if _, err = LoadAdventureRules(path); err == nil || !strings.Contains(err.Error(), "pet_drop requires a Boss") {
				t.Fatalf("non-target exception was accepted: %v", err)
			}
		})
	}
}
