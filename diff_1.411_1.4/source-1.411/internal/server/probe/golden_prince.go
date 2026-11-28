package probe

import (
	"fmt"
	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
	"time"
)

func (s *Server) goldenPrinceMapData(mapID uint32) (mapdata.CompetitiveMap, error) {
	if s.mapCatalog != nil {
		if m, ok := s.mapCatalog.CompetitiveMap(mapID); ok && len(m.AirborneCells) >= 32 {
			return m, nil
		}
	}
	return mapdata.CompetitiveMap{}, fmt.Errorf("golden prince map %d lacks verified drop geometry", mapID)
}
func (s *Server) prepareGoldenPrinceObservation(session *connectionSession, skill game.NPCUseSkillEvent) (func(), error) {
	if err := s.validateMatchInputConnection(session); err != nil {
		return nil, err
	}
	room, id, reporter := session.RoomID, session.CurrentGameID, session.Profile.PlayerID
	b, err := s.competitiveBattle(id)
	if err != nil {
		return nil, err
	}
	if b.BossID() != match.GoldenPrinceID || !b.IsArbitrator(reporter) || skill.ObjectID != competitiveBossFirstID || uint32(skill.PosX)|uint32(skill.PosY)<<16 != id {
		return nil, fmt.Errorf("golden prince observation outside owner encounter")
	}
	arena, err := s.goldenPrinceMapData(b.MapID())
	if err != nil {
		return nil, err
	}
	now := time.Now()
	if skill.SkillID >= game.GoldenPrinceNetWaveBase && skill.SkillID < game.GoldenPrinceNetWaveBase+game.GoldenPrinceNetWaveCount {
		if len(skill.Items) != 5 {
			return nil, fmt.Errorf("golden prince net wave requires an origin and four targets")
		}
		seen := make(map[[2]byte]bool, len(skill.Items))
		for i, item := range skill.Items {
			cell, ok := arena.Battlefield.Cell(int(item.Row), int(item.Col))
			key := [2]byte{item.Row, item.Col}
			if !ok || seen[key] || (i > 0 && (item.SceneID != 41 || cell.MapElementOccupied && cell.Collision != mapdata.CompetitiveCellBreakable)) {
				return nil, fmt.Errorf("invalid golden prince net cell %d,%d", item.Row, item.Col)
			}
			seen[key] = true
		}
		wave := int(skill.SkillID - game.GoldenPrinceNetWaveBase)
		if !b.ConfirmGoldenPrinceNetWave(reporter, wave, skill.Time, [5]game.NPCSkillItem(skill.Items), now) {
			return nil, nil
		}
		return func() { s.sendJiePrinceNotice(room, id, skill) }, nil
	}
	if skill.SkillID >= game.GoldenPrincePlacementBase && skill.SkillID <= game.GoldenPrincePlacementBase+2 {
		cast := match.GoldenPrinceCast{Skill: match.GoldenPrinceSkill(skill.SkillID - game.GoldenPrincePlacementBase), Tick: skill.Time}
		confirmedTick, ok := b.ResolveGoldenPrincePlacement(reporter, cast, skill.Items, now)
		if !ok {
			return nil, nil
		}
		notice := skill
		notice.SkillID = game.GoldenPrinceCastBase + uint16(cast.Skill)
		if cast.Skill == match.GoldenBlood {
			notice.Items = append(notice.Items, game.NPCSkillItem{SceneID: confirmedTick + 15000})
		}
		return func() { s.sendJiePrinceNotice(room, id, notice) }, nil
	}
	if skill.SkillID == game.GoldenPrinceReady {
		if skill.Time < 2000 || len(skill.Items) != 0 {
			return nil, fmt.Errorf("invalid golden prince ready")
		}
		started := b.StartGoldenPrinceClock(now, skill.Time)
		return func() {
			s.sendJiePrinceNotice(room, id, skill)
			if started {
				s.runGoldenPrinceClock(room, id, b, arena)
			}
		}, nil
	}
	if skill.SkillID == game.GoldenPrinceHeal || skill.SkillID == game.GoldenPrinceConsume {
		if len(skill.Items) != 1 {
			return nil, fmt.Errorf("blood observation requires one cast/cell identity")
		}
		item := skill.Items[0]
		hp, ok := b.ConsumeGoldenPrinceBlood(reporter, skill.Time, item.SceneID, item.Row, item.Col, skill.SkillID == game.GoldenPrinceHeal, now)
		if !ok {
			return nil, nil
		}
		notice := skill
		// SceneID carries the blood cast identity, while the extra state entry
		// carries authoritative HP. Clients never invent a heal on their own.
		notice.Items = append(notice.Items, game.NPCSkillItem{SceneID: uint32(hp)})
		return func() { s.sendJiePrinceNotice(room, id, notice) }, nil
	}
	if len(skill.Items) != 0 {
		return nil, fmt.Errorf("hit observation has unexpected items")
	}
	hp := uint8(skill.SkillID - game.GoldenPrinceHitBase)
	confirmation, ok := b.ConfirmGoldenPrinceHit(reporter, skill.ObjectID, hp, skill.Time, now)
	if !ok {
		confirmed, confirmedTick := b.GoldenPrinceConfirmedState()
		s.log(logEvent{Level: "warn", Event: "golden_prince_hit_rejected", RoomID: fmt.Sprint(room), GameID: id,
			Result: fmt.Sprintf("requested_hp_%d_tick_%d_confirmed_hp_%d_tick_%d", hp, skill.Time, confirmed, confirmedTick)})
		return nil, nil
	}
	confirmed, confirmedTick := confirmation.HP, confirmation.Tick
	s.log(logEvent{Level: "info", Event: "golden_prince_hit_confirmed", RoomID: fmt.Sprint(room), GameID: id,
		Result: fmt.Sprintf("hp_%d_tick_%d_replayed_%t", confirmed, confirmedTick, confirmedTick != skill.Time)})
	notice := game.NPCUseSkillEvent{ObjectID: competitiveBossFirstID, Time: confirmedTick, SkillID: game.GoldenPrinceState, Items: []game.NPCSkillItem{{SceneID: uint32(confirmed)}}}
	cells := shuffledCompetitiveCells(arena.AirborneCells, id^confirmedTick)
	for i, item := range confirmation.Loot {
		notice.Items = append(notice.Items, game.NPCSkillItem{SceneID: item, Row: cells[i].Row, Col: cells[i].Col})
	}
	if b.TeamCoinsDirect() && len(notice.Items) == 2 {
		// Installed native State accepts only HP alone or HP + two slots.
		// Its consumer creates only IDs 82/88; ID 1 is ignored in this control
		// envelope (and remains nonzero for the existing protocol validator).
		notice.Items = append(notice.Items, game.NPCSkillItem{SceneID: 1})
	}
	return func() { s.sendJiePrinceNotice(room, id, notice) }, nil
}
func goldenPrinceCastNotice(id uint32, cast match.GoldenPrinceCast, arena mapdata.CompetitiveMap) game.NPCUseSkillEvent {
	n := game.NPCUseSkillEvent{ObjectID: competitiveBossFirstID, Time: cast.Tick, SkillID: game.GoldenPrinceCastBase + uint16(cast.Skill)}
	var item uint32
	switch cast.Skill {
	case match.GoldenGlue:
		item = 43
	case match.GoldenQuestion:
		item = 0x4b81
	case match.GoldenBlood:
		item = 0x4b80
	}
	if item != 0 {
		for _, c := range shuffledCompetitiveCells(arena.AirborneCells, id^cast.Tick^uint32(cast.Skill))[:5] {
			n.Items = append(n.Items, game.NPCSkillItem{SceneID: item, Row: c.Row, Col: c.Col})
		}
	}
	return n
}

