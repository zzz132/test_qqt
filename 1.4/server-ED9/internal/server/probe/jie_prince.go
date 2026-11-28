package probe

import (
	"fmt"
	"time"

	"qqtang/internal/clientdata/sceneelement"
	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
)

const jiePrinceSmokeSide = 10

func (s *Server) jiePrinceMapData(mapID uint32) (mapdata.CompetitiveMap, error) {
	if s.mapCatalog != nil {
		if m, ok := s.mapCatalog.CompetitiveMap(mapID); ok && len(m.AirborneCells) >= 27 &&
			m.Battlefield.Width >= jiePrinceSmokeSide && m.Battlefield.Height >= jiePrinceSmokeSide {
			return m, nil
		}
	}
	return mapdata.CompetitiveMap{}, fmt.Errorf("Jie Prince map %d is missing verified battlefield geometry or drop cells", mapID)
}

func (s *Server) prepareJiePrinceObservation(session *connectionSession, skill game.NPCUseSkillEvent) (func(), error) {
	if err := s.validateMatchInputConnection(session); err != nil {
		return nil, err
	}
	room, id, reporter := session.RoomID, session.CurrentGameID, session.Profile.PlayerID
	battle, err := s.competitiveBattle(id)
	if err != nil {
		return nil, err
	}
	if battle.BossID() != "jie_prince" ||
		uint32(skill.PosX)|uint32(skill.PosY)<<16 != id {
		return nil, fmt.Errorf("Jie Prince observation outside the current encounter")
	}
	now := time.Now()
	if skill.SkillID >= game.JiePrinceRewardBase && skill.SkillID < game.JiePrinceRewardBase+game.JiePrinceRewardCount {
		index := skill.SkillID - game.JiePrinceRewardBase
		arena, err := s.jiePrinceMapData(battle.MapID())
		if err != nil {
			return nil, err
		}
		used := make(map[mapdata.CompetitiveCell]bool, len(skill.Items))
		for _, item := range skill.Items {
			cell := mapdata.CompetitiveCell{Row: item.Row, Col: item.Col}
			if _, ok := arena.Battlefield.Cell(int(cell.Row), int(cell.Col)); !ok || used[cell] {
				return nil, fmt.Errorf("invalid Jie Prince reward cell %d,%d", cell.Row, cell.Col)
			}
			used[cell] = true
		}
		if skill.ObjectID != competitiveBossFirstID {
			return nil, nil
		}
		items := battle.ConfirmJiePrinceRewards(reporter, index, skill.Time, skill.Items)
		if len(items) == 0 {
			return nil, nil
		}
		skill.Items = items
		skill.SkillID = game.JiePrinceHitLootBase + index
		if index == 0 {
			skill.SkillID = game.JiePrinceVictoryLoot
		}
		return func() {
			s.sendJiePrinceNotice(room, id, skill)
			if index == 0 {
				drops := make([]game.GameItem, 0, len(items))
				for _, item := range items {
					drops = append(drops, game.GameItem{ItemID: item.SceneID, Row: item.Row, Col: item.Col})
				}
				s.sendPrinceEquipmentCandidates(room, id, skill.Time, battle, drops)
			}
		}, nil
	}
	if skill.SkillID >= game.JiePrincePlacementBase && skill.SkillID < game.JiePrincePlacementBase+game.JiePrincePlacementCount {
		index := skill.SkillID - game.JiePrincePlacementBase
		if skill.ObjectID != competitiveBossFirstID || !battle.ResolveJiePrincePlacement(reporter, int(index), skill.Time, skill.Items, now) {
			return nil, nil
		}
		skill.SkillID = game.JiePrincePlacedBase + index
		return func() { s.sendJiePrinceNotice(room, id, skill) }, nil
	}
	if len(skill.Items) != 0 {
		return nil, fmt.Errorf("Jie Prince observation has unexpected items")
	}
	if skill.SkillID == game.JiePrinceTrapped || skill.SkillID == game.JiePrinceReleased {
		if skill.ObjectID != reporter || !battle.HasParticipant(reporter) {
			return nil, fmt.Errorf("Jie Prince trap state must describe the reporting participant")
		}
		battle.RecordJiePrinceTrapState(reporter, skill.Time, skill.SkillID == game.JiePrinceTrapped)
		return nil, nil
	}
	if skill.ObjectID != competitiveBossFirstID || !battle.IsArbitrator(reporter) {
		return nil, fmt.Errorf("Jie Prince observation outside the current arbitrator's encounter")
	}
	arena, err := s.jiePrinceMapData(battle.MapID())
	if err != nil {
		return nil, err
	}
	if skill.SkillID == game.JiePrinceReady {
		if skill.Time < 2000 {
			return nil, fmt.Errorf("Jie Prince Ready/Go has not ended")
		}
		started := battle.StartJiePrinceClock(now, skill.Time)
		return func() {
			s.sendJiePrinceNotice(room, id, skill)
			if started {
				s.runJiePrinceClock(room, id, battle, now, skill.Time, arena)
			}
		}, nil
	}
	hp := uint8(skill.SkillID - game.JiePrinceHitBase)
	if !battle.RecordJiePrinceHit(reporter, skill.ObjectID, hp, skill.Time, now) {
		return nil, nil
	}
	xp, coin := uint32(sceneelement.Experience50), uint32(sceneelement.SugarCoin100)
	drops := []uint32{xp, coin}
	if battle.TeamCoinsDirect() {
		drops = drops[:1]
	}
	if err := battle.RecordBossSceneDrops(skill.ObjectID, drops); err != nil {
		return nil, err
	}
	cells := shuffledCompetitiveCells(arena.AirborneCells, id^skill.Time^uint32(hp))
	notice := game.NPCUseSkillEvent{ObjectID: skill.ObjectID, Time: skill.Time, SkillID: game.JiePrinceRewardBase + uint16(hp),
		Items: []game.NPCSkillItem{
			{SceneID: xp, Row: cells[0].Row, Col: cells[0].Col},
			{SceneID: coin, Row: cells[1].Row, Col: cells[1].Col},
		},
	}
	if battle.TeamCoinsDirect() {
		// Installed native hit-loot requires two legal reward IDs. Bypass the
		// owner cell-selection offer (which would relocate the suppressed slot).
		// place() rejects this out-of-board slot before calling createItem; the
		// valid XP slot and the existing HP/guard transition still run normally.
		notice.SkillID = game.JiePrinceHitLootBase + uint16(hp)
		notice.Items[1].Row, notice.Items[1].Col = 255, 255
		return func() { s.sendJiePrinceNotice(room, id, notice) }, nil
	}
	notice.Items = battle.OfferJiePrinceRewards(uint16(hp), notice.Time, notice.Items)
	if len(notice.Items) == 0 {
		return nil, nil
	}
	return func() { s.sendJiePrinceNotice(room, id, notice) }, nil
}

