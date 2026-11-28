package probe

import (
	"fmt"
	"slices"

	"qqtang/internal/game/authoreditems"
	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
)

func (s *Server) princeEquipmentMap(b *match.CompetitiveBattle) (mapdata.CompetitiveMap, error) {
	if b.BossID() == match.GoldenPrinceID {
		return s.goldenPrinceMapData(b.MapID())
	}
	if b.BossID() == "jie_prince" {
		return s.jiePrinceMapData(b.MapID())
	}
	return mapdata.CompetitiveMap{}, fmt.Errorf("equipment placement outside prince maps")
}

func (s *Server) sendPrinceEquipmentCandidates(room uint16, id, tick uint32, b *match.CompetitiveBattle, drops []game.GameItem) {
	arena, err := s.princeEquipmentMap(b)
	if err != nil {
		return
	}
	blocked := make(map[mapdata.CompetitiveCell]bool)
	for _, item := range drops {
		if !authoreditems.IsTigerArmor(item.ItemID) {
			blocked[mapdata.CompetitiveCell{Row: item.Row, Col: item.Col}] = true
		}
	}
	if round := s.activityRound(id); round != nil {
		round.mu.Lock()
		for _, item := range drops {
			if !authoreditems.IsTigerArmor(item.ItemID) {
				round.reserveNativeDrop(item, 0)
			}
		}
		for cell := range round.occupied {
			blocked[mapdata.CompetitiveCell{Row: cell[0], Col: cell[1]}] = true
		}
		round.mu.Unlock()
	}
	notice := game.NPCUseSkillEvent{ObjectID: competitiveBossFirstID, Time: tick, SkillID: game.PrinceEquipmentCandidates}
	for _, cell := range shuffledCompetitiveCells(arena.AirborneCells, id^tick^0x4c00) {
		if blocked[cell] {
			continue
		}
		notice.Items = append(notice.Items, game.NPCSkillItem{SceneID: 1, Row: cell.Row, Col: cell.Col})
		if len(notice.Items) == 64 {
			break
		}
	}
	if len(notice.Items) != 0 {
		s.sendJiePrinceNotice(room, id, notice)
	}
}

func (s *Server) preparePrinceEquipmentPlacement(session *connectionSession, skill game.NPCUseSkillEvent) (func(), error) {
	if err := s.validateMatchInputConnection(session); err != nil {
		return nil, err
	}
	room, id := session.RoomID, session.CurrentGameID
	b, err := s.competitiveBattle(id)
	if err != nil {
		return nil, err
	}
	if skill.SkillID != game.PrinceEquipmentPlacement || skill.ObjectID != competitiveBossFirstID || uint32(skill.PosX)|uint32(skill.PosY)<<16 != session.CurrentGameID || len(skill.Items) != 1 {
		return nil, fmt.Errorf("invalid prince equipment placement authority")
	}
	arena, err := s.princeEquipmentMap(b)
	if err != nil {
		return nil, err
	}
	item := skill.Items[0]
	if !slices.Contains(arena.AirborneCells, mapdata.CompetitiveCell{Row: item.Row, Col: item.Col}) {
		return nil, fmt.Errorf("equipment placement is not a verified floor cell")
	}
	placed, err := b.ConfirmPrinceEquipmentPlacement(session.Profile.PlayerID, skill.Time, game.GameItem{ItemID: item.SceneID, Row: item.Row, Col: item.Col})
	if err != nil {
		return nil, err
	}
	notice := skill
	notice.SkillID = game.PrinceEquipmentPlaced
	notice.Items = []game.NPCSkillItem{{SceneID: placed.ItemID, Row: placed.Row, Col: placed.Col}}
	return func() {
		if round := s.activityRound(id); round != nil {
			round.mu.Lock()
			round.reserveNativeDrop(placed, 0)
			round.mu.Unlock()
		}
		s.sendJiePrinceNotice(room, id, notice)
	}, nil
}
