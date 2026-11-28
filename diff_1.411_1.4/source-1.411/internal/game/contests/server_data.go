package contests

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"reflect"
	"sync"
	"time"

	"qqtang/internal/game/match"
	"qqtang/internal/game/scenedata"
	"qqtang/internal/protocol/game"
)

const ServerDataReplayFormat = "server-data-v1"

// The event ledger is lossless; only the derived schematic pictures are sampled.
// Geometry occurs only at stage boundaries, unchanged battle facts are omitted.
const serverDataFrameInterval = 1000
const serverDataMaximumBytes = 64 * 1024 * 1024
const serverDataMaximumRecords = 500000

type ServerDataGeometry struct {
	MapID         uint32
	MapHash       string
	Width, Height uint16
	Collision     []byte
	Objects       []uint32
}
type ServerDataActor struct {
	ID          uint16
	X, Y        uint16
	Known, Dead bool
}
type ServerDataBubble struct {
	ID          uint32
	PlayerID    uint16
	Row, Column byte
	Power       uint16
}
type serverDataFlame struct {
	Bomb  game.ExplodedBomb
	Until uint32
}

type ServerDataState struct {
	flames    []serverDataFlame
	newFlames bool
	blastWave byte
	Battle    match.AdventureReplaySnapshot
	Geometry  ServerDataGeometry
	Actors    []ServerDataActor
	Bubbles   []ServerDataBubble
	Damage    uint64
}
type ServerDataStage struct {
	MapID             uint32
	MapHash           string
	ExpectedNPCDeaths uint32
}
type ServerDataHeader struct {
	Schema                 int    `json:"schema"`
	ReplayFormat           string `json:"replay_format"`
	SourceFormat           string `json:"source_format"`
	ID                     string `json:"id"`
	UIN, GameID, MapID     uint32
	Kind                   Kind
	RuleVersion            string
	CombatTier             *byte
	CombatHP, CombatPoints uint32
	CombatRole             byte
	StartedAt              time.Time
	BlastWave              byte `json:"blast_wave,omitempty"`
	Game                   game.GameBeginData
	Stages                 []ServerDataStage
	Roster                 []match.AdventureParticipant
}
type ServerDataAttestation struct {
	UIN      uint32 `json:"uin"`
	Sequence uint32 `json:"sequence"`
	Total    uint64 `json:"total"`
	Lost     uint32 `json:"lost"`
}
type ServerDataEnd struct {
	Status                               string
	ElapsedMS, RecordingMS, CurrentMapID uint32
	ClearedStages                        uint16
	Damage                               uint64
	DamageSequence, DamageTick           uint32
	Attested, AuditComplete              bool
}

// Compact keys bound a long solo movement stream without discarding events.
// A changed battle snapshot is a witness of server facts, never client fields.
type ServerDataRecord struct {
	Sequence    uint32                         `json:"s"`
	ElapsedMS   uint32                         `json:"t"`
	Kind        string                         `json:"k"`
	Previous    string                         `json:"p"`
	Value       json.RawMessage                `json:"v"`
	Battle      *match.AdventureReplaySnapshot `json:"b,omitempty"`
	Geometry    *ServerDataGeometry            `json:"g,omitempty"`
	End         *ServerDataEnd                 `json:"end,omitempty"`
	SceneSHA256 string                         `json:"h,omitempty"`
}
type ServerDataArchive struct {
	mu                                  sync.Mutex
	archive                             *Archive
	header                              ServerDataHeader
	state                               ServerDataState
	sequence, elapsed, bytes, lastScene uint32
	previous                            string
	failed, closed                      bool
	summary                             ArchiveSummary
	complete                            bool
	closeError                          error
	pending                             []json.RawMessage
	pendingBytes                        int
}

