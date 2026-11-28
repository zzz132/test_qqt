package probe

import (
	"os"
	"testing"
	"time"

	"qqtang/internal/game/authoreditems"
	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
)

func TestPrinceEquipmentPlacementOwnerFloorEpochAndReplay(t *testing.T) {
	root := os.Getenv("QQT_TEST_CLIENT_ROOT")
	if root == "" {
		t.Skip("explicit client resources required")
	}
	s, owner, peer, _ := newBossCoinUDPFixture(t)
	catalog, err := mapdata.LoadCatalog(root)
	if err != nil {
		t.Fatal(err)
	}
	s.mapCatalog = catalog
	arena, ok := catalog.CompetitiveMap(218)
	if !ok {
		t.Fatal("missing inner map")
	}
	b, err := match.NewCompetitiveBattleWithRuleConfig(77, 218, 1, []match.CompetitiveParticipant{{PlayerID: 1, RoleID: 7, TeamID: 1}, {PlayerID: 2, RoleID: 8, TeamID: 1}}, match.CompetitiveRuleConfig{ConclusionPolicy: match.CompetitiveConclusionClientRule, Objective: match.CompetitiveObjectiveBoss, TeamTopology: match.CompetitiveTeamsCooperative, BossID: match.GoldenPrinceID, BossEntityIDs: []uint16{30001}})
	if err != nil {
		t.Fatal(err)
	}
	s.competitiveBattles[77] = b
	start := time.Now().Add(-80 * time.Second)
	b.StartGoldenPrinceClock(start, 2000)
	for hp := uint8(9); hp > 0; hp-- {
		tick := uint32(2000 + (10-int(hp))*6000)
		if ok, _ := b.RecordGoldenPrinceHit(1, 30001, hp, tick, start.Add(time.Duration(tick-2000)*time.Millisecond)); !ok {
			t.Fatal("hit rejected")
		}
	}
	var cells []game.GameItem
	for _, c := range arena.AirborneCells {
		cells = append(cells, game.GameItem{Row: c.Row, Col: c.Col})
	}
	_, drops, err := b.RecordGoldenPrinceVictory(1, 30001, 62000, cells)
	if err != nil {
		t.Fatal(err)
	}
	skill := game.NPCUseSkillEvent{ObjectID: 30001, Time: 62000, PosX: 77, SkillID: game.PrinceEquipmentPlacement}
	for _, item := range drops {
		if authoreditems.IsTigerArmor(item.ItemID) {
			cell := cells[len(skill.Items)]
			skill.Items = append(skill.Items, game.NPCSkillItem{SceneID: item.ItemID, Row: cell.Row, Col: cell.Col})
		}
	}
	if len(skill.Items) != 1 {
		t.Fatal("expected one equipment identity")
	}
	if _, err = s.preparePrinceEquipmentPlacement(peer, skill); err == nil {
		t.Fatal("peer placement accepted")
	}
	wrong := skill
	wrong.PosX = 78
	if _, err = s.preparePrinceEquipmentPlacement(owner, wrong); err == nil {
		t.Fatal("foreign round accepted")
	}
	wrong = skill
	wrong.Time--
	if _, err = s.preparePrinceEquipmentPlacement(owner, wrong); err == nil {
		t.Fatal("foreign death cut accepted")
	}
	wrong = skill
	wrong.Items = []game.NPCSkillItem{skill.Items[0], skill.Items[0]}
	if _, err = s.preparePrinceEquipmentPlacement(owner, wrong); err == nil {
		t.Fatal("two equipment items accepted")
	}
	wrong.Items = []game.NPCSkillItem{skill.Items[0]}
	wrong.Items[0].SceneID = 32991
	if _, err = s.preparePrinceEquipmentPlacement(owner, wrong); err == nil {
		t.Fatal("changed equipment identity accepted")
	}
	for i, c := range arena.Battlefield.Cells {
		if c.MapElementOccupied {
			wrong = skill
			wrong.Items = append([]game.NPCSkillItem(nil), skill.Items...)
			wrong.Items[0].Row = byte(i / int(arena.Battlefield.Width))
			wrong.Items[0].Col = byte(i % int(arena.Battlefield.Width))
			if _, err = s.preparePrinceEquipmentPlacement(owner, wrong); err == nil {
				t.Fatal("map obstacle accepted")
			}
			break
		}
	}
	for range 2 {
		if publish, err := s.preparePrinceEquipmentPlacement(owner, skill); err != nil || publish == nil {
			t.Fatal("valid placement/replay rejected", err)
		}
	}
	b.CompleteBossVictoryGrace()
	if _, err = s.preparePrinceEquipmentPlacement(owner, skill); err == nil {
		t.Fatal("closed victory placement accepted")
	}
}
