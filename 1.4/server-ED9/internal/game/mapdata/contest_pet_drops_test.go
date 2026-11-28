package mapdata

import (
	"fmt"
	"math"
	"path/filepath"
	"reflect"
	"testing"

	"qqtang/internal/game/petplan"
)

func TestContestSAPetIndependentChanceAllCatalogGrades(t *testing.T) {
	for _, pet := range petplan.All() {
		for _, chance := range []byte{0, 1, 2, 10, 49, 50, 51, 99, 100} {
			t.Run(fmt.Sprintf("%d/%s/%d", pet.CardItemID, pet.Rank, chance), func(t *testing.T) {
				base := AdventureStageRule{MapID: 1804, NPCDropGroups: []AdventureNPCDropGroup{{BossID: 31039,
					PetDrop: &AdventurePetDrop{ItemID: uint32(pet.CardItemID), Name: pet.Name, ChancePercent: chance}}}}
				want := chance
				if pet.Rank == petplan.RankS || pet.Rank == petplan.RankA {
					want = byte(min(uint16(chance)*2, 100))
				}
				bonus := base.WithContestSAPetDropBonus()
				if bonus.NPCDropGroups[0].PetDrop.ChancePercent != want {
					t.Fatal("wrong probability")
				}
				if base.NPCDropGroups[0].PetDrop.ChancePercent != chance {
					t.Fatal("shared base changed")
				}
				if !reflect.DeepEqual(bonus, bonus.WithContestSAPetDropBonus()) {
					t.Fatal("bonus compounded")
				}
			})
		}
	}
	for _, id := range []uint32{0, 65535, 65536 + 28049} {
		base := AdventureStageRule{NPCDropGroups: []AdventureNPCDropGroup{{PetDrop: &AdventurePetDrop{ItemID: id, ChancePercent: 10}}}}
		if base.WithContestSAPetDropBonus().NPCDropGroups[0].PetDrop.ChancePercent != 10 {
			t.Fatal("unknown or truncated ID accepted")
		}
	}
}

func TestContestSAPetActualIndependentRules(t *testing.T) {
	rules, err := LoadAdventureRules(filepath.Join("..", "..", "..", "configs", "adventure-rules.json"))
	if err != nil {
		t.Fatal(err)
	}
	seen := map[uint32]byte{}
	for _, base := range rules.Maps {
		contest := base.WithContestSAPetDropBonus()
		for index, group := range base.NPCDropGroups {
			if group.PetDrop == nil {
				continue
			}
			got := contest.NPCDropGroups[index]
			if contestSAPetCard(group.PetDrop.ItemID) {
				seen[group.PetDrop.ItemID] = byte(min(uint16(group.PetDrop.ChancePercent)*2, 100))
				if !got.contestSAPetResample && got.PetDrop.ChancePercent != seen[group.PetDrop.ItemID] {
					t.Fatal("configured pet not doubled")
				}
				if got.contestSAPetResample && (got.contestSAPetChance <= 0 || got.contestSAPetChance >= 0.5) {
					t.Fatal("unexpected saturation in actual hybrid rule")
				}
			}
			// Successful independent rolls remain one physical card. On seeds
			// where both miss, the ordinary fallback pool remains identical.
			for seed := uint32(1); seed < 2000; seed++ {
				old := base.SelectNPCDropInventory(group, seed)
				now := contest.SelectNPCDropInventory(got, seed)
				isPet := func(rows []AdventureNPCDropItem) bool {
					return len(rows) == 1 && rows[0].ItemID == group.PetDrop.ItemID
				}
				if isPet(old) && !isPet(now) {
					t.Fatal("old success removed")
				}
				if isPet(now) {
					if now[0].Quantity != 1 {
						t.Fatal("quantity changed")
					}
				} else if !got.contestSAPetResample && !reflect.DeepEqual(old, now) {
					t.Fatal("unaffected fallback changed")
				}
			}
		}
	}
	want := map[uint32]byte{28041: 2, 28079: 2, 28080: 2, 28049: 4, 28026: 4, 28051: 4, 28052: 20}
	if !reflect.DeepEqual(seen, want) {
		t.Fatalf("actual independent rate set: %v want %v", seen, want)
	}
}