func (s *Server) sendJiePrinceNotice(room uint16, id uint32, notice game.NPCUseSkillEvent) {
	// The native envelope has a room ID, but no round ID. Bind these custom
	// control notices to the original scene before handing them to the sender.
	notice.PosX, notice.PosY = uint16(id), uint16(id>>16)
	body, err := notice.MarshalNetworkBinary()
	if err != nil {
		s.log(logEvent{Level: "error", Event: "jie_prince_notice_encode_failed", ErrorContext: err.Error()})
		return
	}
	sequence := s.nextGameDataSequence()
	for _, member := range s.liveRoomMatchSessions(room, id) {
		epoch, uin := member.udpRendezvousRoomEpoch.Load(), member.liveUIN.Load()
		packet, err := game.BuildLocalGameEventPushForRecipient(member.packetTemplate(), room, sequence, game.NotifyNPCUseSkill, body)
		if err != nil {
			s.log(logEvent{Level: "error", Event: "jie_prince_notice_build_failed", ConnectionID: member.connectionID, ErrorContext: err.Error()})
			continue
		}
		s.enqueueTCPIfCurrent(member.connection, member.connectionID, member.localAddress, member.remoteAddress,
			packet, "qqt_jie_prince_notice", func() bool {
				_, activeErr := s.competitiveBattle(id)
				return activeErr == nil && member.liveRoomID.Load() == uint32(room) &&
					member.udpRendezvousRoomEpoch.Load() == epoch && member.liveUIN.Load() == uin
			})
	}
}

func (s *Server) sendPrinceSkillWarnings(room uint16, id uint32, warnings []game.NPCUseSkillEvent) {
	for _, warning := range warnings {
		warning.ObjectID = competitiveBossFirstID
		s.sendJiePrinceNotice(room, id, warning)
	}
}

