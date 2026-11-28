package probe

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"

	"qqtang/internal/game/contests"
	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
)

// Callers hold only the per-run mutex; no global room/store mutex is held
// during sidecar writes. Geometry is read once per stage and then reused.
func (server *Server) contestServerDataFacts(r *contestRuntime) (contests.ServerDataState, error) {
	snapshot := r.battle.ReplaySnapshot()
	geometry, ok := r.dataGeometry[snapshot.MapID]
	if !ok {
		if server.mapCatalog == nil {
			return contests.ServerDataState{}, fmt.Errorf("data replay map catalog unavailable")
		}
		stage, found := server.mapCatalog.Map(snapshot.MapID)
		if !found {
			return contests.ServerDataState{}, fmt.Errorf("data replay stage %d unavailable", snapshot.MapID)
		}
		field, err := mapdata.AdventureReplayGeometry(server.config.ClientRoot, stage)
		if err != nil {
			return contests.ServerDataState{}, err
		}
		geometry = contests.ServerDataGeometry{MapID: stage.ID, MapHash: string(stage.MapHash[:]), Width: field.Width, Height: field.Height}
		for _, cell := range field.Cells {
			geometry.Collision = append(geometry.Collision, byte(cell.Collision))
			geometry.Objects = append(geometry.Objects, cell.MapElementID)
		}
		if r.dataGeometry == nil {
			r.dataGeometry = map[uint32]contests.ServerDataGeometry{}
		}
		r.dataGeometry[snapshot.MapID] = geometry
	}
	return contests.ServerDataState{Battle: snapshot, Geometry: geometry, Damage: r.result.Damage}, nil
}

// NPC IDs may name a reusable kind, so deduplicate the entire accepted death
// observation, scoped to the server's immutable battle/stage/seed identity.
// Ordinary adventure is untouched; only an authenticated solo contest uses it.
func (server *Server) reserveContestNPCDeath(session *connectionSession, battle *match.AdventureBattle, packet []byte, death game.PlayerDeathEvent) (bool, func(bool)) {
	r := server.contest(session.CurrentGameID)
	if r == nil {
		return true, func(bool) {}
	}
	if r.owner != session || r.uin != session.UIN || r.battle != battle {
		return false, func(bool) {}
	}
	snapshot := battle.ReplaySnapshot()
	inspection, parseErr := game.InspectLocalPacket(packet)
	if parseErr != nil {
		return false, func(bool) {}
	}
	event, parseErr := game.ParseGameEventPayload(inspection.Payload)
	if parseErr != nil || event.UIN != r.uin {
		return false, func(bool) {}
	}
	encoded, _ := json.Marshal(struct {
		Outer        uint32
		Inner, Route uint16
		Event        game.GameEvent
		Death        game.PlayerDeathEvent
	}{inspection.OuterSequence, inspection.InnerSequence, inspection.RouteSequence, event, death})
	key := fmt.Sprintf("%d/%d/%x", snapshot.MapID, snapshot.ItemSeed, sha256.Sum256(encoded))
	r.mu.Lock()
	if r.finished || r.finishSnapshot != nil || r.acceptedNPCDeaths[key] {
		r.mu.Unlock()
		return false, func(bool) {}
	}
	if r.acceptedNPCDeaths == nil {
		r.acceptedNPCDeaths = map[string]bool{}
	}
	r.acceptedNPCDeaths[key] = true
	r.mu.Unlock()
	return true, func(accepted bool) {
		if !accepted {
			r.mu.Lock()
			delete(r.acceptedNPCDeaths, key)
			r.mu.Unlock()
		}
	}
}

func (server *Server) startContestServerData(r *contestRuntime, data game.GameBeginData) {
	var blastWave byte
	if len(data.Players) == 1 {
		blastWave = data.ServerBlastWaves[data.Players[0].PlayerID]
	}
	facts, err := server.contestServerDataFacts(r)
	if err != nil {
		r.dataFailed = true
		r.dataError = err.Error()
		return
	}
	var stages []contests.ServerDataStage
	for current := data.MapID; len(stages) < 128; {
		stage, ok := server.mapCatalog.Map(current)
		if !ok {
			r.dataFailed = true
			return
		}
		rule, ok := server.adventureStageRule(current)
		if !ok {
			r.dataFailed = true
			return
		}
		stages = append(stages, contests.ServerDataStage{MapID: current, MapHash: string(stage.MapHash[:]), ExpectedNPCDeaths: rule.ExpectedNPCDeaths})
		if r.kind == contests.Damage {
			break
		}
		next, ok := server.mapCatalog.Next(current)
		if !ok {
			break
		}
		current = next.ID
	}
	header := contests.ServerDataHeader{ID: r.id, UIN: r.uin, GameID: r.gameID, MapID: r.mapID, Kind: r.kind, RuleVersion: contests.CurrentRuleVersion, StartedAt: r.result.StartedAt, Game: data, Stages: stages, CombatTier: r.result.CombatTier, CombatHP: r.result.CombatHP, CombatPoints: r.result.CombatPoints, CombatRole: r.result.CombatRole, BlastWave: blastWave}
	r.serverData, err = contests.NewServerDataArchive(server.playerStore.ContestArchiveRoot(), header, facts)
	if err != nil {
		r.dataFailed = true
		r.dataError = err.Error()
	}
}

func (server *Server) closeContestServerData(r *contestRuntime, status string, elapsed, recordingMS uint32) (contests.ArchiveSummary, bool, error) {
	if r.serverData == nil {
		return contests.ArchiveSummary{}, false, fmt.Errorf("data recorder unavailable")
	}
	facts, err := server.contestServerDataFacts(r)
	if err != nil {
		// Seal partial evidence even when a changed/missing stage prevents a
		// fresh snapshot; a failed recorder must not leak its descriptor.
		return r.serverData.Close(recordingMS, contests.ServerDataEnd{}, contests.ServerDataState{})
	}
	end := contests.ServerDataEnd{Status: status, ElapsedMS: elapsed, RecordingMS: recordingMS, CurrentMapID: r.result.CurrentMapID, ClearedStages: r.result.ClearedStages, Damage: r.result.Damage, DamageSequence: r.damageSequence, DamageTick: r.damageTick, Attested: r.attested, AuditComplete: r.complete && !r.dataFailed && (r.kind != contests.Damage || r.attested)}
	return r.serverData.Close(recordingMS, end, facts)
}

func (server *Server) contestServerDataRecord(r *contestRuntime, kind string, value any) {
	if r.serverData == nil || r.dataFailed {
		return
	}
	facts, err := server.contestServerDataFacts(r)
	if err == nil {
		err = r.serverData.Record(r.recordingElapsed(), kind, value, facts, nil)
	}
	if err != nil {
		r.dataFailed = true
		r.dataError = err.Error()
	}
}
