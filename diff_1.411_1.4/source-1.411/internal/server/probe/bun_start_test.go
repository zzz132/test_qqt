package probe

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"qqtang/internal/game/battleengine"
	"qqtang/internal/game/mapdata"
	"qqtang/internal/protocol/game"
)

// Exercise all three gates together: authoritative room state, real catalog
// topology, and production START_GAME/GAME_BEGIN with its final spawn order.
// A separate x86 test consumes these actual GAME_BEGIN seeds and player rows.
func TestBunActualMapsRequireEqualTeamsAndNativeSpawnVectors(t *testing.T) {
	catalog := teamBalanceClientCatalog(t)
	var vectors []string
	maps, scenarios := 0, 0
	for _, id := range catalog.CompetitiveIDs() {
		selected, ok := catalog.CompetitiveMap(id)
		if !ok || !selected.Selectable || selected.NativeRule != 3 || selected.RequiredItemField > 1 {
			continue
		}
		spec, _ := mapdata.LookupCompetitiveRuleByNativeID(3)
		if !spec.BalancedTeams {
			t.Fatal("Bun must retain the original equal-team gate")
		}
		maps++
		for a := 1; a < int(selected.PlayerLimit); a++ {
			for b := 1; a+b <= int(selected.PlayerLimit); b++ {
				teams := make([]byte, a+b)
				for i := range teams {
					teams[i] = 1
					if i >= a {
						teams[i] = 8
					}
				}
				for _, free := range []bool{false, true} {
					if a == b {
						scenarios++
					}
					t.Run(fmt.Sprintf("map_%d/%dv%d/free_%t", id, a, b, free), func(t *testing.T) {
						begin := testTeamBalanceStart(t, catalog, selected, teamBalanceStartCase{teams: teams, start: a == b}, free, false)
						if a == b {
							vectors = append(vectors, bunStartNativeVector(t, catalog, begin))
						}
					})
				}
			}
		}
		for _, teams := range [][]byte{{1, 1, 1}, {1, 2, 3}} {
			for _, free := range []bool{false, true} {
				t.Run(fmt.Sprintf("map_%d/invalid_%v/free_%t", id, teams, free), func(t *testing.T) {
					testTeamBalanceStart(t, catalog, selected, teamBalanceStartCase{teams: teams}, free, false)
				})
			}
		}
	}
	if maps == 0 || len(vectors) != scenarios {
		t.Fatalf("Bun actual maps=%d scenarios=%d vectors=%d", maps, scenarios, len(vectors))
	}
	if path := os.Getenv("QQT_BUN_START_VECTOR_PATH"); path != "" {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatal("use a fresh native vector output", path)
		}
		if err := os.WriteFile(path, []byte(fmt.Sprintf("%d\n%s\n", len(vectors), strings.Join(vectors, "\n"))), 0600); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("BUN_START_GOLDEN maps=%d successful_starts=%d", maps, scenarios)
}

func TestBunRandomMapRejectsUnequalTeamsAndPreservesRandomTeamPolicy(t *testing.T) {
	catalog := teamBalanceClientCatalog(t)
	var selected mapdata.CompetitiveMap
	for _, id := range catalog.CompetitiveIDs() {
		candidate, ok := catalog.CompetitiveMap(id)
		if ok && candidate.Selectable && candidate.NativeRule == 3 && candidate.RequiredItemField == 0 && candidate.PlayerLimit == 8 {
			selected = candidate
			break
		}
	}
	if selected.ID == 0 {
		t.Fatal("no eight-player Bun map")
	}
	for _, tc := range []teamBalanceStartCase{
		{"1v2", []byte{1, 8, 8}, false, false},
		{"1v3", []byte{1, 8, 8, 8}, false, false},
		{"2v3", []byte{1, 1, 8, 8, 8}, false, false},
		{"2v4", []byte{1, 1, 8, 8, 8, 8}, false, false},
		{"3v4", []byte{1, 1, 1, 8, 8, 8, 8}, false, false},
		{"1v1", []byte{1, 8}, false, true},
		{"2v2", []byte{1, 1, 8, 8}, false, true},
		{"3v3", []byte{1, 1, 1, 8, 8, 8}, false, true},
		{"4v4", []byte{1, 1, 1, 1, 8, 8, 8, 8}, false, true},
		{"same_team", []byte{1, 1, 1}, false, false},
		{"three_teams", []byte{1, 2, 3}, false, false},
		{"random_even", []byte{1, 1, 1, 1}, true, true},
		{"random_odd", []byte{1, 1, 8}, true, false},
	} {
		for _, free := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/free_%t", tc.name, free), func(t *testing.T) {
				testTeamBalanceStart(t, catalog, selected, tc, free, true)
			})
		}
	}
}

func bunStartNativeVector(t *testing.T, catalog *mapdata.Catalog, begin game.GameBeginData) string {
	t.Helper()
	selected, ok := catalog.CompetitiveMap(begin.MapID)
	if !ok || selected.NativeRule != 3 || len(begin.Players) < 2 {
		t.Fatal("missing real Bun GAME_BEGIN")
	}
	toCells := func(in []mapdata.CompetitiveCell) []battleengine.Cell {
		out := make([]battleengine.Cell, len(in))
		for i, cell := range in {
			out[i] = battleengine.Cell{Row: int16(cell.Row), Col: int16(cell.Col)}
		}
		return out
	}
	players := make([]battleengine.Participant, len(begin.Players))
	for i, p := range begin.Players {
		players[i] = battleengine.Participant{PlayerID: p.PlayerID, TeamID: p.TeamID}
	}
	placed, err := battleengine.PlaceNativeSpawns(begin.SpawnSeed, battleengine.NativeSpawnTeams, toCells(selected.SpawnGroupA), toCells(selected.SpawnGroupB), players)
	if err != nil {
		t.Fatal(err)
	}
	var row strings.Builder
	// Owner PlayerID 1 is deliberately not assumed to remain the first row
	// after the production per-team shuffle. Arbitrator is the real wire ID.
	fmt.Fprintf(&row, "%d %d %d %d %d %d %d", begin.MapID, begin.SpawnSeed, len(placed), len(selected.SpawnGroupA), len(selected.SpawnGroupB), 1, begin.ArbitratorPlayerID)
	for _, group := range [][]mapdata.CompetitiveCell{selected.SpawnGroupA, selected.SpawnGroupB} {
		for _, cell := range group {
			fmt.Fprintf(&row, " %d %d", cell.Row, cell.Col)
		}
	}
	for _, p := range placed {
		fmt.Fprintf(&row, " %d %d %d %d", p.PlayerID, p.TeamID, p.Spawn.Row, p.Spawn.Col)
	}
	return row.String()
}