func (s *Server) runJiePrinceClock(room uint16, id uint32, battle *match.CompetitiveBattle, started time.Time, tick uint32, arena mapdata.CompetitiveMap) {
	s.runBackground(func() {
		timer := time.NewTicker(100 * time.Millisecond)
		defer timer.Stop()
		for {
			select {
			case <-timer.C:
				active, err := s.competitiveBattle(id)
				if err != nil || active != battle || battle.IsConcluded() {
					return
				}
				now := time.Now()
				elapsed := tick + uint32(now.Sub(started)/time.Millisecond)
				casts, warnings := battle.PollJiePrinceCasts(now)
				s.sendPrinceSkillWarnings(room, id, warnings)
				sendPlacement := func(index uint16, item, seed uint32) {
					battle.RegisterJiePrincePlacement(int(index), elapsed, princeSkillCells(arena, item), now)
					s.sendJiePrinceNotice(room, id, game.NPCUseSkillEvent{
						ObjectID: competitiveBossFirstID, Time: elapsed, SkillID: game.JiePrincePlacementBase + index,
						Items: princeSkillCandidates(arena, item, seed),
					})
				}
				for _, cast := range casts {
					notice := jiePrinceCastNotice(id, elapsed, cast, arena)
					seed := id ^ elapsed ^ uint32(cast.Skill)
					switch cast.Skill {
					case match.JiePrinceGlueVolley:
						sendPlacement(0, 43, seed)
					case match.JiePrinceGlueLock, match.JiePrinceBubbleLock:
						item := notice.Items[0].SceneID
						notice.Items = nil
						s.sendJiePrinceNotice(room, id, notice)
						sendPlacement(1+uint16(cast.Skill-match.JiePrinceGlueLock), item, seed)
						if cast.EarlyForks {
							sendPlacement(3, 24, seed^uint32(game.JiePrinceEarlyForks))
						}
					default:
						s.sendJiePrinceNotice(room, id, notice)
					}
				}
			case <-s.done:
				return
			}
		}
	})
}

func jiePrinceCastNotice(id, tick uint32, cast match.JiePrinceCast, arena mapdata.CompetitiveMap) game.NPCUseSkillEvent {
	notice := game.NPCUseSkillEvent{ObjectID: competitiveBossFirstID, Time: tick, SkillID: game.JiePrinceCastBase + uint16(cast.Skill)}
	if cast.TargetID != 0 {
		notice.ObjectID = cast.TargetID
	}
	var item uint32
	var count int
	seed := id ^ tick ^ uint32(cast.Skill)
	switch cast.Skill {
	case match.JiePrinceGlueVolley:
		item, count = 43, 5
	case match.JiePrinceSmoke:
		top := byte(nextAirborneRandom(&seed) % uint32(arena.Battlefield.Height-jiePrinceSmokeSide+1))
		left := byte(nextAirborneRandom(&seed) % uint32(arena.Battlefield.Width-jiePrinceSmokeSide+1))
		// The smoke notice carries only the upper-left corner of the square.
		notice.Items = []game.NPCSkillItem{{SceneID: 1, Row: top, Col: left}}
	case match.JiePrinceGlueLock:
		item, count = 42, 5
	case match.JiePrinceBubbleLock:
		item, count = 24, 1
	}
	if count != 0 {
		for _, cell := range shuffledCompetitiveCells(arena.AirborneCells, seed)[:count] {
			notice.Items = append(notice.Items, game.NPCSkillItem{SceneID: item, Row: cell.Row, Col: cell.Col})
		}
	}
	return notice
}

func jiePrinceEarlyForksNotice(id, tick uint32, arena mapdata.CompetitiveMap) game.NPCUseSkillEvent {
	notice := game.NPCUseSkillEvent{ObjectID: competitiveBossFirstID, Time: tick, SkillID: game.JiePrinceEarlyForks}
	// The first five cells in this shuffle are the slow lock's banana skins.
	cells := shuffledCompetitiveCells(arena.AirborneCells, id^tick^uint32(match.JiePrinceGlueLock))
	for _, cell := range cells[5:7] {
		notice.Items = append(notice.Items, game.NPCSkillItem{SceneID: 24, Row: cell.Row, Col: cell.Col})
	}
	return notice
}