func princeSkillCells(arena mapdata.CompetitiveMap, item uint32) []game.NPCSkillItem {
	var cells []game.NPCSkillItem
	for row := range int(arena.Battlefield.Height) {
		for col := range int(arena.Battlefield.Width) {
			cell, ok := arena.Battlefield.Cell(row, col)
			if ok && (!cell.MapElementOccupied || cell.Collision == mapdata.CompetitiveCellBreakable) {
				cells = append(cells, game.NPCSkillItem{SceneID: item, Row: byte(row), Col: byte(col)})
			}
		}
	}
	return cells
}

func princeSkillCandidates(arena mapdata.CompetitiveMap, item, seed uint32) []game.NPCSkillItem {
	cells := shuffledCompetitiveCells(arena.AirborneCells, seed)
	var items []game.NPCSkillItem
	for _, cell := range cells[:min(len(cells), 64)] {
		items = append(items, game.NPCSkillItem{SceneID: item, Row: cell.Row, Col: cell.Col})
	}
	return items
}

func (s *Server) runGoldenPrinceClock(room uint16, id uint32, b *match.CompetitiveBattle, arena mapdata.CompetitiveMap) {
	s.runBackground(func() {
		timer := time.NewTicker(100 * time.Millisecond)
		defer timer.Stop()
		for {
			select {
			case <-timer.C:
				active, err := s.competitiveBattle(id)
				if err != nil || active != b || b.IsConcluded() {
					return
				}
				casts, warnings := b.PollGoldenPrinceCasts(time.Now())
				s.sendPrinceSkillWarnings(room, id, warnings)
				for _, cast := range casts {
					n := goldenPrinceCastNotice(id, cast, arena)
					if cast.Skill <= match.GoldenBlood {
						n.SkillID = game.GoldenPrincePlacementBase + uint16(cast.Skill)
						if cast.Skill == match.GoldenBlood && cast.First {
							n.SkillID = game.GoldenPrinceFirstBlood
						}
						item := n.Items[0].SceneID
						n.Items = princeSkillCandidates(arena, item, id^cast.Tick^uint32(cast.Skill))
						b.RegisterGoldenPrincePlacement(cast, princeSkillCells(arena, item))
					}
					s.sendJiePrinceNotice(room, id, n)
				}
			case <-s.done:
				return
			}
		}
	})
}
