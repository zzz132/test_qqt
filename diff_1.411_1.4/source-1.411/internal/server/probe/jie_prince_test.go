package probe

import (
	"testing"

	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
)

func TestJiePrinceCastNoticeWire(t *testing.T) {
	var cells []mapdata.CompetitiveCell
	for row := byte(2); row < 7; row++ {
		for col := byte(2); col < 7; col++ {
			cells = append(cells, mapdata.CompetitiveCell{Row: row, Col: col})
		}
	}
	arena := mapdata.CompetitiveMap{
		AirborneCells: cells,
		Battlefield:   mapdata.CompetitiveBattlefield{Width: 15, Height: 13},
	}
	for _, test := range []struct {
		skill  match.JiePrinceSkill
		target uint16
		item   uint32
		count  int
	}{
		{match.JiePrinceGlueVolley, 0, 43, 5},
		{match.JiePrinceDartVolley, 0, 0, 0},
		{match.JiePrinceReverse, 0, 0, 0},
		{match.JiePrinceSmoke, 0, 1, 1},
		{match.JiePrinceGlueLock, 4, 42, 5},
		{match.JiePrinceBubbleLock, 5, 24, 1},
		{match.JiePrinceGlueLock, 0, 42, 5},
		{match.JiePrinceBubbleLock, 0, 24, 1},
	} {
		notice := jiePrinceCastNotice(57, 32000, match.JiePrinceCast{Skill: test.skill, TargetID: test.target}, arena)
		wire, err := notice.MarshalNetworkBinary()
		if err != nil {
			t.Fatal(err)
		}
		got, err := game.ParseNPCUseSkillEvent(game.GameEvent{Schema: game.NotifyNPCUseSkill, Body: wire})
		target := test.target
		if target == 0 {
			target = competitiveBossFirstID
		}
		if err != nil || got.ObjectID != target || got.Time != 32000 ||
			got.SkillID != game.JiePrinceCastBase+uint16(test.skill) || len(got.Items) != test.count {
			t.Fatalf("cast %d decoded %+v, error %v", test.skill, got, err)
		}
		seen := make(map[mapdata.CompetitiveCell]bool)
		for _, item := range got.Items {
			cell := mapdata.CompetitiveCell{Row: item.Row, Col: item.Col}
			if item.SceneID != test.item || seen[cell] {
				t.Fatalf("cast %d has unexpected item %v", test.skill, item)
			}
			if test.skill == match.JiePrinceSmoke {
				if uint16(cell.Row)+10 > arena.Battlefield.Height || uint16(cell.Col)+10 > arena.Battlefield.Width {
					t.Fatalf("smoke anchor %v puts the 10x10 square outside the arena", cell)
				}
			} else if cell.Row < 2 || cell.Row > 6 || cell.Col < 2 || cell.Col > 6 {
				t.Fatalf("cast %d item %v is outside the drop-cell pool", test.skill, item)
			}
			seen[cell] = true
		}
	}
}

func TestJiePrinceEarlyForksNotice(t *testing.T) {
	var cells []mapdata.CompetitiveCell
	for col := byte(0); col < 9; col++ {
		cells = append(cells, mapdata.CompetitiveCell{Row: 2, Col: col})
	}
	arena := mapdata.CompetitiveMap{AirborneCells: cells}
	bananas := jiePrinceCastNotice(57, 15000, match.JiePrinceCast{Skill: match.JiePrinceGlueLock}, arena)
	forks := jiePrinceEarlyForksNotice(57, 15000, arena)
	body, err := forks.MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	got, err := game.ParseNPCUseSkillEvent(game.GameEvent{Schema: game.NotifyNPCUseSkill, Body: body})
	if err != nil || got.SkillID != game.JiePrinceEarlyForks || got.ObjectID != competitiveBossFirstID || len(got.Items) != 2 {
		t.Fatalf("fork notice = %+v, error %v", got, err)
	}
	seen := make(map[byte]bool)
	for _, item := range bananas.Items {
		seen[item.Col] = true
	}
	for _, item := range got.Items {
		if item.SceneID != 24 || item.Row != 2 || seen[item.Col] {
			t.Fatalf("fork overlaps another supply or has an unexpected ID: %+v", item)
		}
		seen[item.Col] = true
	}
}
