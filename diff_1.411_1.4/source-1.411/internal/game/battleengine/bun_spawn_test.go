package battleengine

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"qqtang/internal/game/mapdata"
)

func TestBunNativeSpawnRequiresTwoEqualCampsWithoutChangingOtherModes(t *testing.T) {
	a := []Cell{{0, 0}, {0, 2}, {0, 4}, {0, 6}}
	b := []Cell{{12, 0}, {12, 2}, {12, 4}, {12, 6}}
	layouts := [][]byte{{1, 8}, {1, 1, 8, 8}, {1, 1, 1, 8, 8, 8}, {1, 1, 1, 1, 8, 8, 8, 8}, {1, 8, 8}, {1, 8, 8, 8}, {1, 1, 8, 8, 8}, {1, 1, 8, 8, 8, 8}, {1, 1, 1, 8, 8, 8, 8}, {1, 1, 1}, {1, 2, 3}, {0, 2}}
	for _, teams := range layouts {
		p := make([]Participant, len(teams))
		ca, cb := 0, 0
		for i, team := range teams {
			p[i] = Participant{PlayerID: uint16(i + 1), TeamID: team}
			if team == 1 {
				ca++
			} else if team == 8 {
				cb++
			}
		}
		valid := ca > 0 && ca == cb && ca+cb == len(teams)
		for _, mode := range []NativeSpawnMode{NativeSpawnTeams, NativeSpawnBunTeams} {
			got, err := PlaceNativeSpawns(7, mode, a, b, p)
			if (err == nil) != valid {
				t.Fatalf("mode%d teams%v err%v", mode, teams, err)
			}
			if !valid && got != nil {
				t.Fatal("invalid roster produced partial placement")
			}
			for i, v := range got {
				pool := a
				if v.TeamID != teams[0] {
					pool = b
				}
				found := false
				for _, cell := range pool {
					found = found || v.Spawn == cell
				}
				if !found {
					t.Fatal("wrong camp", i, v)
				}
			}
		}
	}
	parts := []Participant{{PlayerID: 1, TeamID: 1}, {PlayerID: 2, TeamID: 1}, {PlayerID: 3, TeamID: 8}, {PlayerID: 4, TeamID: 8}}
	for _, mode := range []NativeSpawnMode{NativeSpawnTeams, NativeSpawnBunTeams} {
		if got, err := PlaceNativeSpawns(7, mode, a[:1], b[:3], parts); err == nil || got != nil {
			t.Fatal("insufficient own pool borrowed other camp", got, err)
		}
	}
	for _, free := range []bool{false, true} {
		if NativeSpawnModeForMap(mapdata.CompetitiveMap{NativeRule: 3}, free) != NativeSpawnTeams {
			t.Fatal("Bun did not select original team initializer")
		}
	}
	if NativeSpawnModeForMap(mapdata.CompetitiveMap{NativeRule: 6}, true) != NativeSpawnFree {
		t.Fatal("other free consumer changed")
	}
}

// The numeric fixture is consumed by the real x86 initializer runner on stdin.
// It is generated from the production Go planner and actual installed map
// geometries, not from a second C++ copy of the same algorithm.
func TestBunNativeSpawnActualResourceVectors(t *testing.T) {
	root := os.Getenv("QQT_TEST_CLIENT_ROOT")
	if root == "" {
		t.Skip("explicit QQT_TEST_CLIENT_ROOT required for private retail geometry")
	}
	catalog, err := mapdata.LoadCatalog(root)
	if err != nil {
		t.Fatal(err)
	}
	var layouts [][]byte
	for a := 1; a <= 4; a++ {
		for _, b := range []int{a} {
			teams := make([]byte, a+b)
			for i := range teams {
				teams[i] = 1
				if i >= a {
					teams[i] = 8
				}
			}
			layouts = append(layouts, teams)
		}
	}
	var lines []string
	seen := make([]bool, len(layouts))
	maps := map[uint32]bool{}
	for _, id := range catalog.CompetitiveIDs() {
		entry, ok := catalog.CompetitiveMap(id)
		if !ok || !entry.Selectable || entry.NativeRule != 3 {
			continue
		}
		for li, teams := range layouts {
			if len(teams) > int(entry.PlayerLimit) {
				continue
			}
			for _, seed := range []uint32{0, 1, 7, 0x12345678, 0x87654321, 0xffffffff} {
				parts := make([]Participant, len(teams))
				for i, team := range teams {
					parts[i] = Participant{PlayerID: uint16(i + 1), TeamID: team}
				}
				placed, err := PlaceNativeSpawns(seed, NativeSpawnModeForMap(entry, false), competitiveCells(entry.SpawnGroupA), competitiveCells(entry.SpawnGroupB), parts)
				if err != nil {
					t.Fatalf("actual map %d layout %v: %v", id, teams, err)
				}
				var row strings.Builder
				fmt.Fprintf(&row, "%d %d %d %d %d %d %d", id, seed, len(teams), len(entry.SpawnGroupA), len(entry.SpawnGroupB), placed[0].PlayerID, placed[len(placed)-1].PlayerID)
				for _, cell := range entry.SpawnGroupA {
					fmt.Fprintf(&row, " %d %d", cell.Row, cell.Col)
				}
				for _, cell := range entry.SpawnGroupB {
					fmt.Fprintf(&row, " %d %d", cell.Row, cell.Col)
				}
				for _, p := range placed {
					fmt.Fprintf(&row, " %d %d %d %d", p.PlayerID, p.TeamID, p.Spawn.Row, p.Spawn.Col)
				}
				lines = append(lines, row.String())
				seen[li] = true
				maps[id] = true
			}
		}
	}
	for i, covered := range seen {
		if !covered {
			t.Fatal("required Bun layout missing", layouts[i])
		}
	}
	if len(lines) == 0 {
		t.Fatal("no actual Bun maps")
	}
	if path := os.Getenv("QQT_BUN_VECTOR_PATH"); path != "" {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatal("use a fresh vector output", path)
		}
		if err := os.WriteFile(path, []byte(fmt.Sprintf("%d\n%s\n", len(lines), strings.Join(lines, "\n"))), 0600); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("GO_BUN_GOLDEN maps=%d vectors=%d layouts=%d seeds=6", len(maps), len(lines), len(layouts))
}