// Independent exhaustive ordered-sample oracle. It does not call the chance
// planner; verify each S/A marginal, including mixed direct/weighted groups.
func contestSAOracle(group AdventureNPCDropGroup) (map[uint32]float64, float64) {
	result := map[uint32]float64{}
	positive := 0.0
	direct := 0.0
	if group.PetDrop != nil {
		direct = float64(group.PetDrop.ChancePercent) / 100
		if contestSAPetCard(group.PetDrop.ItemID) {
			result[group.PetDrop.ItemID] += direct
			positive += direct
		}
	}
	var enumerate func([]AdventureNPCDropItem, int, float64, map[uint32]bool)
	enumerate = func(remaining []AdventureNPCDropItem, draws int, probability float64, seen map[uint32]bool) {
		if draws == 0 {
			for id := range seen {
				result[id] += probability
			}
			if len(seen) > 0 {
				positive += probability
			}
			return
		}
		var total uint64
		for _, item := range remaining {
			total += uint64(item.Weight)
		}
		if total == 0 {
			for id := range seen {
				result[id] += probability
			}
			if len(seen) > 0 {
				positive += probability
			}
			return
		}
		for i, item := range remaining {
			if item.Weight == 0 {
				continue
			}
			next := map[uint32]bool{}
			for id := range seen {
				next[id] = true
			}
			if item.Kind == "pet-card" && contestSAPetCard(item.ItemID) {
				next[item.ItemID] = true
			}
			rest := append([]AdventureNPCDropItem(nil), remaining[:i]...)
			rest = append(rest, remaining[i+1:]...)
			enumerate(rest, draws-1, probability*float64(item.Weight)/float64(total), next)
		}
	}
	enumerate(group.NormalItems, min(int(group.DropCount), len(group.NormalItems)), (1-direct)*float64(group.DropChance)/100, map[uint32]bool{})
	return result, positive
}

func TestContestSAPetWeightedOracleAndActualSeedDistribution(t *testing.T) {
	rules, err := LoadAdventureRules(filepath.Join("..", "..", "..", "configs", "adventure-rules.json"))
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	groups := 0
	for _, base := range rules.Maps {
		contest := base.WithContestSAPetDropBonus()
		for index, group := range base.NPCDropGroups {
			got := contest.NPCDropGroups[index]
			if !got.contestSAPetResample {
				continue
			}
			key := fmt.Sprintf("%s/%v", group.DropPoolID, group.PetDrop)
			if seen[key] {
				continue
			}
			seen[key] = true
			marginals, oracleQ := contestSAOracle(group)
			q := group.contestSAPetChance
			if math.Abs(q-oracleQ) > 1e-13 {
				t.Fatalf("weighted plan differs from complete ordered enumeration: %g vs %g", q, oracleQ)
			}
			if q <= 0 || q >= 0.5 {
				t.Fatalf("actual rare-pool saturation: %s Q=%g", key, q)
			}
			a := (1 - 2*q) / (2 * (1 - q))
			normalizer := q + (1-q)*a
			if math.Abs(normalizer-0.5) > 1e-14 {
				t.Fatal("wrong rejection mass")
			}
			for id, p := range marginals {
				if math.Abs(p/normalizer-2*p) > 1e-14 {
					t.Fatalf("card %d did not double", id)
				}
			}
			before, after := map[uint32]int{}, map[uint32]int{}
			const samples = 200000
			for seed := uint32(1); seed <= samples; seed++ {
				for _, item := range base.SelectNPCDropInventory(group, seed) {
					if contestSAPetCard(item.ItemID) {
						before[item.ItemID]++
					}
				}
				rows := contest.SelectNPCDropInventory(got, seed)
				if len(rows) > 11 {
					t.Fatal("native drop budget exceeded")
				}
				for _, item := range rows {
					if contestSAPetCard(item.ItemID) {
						after[item.ItemID]++
						if item.Quantity != 1 {
							t.Fatal("card quantity inflated")
						}
					}
				}
				if seed < 20 && !reflect.DeepEqual(rows, contest.SelectNPCDropInventory(got, seed)) {
					t.Fatal("host/peer inventory not deterministic")
				}
			}
			for id, p := range marginals {
				expected := 2 * p * samples
				tolerance := 6 * math.Sqrt(max(1, expected*(1-2*p)))
				if math.Abs(float64(after[id])-expected) > tolerance {
					t.Fatalf("%s card%d count%d baseline%d expected%.1f tolerance%.1f", key, id, after[id], before[id], expected, tolerance)
				}
				t.Logf("%s card%d: %d -> %d / %d seeds; model %.6f -> %.6f", key, id, before[id], after[id], samples, p, 2*p)
			}
			groups++
		}
	}
	if groups < 8 {
		t.Fatalf("weighted/hybrid plans missing: %d", groups)
	}
}

func BenchmarkContestSAPetWeightedSelection(b *testing.B) {
	rules, err := LoadAdventureRules(filepath.Join("..", "..", "..", "configs", "adventure-rules.json"))
	if err != nil {
		b.Fatal(err)
	}
	stage, _ := rules.Stage(1634)
	stage = stage.WithContestSAPetDropBonus()
	var group AdventureNPCDropGroup
	for _, candidate := range stage.NPCDropGroups {
		if candidate.contestSAPetResample {
			group = candidate
			break
		}
	}
	if !group.contestSAPetResample {
		b.Fatal("missing mixed S/A group")
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		stage.SelectNPCDropInventory(group, uint32(i+1))
	}
}