func ServerDataRoot(root string) string   { return filepath.Join(root, "server-data") }
func digestServerData(data []byte) string { s := sha256.Sum256(data); return hex.EncodeToString(s[:]) }
func validReplaySHA(value string) bool {
	if len(value) != 64 {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}
func (r Result) HasReplayEvidence() bool {
	return r.VideoComplete || r.ServerDataComplete && validReplaySHA(r.ServerDataSHA256)
}
func (r Result) ReplaySHA256() string {
	if r.ServerDataComplete {
		return r.ServerDataSHA256
	}
	return r.ArchiveSHA256
}

func validateServerDataHeader(h ServerDataHeader) error {
	if h.BlastWave > 2 || h.Schema != 1 || h.ReplayFormat != SceneReplayFormat || h.SourceFormat != ServerDataReplayFormat || !ValidID(h.ID) || h.UIN == 0 || h.GameID == 0 || !h.Kind.Valid() || h.StartedAt.IsZero() || h.RuleVersion == "" || h.Game.GameID != h.GameID || h.Game.SpawnSeed == 0 || h.Game.ItemSeed == 0 || len(h.Stages) == 0 || len(h.Stages) > 128 || len(h.Roster) != 1 || h.Roster[0].UIN != h.UIN || h.Roster[0].PlayerID == 0 || len(h.Game.Players) != 1 || h.Game.Players[0].PlayerID != h.Roster[0].PlayerID || h.Game.MapID != h.Stages[0].MapID {
		return fmt.Errorf("server data header identity/seeds/roster incomplete")
	}
	seen := map[uint32]bool{}
	for _, s := range h.Stages {
		if s.MapID == 0 || len(s.MapHash) != 32 || seen[s.MapID] {
			return fmt.Errorf("invalid data route")
		}
		if _, err := hex.DecodeString(s.MapHash); err != nil {
			return fmt.Errorf("invalid route map hash")
		}
		seen[s.MapID] = true
	}
	if string(h.Game.MapHash[:]) != h.Stages[0].MapHash {
		return fmt.Errorf("begin map hash differs from frozen route")
	}
	if h.Kind == LowTier && (h.CombatTier == nil || *h.CombatTier > 40 || h.CombatHP == 0 || h.Game.Players[0].ExtPoint != h.CombatPoints || h.Game.Players[0].RoleID != h.CombatRole) {
		return fmt.Errorf("low-tier start attributes incomplete")
	}
	return nil
}
func NewServerDataArchive(root string, h ServerDataHeader, initial ServerDataState) (*ServerDataArchive, error) {
	h.Schema, h.ReplayFormat, h.SourceFormat = 1, SceneReplayFormat, ServerDataReplayFormat
	if len(h.Roster) == 0 {
		for _, p := range initial.Battle.Players {
			h.Roster = append(h.Roster, p.Participant)
		}
	}
	if err := validateServerDataHeader(h); err != nil {
		return nil, err
	}
	metadata, err := json.Marshal(h)
	if err != nil {
		return nil, err
	}
	archive, err := NewArchive(ServerDataRoot(root), h.ID, metadata)
	if err != nil {
		return nil, err
	}
	a := &ServerDataArchive{archive: archive, header: h}
	if err = a.Record(0, "begin", h.Game, initial, nil); err != nil {
		_, _ = archive.Close(0)
		return nil, err
	}
	return a, nil
}
func dataKindAllowed(kind string) bool {
	switch kind {
	case "begin", "stage", "event", "npc_death", "player_death", "damage", "attestation", "settlement", "terminal", "checkpoint":
		return true
	}
	return false
}
func serverDataNeedsScene(kind string, elapsed, last uint32) bool {
	return kind == "begin" || kind == "stage" || kind == "terminal" || elapsed-last >= serverDataFrameInterval
}
func validateServerDataTransition(h ServerDataHeader, previous, facts ServerDataState, kind string, value []byte, first bool) error {
	b := facts.Battle
	if !dataKindAllowed(kind) || first != (kind == "begin") || b.GameID != h.GameID || b.WireGameID == 0 || b.ItemSeed == 0 || len(b.Players) != len(h.Roster) {
		return fmt.Errorf("data identity or event kind mismatch")
	}
	for i, p := range b.Players {
		if p.Participant != h.Roster[i] {
			return fmt.Errorf("data authenticated roster changed")
		}
	}
	stageIndex := -1
	for i, s := range h.Stages {
		if s.MapID == b.MapID {
			stageIndex = i
			if s.ExpectedNPCDeaths != b.ExpectedNPCDeaths {
				return fmt.Errorf("NPC rule changed")
			}
			break
		}
	}
	if stageIndex < 0 || facts.Geometry.MapID != b.MapID || facts.Geometry.MapHash != h.Stages[stageIndex].MapHash {
		return fmt.Errorf("stage outside frozen route or map hash changed")
	}
	if b.NPCDeaths > b.ExpectedNPCDeaths && b.ExpectedNPCDeaths != 0 {
		return fmt.Errorf("NPC count exceeded rule")
	}
	if first {
		if stageIndex != 0 || b.NPCDeaths != 0 || b.CompletedStages != 0 || b.MapID != h.Game.MapID || b.ItemSeed != h.Game.ItemSeed {
			return fmt.Errorf("data begin is not initial state")
		}
	} else if kind == "stage" {
		if stageIndex == 0 || previous.Battle.MapID != h.Stages[stageIndex-1].MapID || previous.Battle.ExpectedNPCDeaths == 0 || previous.Battle.NPCDeaths != previous.Battle.ExpectedNPCDeaths || b.NPCDeaths != 0 || b.CompletedStages < uint32(stageIndex) {
			return fmt.Errorf("unproven/noncontiguous stage transition")
		}
	} else if b.MapID != previous.Battle.MapID || b.ItemSeed != previous.Battle.ItemSeed || b.WireGameID != previous.Battle.WireGameID || b.ExpectedNPCDeaths != previous.Battle.ExpectedNPCDeaths || b.Difficulty != previous.Battle.Difficulty || b.NPCDeaths < previous.Battle.NPCDeaths || b.CompletedStages < previous.Battle.CompletedStages {
		return fmt.Errorf("unrecorded stage change/regression")
	}
	if !first && b.Difficulty != previous.Battle.Difficulty {
		return fmt.Errorf("data difficulty changed after start")
	}
	if !first && kind != "stage" {
		want := previous.Battle.NPCDeaths
		if kind == "npc_death" {
			want++
		}
		if b.NPCDeaths != want {
			return fmt.Errorf("NPC progress not bound to accepted death events")
		}
	}
	if kind == "begin" || kind == "stage" {
		var start game.GameBeginData
		if json.Unmarshal(value, &start) != nil || start.GameID != b.WireGameID || start.MapID != b.MapID || start.ItemSeed != b.ItemSeed || start.SpawnSeed == 0 || string(start.MapHash[:]) != h.Stages[stageIndex].MapHash || len(start.Players) != 1 || start.Players[0].PlayerID != h.Roster[0].PlayerID {
			return fmt.Errorf("stage seed/map/roster binding missing")
		}
		if h.Kind == LowTier && (start.Players[0].RoleID != h.CombatRole || start.Players[0].ExtPoint != h.CombatPoints) {
			return fmt.Errorf("low-tier stage changed frozen role/points")
		}
	}
	if kind == "event" {
		var event game.GameEvent
		if json.Unmarshal(value, &event) != nil || event.UIN != h.UIN || len(event.Body) > 16384 {
			return fmt.Errorf("unauthenticated accepted event")
		}
	}
	return nil
}
func (a *ServerDataArchive) Record(elapsed uint32, kind string, value any, facts ServerDataState, end *ServerDataEnd) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if kind == "terminal" {
		return fmt.Errorf("terminal is reserved for Close")
	}
	return a.recordLocked(elapsed, kind, value, facts, end)
}
func (a *ServerDataArchive) recordLocked(elapsed uint32, kind string, value any, facts ServerDataState, end *ServerDataEnd) error {
	if a.closed {
		return fmt.Errorf("data archive sealed")
	}
	if a.failed || a.sequence >= serverDataMaximumRecords || elapsed < a.elapsed || elapsed > 4*60*60*1000 {
		a.failed = true
		return fmt.Errorf("data timeline/capacity invalid")
	}
	payload, err := json.Marshal(value)
	if err != nil {
		a.failed = true
		return err
	}
	if err = validateServerDataTransition(a.header, a.state, facts, kind, payload, a.sequence == 0); err != nil {
		a.failed = true
		return err
	}
	state, err := reduceServerData(a.state, facts, kind, payload, elapsed, a.header.BlastWave)
	if err != nil {
		a.failed = true
		return err
	}
	record := ServerDataRecord{Sequence: a.sequence + 1, ElapsedMS: elapsed, Kind: kind, Previous: a.previous, Value: payload, End: end}
	if a.sequence == 0 || !reflect.DeepEqual(a.state.Battle, state.Battle) {
		record.Battle = &state.Battle
	}
	if kind == "begin" || kind == "stage" {
		record.Geometry = &facts.Geometry
	}
	var scene []byte
	if serverDataNeedsScene(kind, elapsed, a.lastScene) || state.newFlames {
		scene, err = renderServerData(state, record.Sequence)
		if err != nil {
			a.failed = true
			return err
		}
		record.SceneSHA256 = digestServerData(scene)
	}
	encoded, err := json.Marshal(record)
	if err != nil || len(encoded) > maximumRecordBytes {
		a.failed = true
		return fmt.Errorf("bounded data archive capacity exceeded")
	}
	a.pending = append(a.pending, json.RawMessage(encoded))
	a.pendingBytes += len(encoded) + 1
	if len(scene) > 0 || len(a.pending) >= 128 || a.pendingBytes >= serverDataBatchRawLimit {
		batch, batchErr := encodeServerDataBatch(a.pending)
		cost := uint64(len(batch) + len(scene) + 26)
		if batchErr != nil || uint64(a.bytes)+cost > serverDataMaximumBytes-256*1024 {
			a.failed = true
			return fmt.Errorf("bounded data event batch capacity exceeded: %v", batchErr)
		}
		err = a.archive.Event(elapsed, batch)
		if err == nil && len(scene) > 0 {
			err = a.archive.Scene(elapsed, scene, nil)
		}
		a.bytes += uint32(cost)
		a.pending, a.pendingBytes = nil, 0
	}
	if err != nil {
		a.failed = true
		return err
	}
	a.previous, a.sequence, a.elapsed, a.state = digestServerData(encoded), record.Sequence, elapsed, state
	if len(scene) > 0 {
		a.lastScene = elapsed
	}
	return nil
}
func (a *ServerDataArchive) Close(elapsed uint32, end ServerDataEnd, facts ServerDataState) (ArchiveSummary, bool, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return a.summary, a.complete, a.closeError
	}
	recordErr := a.recordLocked(elapsed, "terminal", end, facts, &end)
	a.closed = true
	a.summary, a.closeError = a.archive.Close(elapsed)
	if recordErr != nil {
		a.closeError = recordErr
	}
	if a.closeError != nil {
		return a.summary, false, a.closeError
	}
	result := Result{ID: a.header.ID, UIN: a.header.UIN, Kind: a.header.Kind, MapID: a.header.MapID, StartedAt: a.header.StartedAt, RuleVersion: a.header.RuleVersion, CombatTier: a.header.CombatTier, CombatHP: a.header.CombatHP, CombatPoints: a.header.CombatPoints, CombatRole: a.header.CombatRole, Status: end.Status, ElapsedMS: end.ElapsedMS, RecordingMS: end.RecordingMS, CurrentMapID: end.CurrentMapID, ClearedStages: end.ClearedStages, Damage: end.Damage, InformationComplete: end.AuditComplete, ServerDataComplete: true, ServerDataSHA256: a.summary.SHA256}
	replay, err := OpenServerDataReplayContext(context.Background(), filepath.Dir(filepath.Dir(a.archive.path)), result)
	if err != nil {
		a.closeError = err
		return a.summary, false, err
	}
	_ = replay.Close()
	a.complete = true
	return a.summary, true, nil
}
func (r *Replay) ServerDataFormat() bool {
	var source struct {
		Source string `json:"source_format"`
	}
	return json.Unmarshal(r.Metadata, &source) == nil && source.Source == ServerDataReplayFormat
}

