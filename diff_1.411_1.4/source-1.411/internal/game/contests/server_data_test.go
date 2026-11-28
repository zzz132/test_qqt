package contests

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	"qqtang/internal/game/scenedata"
	"qqtang/internal/protocol/game"
)

func serverDataFixture(t *testing.T, kind Kind) (ServerDataHeader, ServerDataState) {
	t.Helper()
	hash := "0123456789ABCDEF0123456789ABCDEF"
	p := match.AdventureParticipant{UIN: 2, PlayerID: 2, RoleID: 1, TeamID: 1}
	h := ServerDataHeader{ID: "0123456789abcdef0123456789abcdef", UIN: 2, GameID: 99, MapID: 1650, Kind: kind, RuleVersion: CurrentRuleVersion, StartedAt: time.Date(2026, 10, 21, 1, 0, 0, 0, time.UTC), Game: game.GameBeginData{GameID: 99, MapID: 1650, ItemSeed: 42, SpawnSeed: 41, Players: []game.PlayerGameInfo{{PlayerID: 2, RoleID: 1}}}, Stages: []ServerDataStage{{1650, hash, 1}}, Roster: []match.AdventureParticipant{p}}
	copy(h.Game.MapHash[:], hash)
	state := ServerDataState{Battle: match.AdventureReplaySnapshot{GameID: 99, WireGameID: 99, MapID: 1650, ItemSeed: 42, ExpectedNPCDeaths: 1, Players: []match.AdventureReplayPlayer{{Participant: p, Alive: true, Collected: map[uint32]uint32{}}}}, Geometry: ServerDataGeometry{MapID: 1650, MapHash: hash, Width: 15, Height: 13, Collision: make([]byte, 195), Objects: make([]uint32, 195)}}
	for i := range state.Geometry.Collision {
		if i%4 == 0 {
			state.Geometry.Collision[i] = 2
		} else if i%3 == 0 {
			state.Geometry.Collision[i] = 1
		}
	}
	if kind == LowTier {
		tier := byte(4)
		h.CombatTier = &tier
		h.CombatHP = 1200
		h.CombatRole = 1
	}
	return h, state
}
func serverDataMovement(t *testing.T, uin, tag uint32, x uint16) game.GameEvent {
	t.Helper()
	body, err := (game.PlayerMove{PlayerID: 2, SeqReply: tag, Entries: []game.PlayerMoveEntry{{PlayerID: 2, Move: game.PlayerMoveSequence{Sequence: uint16(tag), TimeStamp: tag * 33, CurrentPosX: x, CurrentPosY: 60, EndPosX: x, EndPosY: 60, Speed: 5}}}}).MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	return game.GameEvent{UIN: uin, ClientTag: tag, Schema: game.PlayerMoveSchema, Body: body}
}
func writeServerDataFixture(t *testing.T, root string) (Result, []byte) {
	t.Helper()
	h, f := serverDataFixture(t, Damage)
	a, err := NewServerDataArchive(root, h, f)
	if err != nil {
		t.Fatal(err)
	}
	if err = a.Record(500, "event", serverDataMovement(t, 2, 1, 80), f, nil); err != nil {
		t.Fatal(err)
	}
	if err = a.Record(900, "damage", map[string]uint32{"sequence": 1, "tick_ms": 900, "damage": 321}, f, nil); err != nil {
		t.Fatal(err)
	}
	if err = a.Record(1000, "attestation", ServerDataAttestation{UIN: 2, Sequence: 1, Total: 321}, f, nil); err != nil {
		t.Fatal(err)
	}
	end := ServerDataEnd{Status: "timeout", ElapsedMS: 2000, RecordingMS: 2000, CurrentMapID: 1650, Damage: 321, DamageSequence: 1, DamageTick: 900, Attested: true, AuditComplete: true}
	summary, complete, err := a.Close(2000, end, f)
	if err != nil || !complete {
		t.Fatalf("close complete=%v err=%v", complete, err)
	}
	// Closing twice returns exactly the same sealed proof, even with changed args.
	again, complete2, err := a.Close(9000, ServerDataEnd{}, ServerDataState{})
	if err != nil || !complete2 || again != summary {
		t.Fatalf("nonidempotent close %v %v", complete2, err)
	}
	if err = a.Record(2100, "event", serverDataMovement(t, 2, 2, 90), f, nil); err == nil {
		t.Fatal("record accepted after terminal")
	}
	result := Result{ID: h.ID, UIN: h.UIN, Kind: h.Kind, MapID: h.MapID, CurrentMapID: 1650, StartedAt: h.StartedAt, FinishedAt: h.StartedAt.Add(2 * time.Second), Status: end.Status, RuleVersion: h.RuleVersion, ElapsedMS: 2000, RecordingMS: 2000, Damage: 321, InformationComplete: true, ServerDataComplete: true, ServerDataSHA256: summary.SHA256, ServerDataStatus: "complete"}
	data, err := os.ReadFile(filepath.Join(ServerDataRoot(root), h.ID+".qcr"))
	if err != nil {
		t.Fatal(err)
	}
	return result, data
}
func TestServerDataReplayWithoutImagesAndAcknowledgedCompletion(t *testing.T) {
	root := t.TempDir()
	result, archive := writeServerDataFixture(t, root)
	replay, err := OpenServerDataReplayContext(t.Context(), root, result)
	if err != nil {
		t.Fatal(err)
	}
	defer replay.Close()
	if result.VideoComplete || !result.HasReplayEvidence() || HistoricalState(result) != "ranked" {
		t.Fatalf("image/data claims mixed: %+v", result)
	}
	stream := NewSceneStream(replay)
	now := time.Unix(1, 0)
	first, err := stream.DataChunkAt(now, 2000, 0)
	if err != nil || len(first) < 15 || first[0] != 'C' {
		t.Fatalf("first frame: %x %v", first, err)
	}
	firstSeq := binary.BigEndian.Uint32(first[3:7])
	raw, err := scenedata.Inflate(first[15:], scenedata.MaxFrame)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = scenedata.ValidateFrame(raw); err != nil || !bytes.Contains(raw, []byte("server-data-v1")) {
		t.Fatalf("not a real labelled QSC2: %v", err)
	}
	retry, _ := stream.DataChunkAt(now.Add(time.Second), 2000, 0)
	if !bytes.Equal(first, retry) {
		t.Fatal("unacknowledged first frame not retransmitted")
	}
	future, _ := stream.DataChunkAt(now.Add(time.Second), 2000, firstSeq+1000)
	if len(future) != 16 || future[1] != 4 {
		t.Fatal("future ACK could advance")
	}
	buffering, _ := stream.DataChunkAt(now.Add(time.Second), 2000, firstSeq)
	if len(buffering) != 16 || buffering[1] == 2 {
		t.Fatal("clock completed at first ACK")
	}
	last, _ := stream.DataChunkAt(now.Add(4*time.Second), 2000, firstSeq)
	if len(last) < 15 || last[0] != 'C' {
		t.Fatalf("last frame not sent: %x", last)
	}
	lastSeq := binary.BigEndian.Uint32(last[3:7])
	stale, _ := stream.DataChunkAt(now.Add(4100*time.Millisecond), 2000, firstSeq)
	if len(stale) != 16 || stale[1] == 2 {
		t.Fatal("stale ACK completed replay")
	}
	done, _ := stream.DataChunkAt(now.Add(4200*time.Millisecond), 2000, lastSeq)
	if len(done) != 16 || done[1] != 2 || done[2] != 2 || binary.BigEndian.Uint32(done[12:]) != lastSeq {
		t.Fatalf("final ACK did not complete: %x", done)
	}
	if out := os.Getenv("QQT_SERVER_DATA_VECTOR_DIR"); out != "" {
		if err = os.MkdirAll(out, 0700); err != nil {
			t.Fatal(err)
		}
		vectors := map[string][]byte{"server-data-example.qcr": archive, "first-S.qsv": first, "first-S.qsc2.z": first[15:], "last-S.qsv": last, "last-S.qsc2.z": last[15:], "first-retry-S.qsv": retry, "buffering-T.qsv": buffering, "stale-T.qsv": stale, "complete-T.qsv": done, "future-ack-T.qsv": future}
		corrupt := append([]byte(nil), last...)
		corrupt[len(corrupt)-1] ^= 1
		vectors["corrupt-last-S.qsv"] = corrupt
		for name, data := range vectors {
			if err = os.WriteFile(filepath.Join(out, name), data, 0600); err != nil {
				t.Fatal(err)
			}
		}
		meta, _ := json.MarshalIndent(result, "", "  ")
		if err = os.WriteFile(filepath.Join(out, "result.json"), meta, 0600); err != nil {
			t.Fatal(err)
		}
	}
}
func mutateServerData(t *testing.T, data []byte, kind byte, change func([]byte, []byte) ([]byte, []byte)) []byte {
	t.Helper()
	out := append([]byte(nil), data[:len(sceneArchiveMagic)]...)
	mutated := false
	for at := len(sceneArchiveMagic); at < len(data); {
		h := append([]byte(nil), data[at:at+13]...)
		size := int(binary.BigEndian.Uint32(h[9:]))
		p := append([]byte(nil), data[at+13:at+13+size]...)
		at += 13 + size
		if h[0] == kind && !mutated {
			h, p = change(h, p)
			mutated = true
			binary.BigEndian.PutUint32(h[9:], uint32(len(p)))
		}
		out = append(out, h...)
		out = append(out, p...)
	}
	if !mutated {
		t.Fatal("no mutation target")
	}
	return out
}
func TestServerDataReplayRejectsRehashedSemanticTampering(t *testing.T) {
	root := t.TempDir()
	result, data := writeServerDataFixture(t, root)
	cases := map[string][]byte{
		"snapshot-time": mutateServerData(t, data, 'S', func(h, p []byte) ([]byte, []byte) { binary.BigEndian.PutUint32(h[1:], 1); return h, p }),
		"duplicate-begin": mutateServerData(t, data, 'E', func(h, p []byte) ([]byte, []byte) {
			records, decodeErr := decodeServerDataBatch(p)
			if decodeErr != nil {
				t.Fatal(decodeErr)
			}
			var r ServerDataRecord
			_ = json.Unmarshal(records[0], &r)
			r.Kind = "stage"
			records[0], _ = json.Marshal(r)
			p, _ = encodeServerDataBatch(records)
			return h, p
		}),
		"wrong-run": mutateServerData(t, data, 'M', func(h, p []byte) ([]byte, []byte) {
			var m map[string]any
			_ = json.Unmarshal(p, &m)
			m["id"] = strings.Repeat("f", 32)
			p, _ = json.Marshal(m)
			return h, p
		}),
		"wrong-rule": mutateServerData(t, data, 'M', func(h, p []byte) ([]byte, []byte) {
			var m map[string]any
			_ = json.Unmarshal(p, &m)
			m["RuleVersion"] = "wrong-rule"
			p, _ = json.Marshal(m)
			return h, p
		}),
		"false-trailer": mutateServerData(t, data, 'Z', func(h, p []byte) ([]byte, []byte) {
			var s ArchiveSummary
			_ = json.Unmarshal(p, &s)
			s.Events++
			p, _ = json.Marshal(s)
			return h, p
		}),
		"truncated": data[:len(data)-1],
	}
	for name, bad := range cases {
		t.Run(name, func(t *testing.T) {
			result.ServerDataSHA256 = digestServerData(bad)
			if err := os.WriteFile(filepath.Join(ServerDataRoot(root), result.ID+".qcr"), bad, 0600); err != nil {
				t.Fatal(err)
			}
			r, err := OpenServerDataReplayContext(context.Background(), root, result)
			if r != nil {
				r.Close()
			}
			if err == nil {
				t.Fatal("rehashed invalid semantics accepted")
			}
		})
	}
}
func TestServerDataReplayCloseRacesRecordWithoutPostTerminal(t *testing.T) {
	root := t.TempDir()
	h, f := serverDataFixture(t, Speedrun)
	a, err := NewServerDataArchive(root, h, f)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); _ = a.Record(500, "event", serverDataMovement(t, 2, 1, 80), f, nil) }()
	}
	end := ServerDataEnd{Status: "quit", ElapsedMS: 1000, RecordingMS: 1000, CurrentMapID: 1650, AuditComplete: true}
	summary, complete, err := a.Close(1000, end, f)
	wg.Wait()
	if err != nil || !complete {
		t.Fatalf("close race incomplete: %v", err)
	}
	result := Result{ID: h.ID, UIN: 2, Kind: h.Kind, MapID: 1650, CurrentMapID: 1650, StartedAt: h.StartedAt, RuleVersion: h.RuleVersion, Status: "quit", ElapsedMS: 1000, RecordingMS: 1000, InformationComplete: true, ServerDataComplete: true, ServerDataSHA256: summary.SHA256}
	replay, err := OpenServerDataReplayContext(t.Context(), root, result)
	if err != nil {
		t.Fatal(err)
	}
	replay.Close()
}