// Check the public file independently: outer digest, source identity,
// contiguous accepted event chain, each sampled picture, and final audit.
func OpenServerDataReplayContext(ctx context.Context, root string, expected Result) (*Replay, error) {
	if !expected.ServerDataComplete || !expected.InformationComplete || !validReplaySHA(expected.ServerDataSHA256) {
		return nil, fmt.Errorf("server data incomplete")
	}
	r, err := OpenReplayContext(ctx, ServerDataRoot(root), expected.ID, expected.ServerDataSHA256)
	if err != nil {
		return nil, err
	}
	fail := func(e error) (*Replay, error) { _ = r.Close(); return nil, e }
	var h ServerDataHeader
	if !r.SceneFormat() || json.Unmarshal(r.Metadata, &h) != nil || validateServerDataHeader(h) != nil || h.ID != expected.ID || h.UIN != expected.UIN || h.Kind != expected.Kind || h.MapID != expected.MapID || h.RuleVersion != expected.RuleVersion || !h.StartedAt.Equal(expected.StartedAt) {
		return fail(fmt.Errorf("data header differs from result"))
	}
	if h.Kind == LowTier && (!reflect.DeepEqual(h.CombatTier, expected.CombatTier) || h.CombatHP != expected.CombatHP || h.CombatPoints != expected.CombatPoints || h.CombatRole != expected.CombatRole) {
		return fail(fmt.Errorf("low-tier score attributes differ from frozen start"))
	}
	if _, err = r.File.Seek(int64(len(sceneArchiveMagic)), io.SeekStart); err != nil {
		return fail(err)
	}
	var state ServerDataState
	var sequence, elapsed, damageSeq, damageTick, lastScene, frames, events uint32
	var damage uint64
	damagePrefixes := []uint64{0}
	previous, pendingScene, pendingRaw := "", "", ""
	var terminal *ServerDataEnd
	var attestation *ServerDataAttestation
	finished := false
	for {
		if err = ctx.Err(); err != nil {
			return fail(err)
		}
		var outer [13]byte
		if _, err = io.ReadFull(r.File, outer[:]); err == io.EOF {
			break
		} else if err != nil {
			return fail(err)
		}
		size := binary.BigEndian.Uint32(outer[9:13])
		outerTime := binary.BigEndian.Uint32(outer[1:5])
		if size > uint32(archiveRecordLimit(true, outer[0])) {
			return fail(fmt.Errorf("data record exceeds bounds"))
		}
		payload := make([]byte, size)
		if _, err = io.ReadFull(r.File, payload); err != nil {
			return fail(err)
		}
		if finished {
			return fail(fmt.Errorf("records after data trailer"))
		}
		switch outer[0] {
		case 'M':
			if sequence != 0 || events != 0 || outerTime != 0 {
				return fail(fmt.Errorf("late data metadata"))
			}
		case 'E':
			records, batchErr := decodeServerDataBatch(payload)
			if batchErr != nil {
				return fail(batchErr)
			}
			for _, payload := range records {
				var record ServerDataRecord
				if pendingScene != "" || terminal != nil || json.Unmarshal(payload, &record) != nil || record.Sequence != sequence+1 || record.Previous != previous || record.ElapsedMS < elapsed || record.ElapsedMS > outerTime || record.ElapsedMS > 4*60*60*1000 || record.Sequence > serverDataMaximumRecords {
					return fail(fmt.Errorf("data event chain/timeline broken"))
				}
				facts := state
				if record.Battle != nil {
					facts.Battle = *record.Battle
				}
				if record.Geometry != nil {
					facts.Geometry = *record.Geometry
				}
				if (record.Geometry != nil) != (record.Kind == "begin" || record.Kind == "stage") {
					return fail(fmt.Errorf("unexpected/missing stage geometry"))
				}
				if sequence == 0 && (record.ElapsedMS != 0 || record.Battle == nil) {
					return fail(fmt.Errorf("data begin missing"))
				}
				if err = validateServerDataTransition(h, state, facts, record.Kind, record.Value, sequence == 0); err != nil {
					return fail(err)
				}
				next, reduceErr := reduceServerData(state, facts, record.Kind, record.Value, record.ElapsedMS, h.BlastWave)
				if reduceErr != nil {
					return fail(reduceErr)
				}
				needsScene := serverDataNeedsScene(record.Kind, record.ElapsedMS, lastScene) || next.newFlames
				if needsScene != (record.SceneSHA256 != "") {
					return fail(fmt.Errorf("data snapshot sampling/terminal missing"))
				}
				if needsScene {
					scene, renderErr := renderServerDataRaw(next, record.Sequence)
					if renderErr != nil || !validReplaySHA(record.SceneSHA256) {
						return fail(fmt.Errorf("data picture differs from accepted state"))
					}
					pendingScene = record.SceneSHA256
					pendingRaw = digestServerData(scene)
					lastScene = record.ElapsedMS
				}
				if record.Kind == "damage" {
					var hit struct {
						Sequence uint32 `json:"sequence"`
						Tick     uint32 `json:"tick_ms"`
						Damage   uint32 `json:"damage"`
					}
					if json.Unmarshal(record.Value, &hit) != nil || h.Kind != Damage || hit.Sequence != damageSeq+1 || hit.Tick < damageTick || hit.Tick > 300000 || hit.Damage == 0 || hit.Damage > 10000000 {
						return fail(fmt.Errorf("damage stream incomplete"))
					}
					damageSeq, damageTick = hit.Sequence, hit.Tick
					damage += uint64(hit.Damage)
					damagePrefixes = append(damagePrefixes, damage)
					attestation = nil
				}
				if record.Kind == "attestation" {
					var a ServerDataAttestation
					if json.Unmarshal(record.Value, &a) != nil || a.UIN != h.UIN || a.Sequence > damageSeq || a.Total != damagePrefixes[a.Sequence] || a.Lost != 0 {
						return fail(fmt.Errorf("data attestation differs from exact hits"))
					}
					// Preserve delayed exact prefixes in the lossless journal, but
					// only the newest exact summary can certify the terminal state.
					if a.Sequence == damageSeq {
						attestation = &a
					}
				}
				if record.Kind == "terminal" {
					terminal = record.End
					var payloadEnd ServerDataEnd
					if terminal == nil || json.Unmarshal(record.Value, &payloadEnd) != nil || payloadEnd != *terminal {
						return fail(fmt.Errorf("data terminal missing/unbound"))
					}
				} else if record.End != nil {
					return fail(fmt.Errorf("unexpected terminal claim"))
				}
				previous, sequence, elapsed, state = digestServerData(payload), record.Sequence, record.ElapsedMS, next
			}
			if elapsed != outerTime {
				return fail(fmt.Errorf("batch outer time differs from last event"))
			}
			events++
		case 'S':
			if pendingScene == "" || outerTime != elapsed || digestServerData(payload) != pendingScene {
				return fail(fmt.Errorf("unbound data picture/time"))
			}
			raw, inflateErr := scenedata.Inflate(payload, scenedata.MaxFrame)
			if inflateErr != nil || digestServerData(raw) != pendingRaw {
				return fail(fmt.Errorf("data drawing does not reconstruct accepted state"))
			}
			// render digest also binds the internal QSC2 sequence to its preceding E.
			pendingScene = ""
			pendingRaw = ""
			frames++
		case 'Z':
			var summary ArchiveSummary
			if pendingScene != "" || terminal == nil || outerTime != elapsed || json.Unmarshal(payload, &summary) != nil || summary.Events != events || summary.Frames != frames || summary.FirstFrameMS != 0 || summary.LastFrameMS != elapsed {
				return fail(fmt.Errorf("data trailer counts/time/terminal differ"))
			}
			finished = true
		default:
			return fail(fmt.Errorf("unsupported record in server data"))
		}
	}
	if !finished || terminal == nil || pendingScene != "" || sequence < 2 || !terminal.AuditComplete || terminal.Status != expected.Status || terminal.ElapsedMS != expected.ElapsedMS || terminal.RecordingMS != expected.RecordingMS || elapsed != terminal.RecordingMS || terminal.CurrentMapID != expected.CurrentMapID || terminal.ClearedStages != expected.ClearedStages || terminal.Damage != expected.Damage || state.Damage != expected.Damage {
		return fail(fmt.Errorf("data terminal/audit differs from result"))
	}
	switch terminal.Status {
	case "cleared", "failed", "quit", "timeout", "interrupted":
	default:
		return fail(fmt.Errorf("unsupported data outcome"))
	}
	if state.Battle.MapID != terminal.CurrentMapID || terminal.ElapsedMS > terminal.RecordingMS+1000 {
		return fail(fmt.Errorf("data final map/clock differs"))
	}
	if h.Kind == Damage && (attestation == nil || !terminal.Attested || damageSeq == 0 || terminal.DamageSequence != damageSeq || terminal.DamageTick != damageTick || damage != terminal.Damage || terminal.ElapsedMS > 300000) {
		return fail(fmt.Errorf("final damage certification absent"))
	}
	if (h.Kind == Speedrun || h.Kind == LowTier) && terminal.Status == "cleared" && (state.Battle.MapID != h.Stages[len(h.Stages)-1].MapID || state.Battle.ExpectedNPCDeaths == 0 || state.Battle.NPCDeaths != state.Battle.ExpectedNPCDeaths || terminal.ClearedStages != uint16(len(h.Stages))) {
		return fail(fmt.Errorf("route completion unproven"))
	}
	return r, nil
}