func TestServerDataReplayFiveMinuteCapacityAndLongBudget(t *testing.T) {
	h, f := serverDataFixture(t, Speedrun)
	f.Geometry.Width, f.Geometry.Height = 21, 18
	f.Geometry.Collision = make([]byte, 378)
	f.Geometry.Objects = make([]uint32, 378)
	for i := range f.Geometry.Collision {
		f.Geometry.Collision[i] = byte((i * 7) % 3)
	}
	root := t.TempDir()
	a, err := NewServerDataArchive(root, h, f)
	if err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	count := uint32(9000)
	duration := uint32(300000)
	if os.Getenv("QQT_SERVER_DATA_FULL_LONG") == "1" {
		count, duration = 144000, 4800000
	}
	for i := uint32(1); i <= count; i++ {
		if err = a.Record(i*1000/30, "event", serverDataMovement(t, 2, i, uint16(40+(i%18)*40)), f, nil); err != nil {
			t.Fatalf("5min frame%d: %v", i, err)
		}
	}
	end := ServerDataEnd{Status: "quit", ElapsedMS: duration, RecordingMS: duration, CurrentMapID: 1650, AuditComplete: true}
	summary, complete, err := a.Close(duration, end, f)
	if err != nil || !complete {
		t.Fatalf("long ledger complete=%v: %v", complete, err)
	}
	writeDuration := time.Since(started)
	info, err := os.Stat(filepath.Join(ServerDataRoot(root), h.ID+".qcr"))
	if err != nil {
		t.Fatal(err)
	}
	// Extrapolation is explicitly labelled, not claimed as an 80min gameplay run.
	// E sizes only grow by the bounded decimal sequence/time widths; reserve 2MiB.
	eightyMinuteBudget := info.Size()*16 + 2*1024*1024
	if duration == 4800000 {
		eightyMinuteBudget = info.Size()
	}
	if eightyMinuteBudget > serverDataMaximumBytes {
		t.Fatalf("80min30Hz bound %d exceeds %d: 5min=%d", eightyMinuteBudget, serverDataMaximumBytes, info.Size())
	}
	result := Result{ID: h.ID, UIN: h.UIN, Kind: h.Kind, MapID: h.MapID, CurrentMapID: 1650, StartedAt: h.StartedAt, RuleVersion: h.RuleVersion, Status: "quit", ElapsedMS: duration, RecordingMS: duration, InformationComplete: true, ServerDataComplete: true, ServerDataSHA256: summary.SHA256}
	started = time.Now()
	r, err := OpenServerDataReplayContext(t.Context(), root, result)
	if err != nil {
		t.Fatal(err)
	}
	r.Close()
	if out := os.Getenv("QQT_SERVER_DATA_PRESSURE_DIR"); out != "" && duration == 4800000 {
		if err = os.MkdirAll(out, 0700); err != nil {
			t.Fatal(err)
		}
		proof, readErr := os.ReadFile(filepath.Join(ServerDataRoot(root), h.ID+".qcr"))
		if readErr != nil {
			t.Fatal(readErr)
		}
		if err = os.WriteFile(filepath.Join(out, "pressure-80min.qcr"), proof, 0600); err != nil {
			t.Fatal(err)
		}
		metadata := map[string]any{"map_kind": "synthetic 21x18 alternating-collision stress geometry; not a native full game", "duration_ms": duration, "accepted_move_calls": count, "archive_batches": summary.Events, "frames": summary.Frames, "bytes": info.Size(), "sha256": summary.SHA256, "end_sequence": a.sequence, "expected_end_sequence": count + 2}
		if a.sequence != count+2 {
			t.Fatal("logical movement records lost")
		}
		encoded, _ := json.MarshalIndent(metadata, "", "  ")
		if err = os.WriteFile(filepath.Join(out, "pressure-result.json"), encoded, 0600); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("30Hz durationMS=%d logicalEvents=%d archiveBatches=%d derivedFrames=%d bytes=%d record+seal=%s standaloneVerify=%s; 80min budget=%d cap=%d", duration, count, summary.Events, summary.Frames, info.Size(), writeDuration, time.Since(started), eightyMinuteBudget, serverDataMaximumBytes)
}

func TestServerDataReplayFrozenLowTierStagesAndRehashedResult(t *testing.T) {
	for _, which := range []string{"valid", "role", "points", "difficulty", "roster", "map-hash", "seed"} {
		t.Run(which, func(t *testing.T) {
			root := t.TempDir()
			h, f := serverDataFixture(t, LowTier)
			h.Stages = append(h.Stages, ServerDataStage{MapID: 1651, MapHash: f.Geometry.MapHash, ExpectedNPCDeaths: 1})
			a, err := NewServerDataArchive(root, h, f)
			if err != nil {
				t.Fatal(err)
			}
			f.Battle.NPCDeaths, f.Battle.CompletedStages = 1, 1
			if err = a.Record(100, "npc_death", game.PlayerDeathEvent{PlayerID: 30001, ClientTime: 100, PosX: 80, PosY: 80}, f, nil); err != nil {
				t.Fatal(err)
			}
			next := h.Game
			next.MapID, next.ItemSeed, next.SpawnSeed, next.GameID = 1651, 45, 46, 100
			next.Players = append([]game.PlayerGameInfo(nil), next.Players...)
			f.Battle.MapID, f.Battle.WireGameID, f.Battle.ItemSeed, f.Battle.NPCDeaths = 1651, 100, 45, 0
			f.Geometry.MapID = 1651
			switch which {
			case "role":
				next.Players[0].RoleID++
			case "points":
				next.Players[0].ExtPoint = 9999999
			case "difficulty":
				f.Battle.Difficulty++
			case "roster":
				next.Players[0].PlayerID++
			case "map-hash":
				next.MapHash[0] = 'F'
			case "seed":
				next.ItemSeed++
			}
			err = a.Record(200, "stage", next, f, nil)
			if which != "valid" {
				if err == nil {
					t.Fatal("changed frozen stage accepted")
				}
				if _, valid, _ := a.Close(300, ServerDataEnd{}, f); valid {
					t.Fatal("bad stage sealed as valid")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			f.Battle.NPCDeaths, f.Battle.CompletedStages = 1, 2
			if err = a.Record(300, "npc_death", game.PlayerDeathEvent{PlayerID: 30001, ClientTime: 100, PosX: 80, PosY: 80}, f, nil); err != nil {
				t.Fatal("same NPC kind on another stage must remain valid", err)
			}
			end := ServerDataEnd{Status: "cleared", ElapsedMS: 400, RecordingMS: 400, CurrentMapID: 1651, ClearedStages: 2, AuditComplete: true}
			summary, valid, err := a.Close(400, end, f)
			if err != nil || !valid {
				t.Fatalf("complete low-tier route: %v", err)
			}
			result := Result{ID: h.ID, UIN: h.UIN, Kind: h.Kind, MapID: h.MapID, CurrentMapID: 1651, StartedAt: h.StartedAt, RuleVersion: h.RuleVersion, CombatTier: h.CombatTier, CombatHP: h.CombatHP, CombatPoints: h.CombatPoints, CombatRole: h.CombatRole, Status: "cleared", ElapsedMS: 400, RecordingMS: 400, ClearedStages: 2, InformationComplete: true, ServerDataComplete: true, ServerDataSHA256: summary.SHA256}
			for _, field := range []string{"hp", "tier", "points", "role", "rule"} {
				bad := result
				switch field {
				case "hp":
					bad.CombatHP++
				case "tier":
					tier := byte(5)
					bad.CombatTier = &tier
				case "points":
					bad.CombatPoints++
				case "role":
					bad.CombatRole++
				case "rule":
					bad.RuleVersion = "different"
				}
				r, err := OpenServerDataReplayContext(t.Context(), root, bad)
				if r != nil {
					r.Close()
				}
				if err == nil {
					t.Fatalf("same proof reused with wrong %s", field)
				}
			}
		})
	}
}

func TestServerDataReplayActualRouteGeometrySnapshotBudget(t *testing.T) {
	root := os.Getenv("QQT_TEST_CLIENT_ROOT")
	if root == "" {
		t.Fatal("explicit actual candidate resources required")
	}
	catalog, err := mapdata.LoadCatalog(root)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[uint32]bool{}
	largest, idLargest := 0, uint32(0)
	for _, id := range catalog.SelectableIDs() {
		for current := id; !seen[current]; {
			seen[current] = true
			stage, ok := catalog.Map(current)
			if !ok {
				t.Fatal(current)
			}
			field, err := mapdata.AdventureReplayGeometry(root, stage)
			if err != nil {
				t.Fatal(err)
			}
			_, state := serverDataFixture(t, Speedrun)
			state.Battle.MapID = current
			state.Geometry = ServerDataGeometry{MapID: current, MapHash: string(stage.MapHash[:]), Width: field.Width, Height: field.Height}
			for _, c := range field.Cells {
				state.Geometry.Collision = append(state.Geometry.Collision, byte(c.Collision))
				state.Geometry.Objects = append(state.Geometry.Objects, c.MapElementID)
			}
			state.Actors = []ServerDataActor{{ID: 2, X: 80, Y: 80, Known: true}}
			frame, err := renderServerData(state, 144002)
			if err != nil {
				t.Fatalf("actual map%d: %v", current, err)
			}
			if len(frame) > largest {
				largest, idLargest = len(frame), current
			}
			if out := os.Getenv("QQT_SERVER_DATA_VECTOR_DIR"); out != "" && (current == 1602 || current == 1634) {
				writeActualMapServerDataVectors(t, filepath.Join(out, fmt.Sprintf("map-%d", current)), state)
			}
			next, ok := catalog.Next(current)
			if !ok {
				break
			}
			current = next.ID
		}
	}
	longBound := largest*4802 + 12*1024*1024
	if longBound > serverDataMaximumBytes {
		t.Fatalf("largest real map%d compressed frame%d long schematic bound%d exceeds%d", idLargest, largest, longBound, serverDataMaximumBytes)
	}
	t.Logf("all%d real maps produce validated full QSC2; largest map%d=%dB; 80min 4802 snapshots+12MiB event allowance=%dB < %d", len(seen), idLargest, largest, longBound, serverDataMaximumBytes)
}

func writeActualMapServerDataVectors(t *testing.T, out string, state ServerDataState) {
	t.Helper()
	h, _ := serverDataFixture(t, Speedrun)
	h.MapID, h.Game.MapID = state.Battle.MapID, state.Battle.MapID
	copy(h.Game.MapHash[:], state.Geometry.MapHash)
	h.Stages = []ServerDataStage{{MapID: state.Battle.MapID, MapHash: state.Geometry.MapHash, ExpectedNPCDeaths: state.Battle.ExpectedNPCDeaths}}
	root := t.TempDir()
	a, err := NewServerDataArchive(root, h, state)
	if err != nil {
		t.Fatal(err)
	}
	if err = a.Record(1000, "event", serverDataMovement(t, 2, 1, 80), state, nil); err != nil {
		t.Fatal(err)
	}
	end := ServerDataEnd{Status: "quit", ElapsedMS: 1500, RecordingMS: 1500, CurrentMapID: state.Battle.MapID, AuditComplete: true}
	summary, valid, err := a.Close(1500, end, state)
	if err != nil || !valid {
		t.Fatalf("actual-map codec fixture: %v", err)
	}
	result := Result{ID: h.ID, UIN: 2, Kind: h.Kind, MapID: h.MapID, StartedAt: h.StartedAt, RuleVersion: h.RuleVersion, Status: "quit", ElapsedMS: 1500, RecordingMS: 1500, CurrentMapID: h.MapID, InformationComplete: true, ServerDataComplete: true, ServerDataSHA256: summary.SHA256}
	r, err := OpenServerDataReplayContext(t.Context(), root, result)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	stream := NewSceneStream(r)
	now := time.Unix(1, 0)
	first, err := stream.DataChunkAt(now, 1500, 0)
	if err != nil {
		t.Fatal(err)
	}
	firstSeq := binary.BigEndian.Uint32(first[3:7])
	ackFirst, err := stream.DataChunkAt(now.Add(time.Millisecond), 1500, firstSeq)
	if err != nil {
		t.Fatal(err)
	}
	last, err := stream.DataChunkAt(now.Add(2*time.Second), 1500, firstSeq)
	if err != nil {
		t.Fatal(err)
	}
	lastSeq := binary.BigEndian.Uint32(last[3:7])
	done, err := stream.DataChunkAt(now.Add(2100*time.Millisecond), 1500, lastSeq)
	if err != nil || len(done) != 16 || done[1] != 2 {
		t.Fatalf("actual-map complete ACK: %x %v", done, err)
	}
	if err = os.MkdirAll(out, 0700); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{"first-S.qsv": first, "first-S.qsc2.z": first[15:], "first-ACK-T.qsv": ackFirst, "last-S.qsv": last, "last-S.qsc2.z": last[15:], "complete-T.qsv": done} {
		if err = os.WriteFile(filepath.Join(out, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := scenedata.Inflate(first[15:], scenedata.MaxFrame)
	if err != nil {
		t.Fatal(err)
	}
	meta := map[string]any{"map_id": state.Battle.MapID, "map_hash": state.Geometry.MapHash, "width": state.Geometry.Width, "height": state.Geometry.Height, "cells": len(state.Geometry.Collision), "first_command_count": binary.LittleEndian.Uint16(raw[12:]), "first_raw_bytes": len(raw), "first_zlib_bytes": len(first) - 15, "first_sha256": digestServerData(first), "last_sha256": digestServerData(last), "complete_t_sha256": digestServerData(done), "kind": "actual resource geometry with a synthetic solo codec fixture; not a human match or original native artwork"}
	encoded, _ := json.MarshalIndent(meta, "", "  ")
	if err = os.WriteFile(filepath.Join(out, "vector-metadata.json"), encoded, 0600); err != nil {
		t.Fatal(err)
	}
}
