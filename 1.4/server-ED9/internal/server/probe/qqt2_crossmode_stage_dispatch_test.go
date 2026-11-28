//go:build qqt_crossmode_integration

package probe

// Ordinary Go integration candidate. The initial common fixture supplies two
// pre-authenticated profiles, one room, drained net.Pipes and own loopback UDP.
// Later mode/map/team/Ready/Start/death/NEXT_MAP requests use handleTCPMessage.
// No later session game/stage/map/room, presence or sequence table is assigned.
// NPC reports are synthetic client claims derived from the server's public
// BossID/BossCount rules. Tags/timestamps do NOT identify NPC instances; this is
// not independent NPC truth, real kills, a native consumer or a real login.
// The secure doorway uses a fixture key through the ordinary Go GCM protocol.

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

type crossmodeBoundary struct {
	kind          string
	gameID, mapID uint32
	mode          game.SettlementGameMode
}

// This extra fixture-only writer is placed under the existing successful-write
// recorder before any TCP traffic. One original Write call, identical bytes,
// parameters and return values. A checkpoint timestamps the return of each
// successful byte prefix; it does not observe production timer internals.
// The outer recorder and this writer count the same successful bytes. Their
// locks are never nested in the reader, and neither lock spans a network call.
type crossmodeWriteCheckpoint struct {
	endOffset   int
	completedAt time.Time
}

type crossmodeWriteTiming struct {
	net.Conn
	mu          sync.Mutex
	written     int
	checkpoints []crossmodeWriteCheckpoint
}

func (connection *crossmodeWriteTiming) Write(data []byte) (int, error) {
	n, err := connection.Conn.Write(data)
	completedAt := time.Now()
	if n > 0 && n <= len(data) {
		connection.mu.Lock()
		connection.written += n
		connection.checkpoints = append(connection.checkpoints, crossmodeWriteCheckpoint{
			endOffset: connection.written, completedAt: completedAt,
		})
		connection.mu.Unlock()
	}
	return n, err
}

func (connection *crossmodeWriteTiming) completedWriteAt(endOffset int) (time.Time, bool) {
	connection.mu.Lock()
	defer connection.mu.Unlock()
	for _, checkpoint := range connection.checkpoints {
		if checkpoint.endOffset >= endOffset {
			return checkpoint.completedAt, true
		}
	}
	return time.Time{}, false
}

type crossmodeTCPFrame struct {
	game.LocalPacketInspection
	endOffset int
}

type crossmodeDeathACK struct {
	uin, tag uint32
	body     []byte
}

type crossmodeFixture struct {
	t                          *testing.T
	server                     *Server
	owner, peer                *connectionSession
	links                      [2]*deliveryACKIngressFixture
	written                    [2]*roundDispatchWrittenConn
	writeTiming                [2]*crossmodeWriteTiming
	finalReportAt              time.Time
	finalGameOverAt            [2]time.Time
	deathACKs                  []crossmodeDeathACK
	config                     ListenerConfig
	key                        []byte
	boundaries                 []crossmodeBoundary
	previous                   [2][]byte
	seen                       map[uint32]bool
	scenes, completed, reports int
}

func TestQQT2CompetitiveAdventureStagesCompetitiveQueuedUDP(t *testing.T) {
	f := newCrossmodeFixture(t)
	f.selectMap(roomstate.GameTypeCompetitiveNoItem, 1210)
	f.playHero()
	f.playHero()
	f.selectMap(roomstate.GameTypeAdventure, 1646)
	stable := f.start(1646, true)
	battle, err := f.server.adventureBattle(stable)
	if err != nil || !battle.IsArbitrator(f.owner.routingPlayerID()) {
		t.Fatal("FIXTURE_ERROR: expected actual adventure arbitrator:", err)
	}
	f.clearStage(battle, 1646, 0, 8)
	if !battle.CanAdvanceStage() {
		t.Fatal("BUSINESS_FAIL: supported NPC reports did not open the first doorway")
	}
	firstWire := battle.WireStageGameID()
	f.owner.mu.Lock()
	security := f.owner.adventureSecurity.Load()
	if security == nil {
		f.owner.mu.Unlock()
		t.Fatal("FIXTURE_ERROR: secure doorway has no initial synthetic login capability")
	}
	context := game.SecureNextMapContext{SessionID: security.identity, UIN: f.owner.UIN,
		ClientTag: 900001, RoomID: f.owner.RoomID, GameID: f.owner.CurrentGameID,
		StageGameID: f.owner.CurrentStageGameID, MapID: f.owner.CurrentMapID}
	f.owner.mu.Unlock()
	event, err := game.SealSecureNextMap(context, 1, game.GameNextMapRequest{
		PlayerID: f.owner.routingPlayerID(), ClientTime: 20000,
		ContinueID: game.NoRemoteContinueFileIDWire, NextMapID: 1648,
	}, f.key)
	if err != nil {
		t.Fatal("FIXTURE_ERROR: ordinary secure doorway encoding:", err)
	}
	f.event(event.ClientTag, event.Schema, event.Body)
	secondWire := battle.WireStageGameID()
	if secondWire == 0 || secondWire == firstWire || secondWire == stable {
		t.Fatalf("BUSINESS_FAIL: doorway did not allocate a new wire stage: stable=%d old=%d next=%d", stable, firstWire, secondWire)
	}
	f.scene(stable, secondWire, 1648, "next")
	f.clearStage(battle, 1648, 8, 7)
	// Do not call FinalizePendingVictory, CompleteMatch, RecordNPCDeath or a
	// fake clock. The actual last report must schedule the real grace timer.
	f.boundaries = append(f.boundaries, crossmodeBoundary{kind: "over", mode: game.SettlementGameModeAdventure})
	f.waitTCP(adventureFinalConclusionDelay + 5*time.Second)
	f.waitPreparing(2 * time.Second)
	if _, err := f.server.adventureBattle(stable); err == nil {
		t.Fatal("BUSINESS_FAIL: adventure battle survived real final settlement")
	}
	f.completed++
	t.Logf("MATCH_COMPLETE match=%d category=adventure stable=%d stages=2 reports=15 report_to_actual_over_write_ms=%d/%d minimum_ms=%d",
		f.completed, stable, f.finalGameOverAt[0].Sub(f.finalReportAt).Milliseconds(),
		f.finalGameOverAt[1].Sub(f.finalReportAt).Milliseconds(), adventureFinalConclusionDelay.Milliseconds())
	f.selectMap(roomstate.GameTypeCompetitiveNoItem, 1210)
	f.playHero()
	f.finish()
}

func newCrossmodeFixture(t *testing.T) *crossmodeFixture {
	t.Helper()
	root := os.Getenv("QQT_TEST_CLIENT_ROOT")
	if root == "" {
		t.Fatal("FIXTURE_ERROR: explicit QQT_TEST_CLIENT_ROOT is required; no fallback or skip")
	}
	for relative, want := range map[string]string{
		"map/mapDesc.py":            "c11cf350aade90ad71fed8b04d27f59fc3f8854fb611ce2c74454981b7ef99c2",
		"map/sculpture10_8.map":     "065d5301ce68e4b4ae8b69d9be023f36c86eb5c259b9476471c19e3734d292c6",
		"map/pve46_4.map":           "e6743a82c5c216218afb3ca6ca47cda2589c0cdfc85514c6b67c8fac8e16bc1c",
		"map/pve48_4.map":           "329650e7ebc7929ec3a70568083fed227d68ea83ebbdc32dad6a9f21acf21b6c",
		"config/Continue.ini":       "d83ccd1023dd6c66005ac37e77e6e548488d4ced943c2e126bd05aff263351ff",
		"object/mapElem/mapElem.py": "6bbc353501dcaadb5af4d8007dc250b3532a7abb603a7a98f6eb74beea6b314f",
	} {
		crossmodePin(t, filepath.Join(root, filepath.FromSlash(relative)), want)
	}
	rulesPath := filepath.Join("..", "..", "..", "configs", "adventure-rules.json")
	crossmodePin(t, rulesPath, "21784f4bf6e0baaa08ccba612972960533178c1f5648ce2be603fb3edc1c2c89")
	rules, err := mapdata.LoadAdventureRules(rulesPath)
	if err != nil {
		t.Fatal("FIXTURE_ERROR: public adventure rules:", err)
	}
	var active *Server
	// Registered before the common fixture, so its tracked workers and room
	// actors stop before the ordinary login-wide replay objects are closed.
	t.Cleanup(func() {
		if active != nil {
			active.closeAdventureSecurity()
		}
	})
	forward, reverse, written := newRoundDispatchUDPFixture(t)
	active = forward.server
	f := &crossmodeFixture{t: t, server: active, owner: forward.actor, peer: forward.peer,
		links: [2]*deliveryACKIngressFixture{forward, reverse}, written: written,
		seen: make(map[uint32]bool), key: bytes.Repeat([]byte{0x51}, 32),
		config: ListenerConfig{Name: "crossmode-stage", Response: ResponseConfig{
			QQTLoginSuccess: true, QQTRoomList: true, QQTStartGameSuccess: true,
			QQTGameBegin: true, QQTGameEventRelay: true,
		}},
	}
	// The common fixture has not sent any TCP request and has no TCP sender
	// yet. Preserve its live connection identity and recorder; interpose only
	// its embedded net.Pipe write, without replacing a live-session map key.
	for index, connection := range written {
		f.writeTiming[index] = &crossmodeWriteTiming{Conn: connection.Conn}
		connection.Conn = f.writeTiming[index]
	}
	// Initial-only dependency setup, before any fixture packet is sent. This
	// makes the nil-security legacy NEXT_MAP fallback unavailable.
	active.authenticationState = newAuthenticationState()
	active.adventureSecurity = make(map[accountAuthGrant]*adventureLoginSecurity)
	active.adventureRules = rules
	if active.playerStore != nil || !active.config.EnableGameplayCompatibilityMode || active.config.DisableUDPReceiveQueue {
		t.Fatal("FIXTURE_ERROR: expected in-memory, compatibility-mode, queued-UDP server")
	}
	for index, session := range []*connectionSession{f.owner, f.peer} {
		key := bytes.Repeat([]byte{byte(0x51 + index)}, 32)
		if err := active.grantSecureAccountAuth(session, session.remoteAddress, session.UIN, key); err != nil {
			t.Fatal("FIXTURE_ERROR: initial synthetic secure grant:", err)
		}
		if !active.bindAdventureSecurity(session, session.remoteAddress, session.UIN, nil) {
			t.Fatal("FIXTURE_ERROR: initial secure grant did not bind the same session")
		}
	}
	first, ok := active.mapCatalog.SelectableMap(1646)
	next, hasNext := active.mapCatalog.Next(1646)
	_, extra := active.mapCatalog.Next(1648)
	if !ok || first.SequenceID != 11 || !hasNext || next.ID != 1648 || extra {
		t.Fatalf("FIXTURE_ERROR: frozen route11 is not exactly 1646 -> 1648: first=%+v next=%+v extra=%t", first, next, extra)
	}
	for _, row := range []struct{ id, count uint32 }{{1646, 8}, {1648, 7}} {
		rule, ok := rules.Stage(row.id)
		var sum uint32
		for _, group := range rule.NPCDropGroups {
			sum += uint32(group.BossCount)
		}
		if !ok || rule.ExpectedNPCDeaths != row.count || sum != row.count {
			t.Fatalf("FIXTURE_ERROR: frozen public NPC count map=%d expected=%d sum=%d", row.id, rule.ExpectedNPCDeaths, sum)
		}
	}
	forward.register(f.owner, forward.actorUDP)
	forward.register(f.peer, forward.peerUDP)
	f.members()
	return f
}

func crossmodePin(t *testing.T, path, want string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil || fmt.Sprintf("%x", sha256.Sum256(data)) != want {
		t.Fatalf("FIXTURE_ERROR: public input pin failed path=%s err=%v", path, err)
	}
}

func (f *crossmodeFixture) packet(session *connectionSession, command uint16, body []byte) []byte {
	return testLocalRoutedPacketWithPayload(f.t, command, 3, 0xffff, 7, session.UIN, body)
}

func (f *crossmodeFixture) tcp(session *connectionSession, packet []byte) {
	f.t.Helper()
	roundDispatchTCP(f.t, f.server, session, f.config, packet)
}

func (f *crossmodeFixture) event(tag uint32, schema uint16, body []byte) {
	f.t.Helper()
	payload, err := game.MarshalGameEventPayload(f.owner.UIN, tag, schema, body)
	if err != nil {
		f.t.Fatal("FIXTURE_ERROR: event encoding:", err)
	}
	f.tcp(f.owner, f.packet(f.owner, game.GameEventRequestCommand, payload))
}

func (f *crossmodeFixture) selectMap(kind roomstate.GameType, mapID uint16) {
	f.t.Helper()
	f.waitPreparing(2 * time.Second)
	body := binary.BigEndian.AppendUint32(nil, f.owner.UIN)
	body = binary.BigEndian.AppendUint32(body, uint32(f.completed+1))
	body = append(body, byte(kind))
	body = binary.BigEndian.AppendUint32(body, 0)
	request := f.packet(f.owner, game.ChangeRoomTypeCommand, body)
	if _, err := game.DecodeLocalChangeRoomTypeRequest(request); err != nil {
		f.t.Fatal("FIXTURE_ERROR: type request:", err)
	}
	f.tcp(f.owner, request)
	body = binary.BigEndian.AppendUint32(nil, f.owner.UIN)
	body = binary.BigEndian.AppendUint32(body, uint32(f.completed+1))
	body = binary.BigEndian.AppendUint16(body, mapID)
	body = append(body, byte(kind)) // selected-map metadata is independent of room family.
	body = binary.BigEndian.AppendUint32(body, 0)
	request = f.packet(f.owner, game.ModifyRoomInfoCommand, body)
	if _, err := game.DecodeLocalModifyRoomInfoRequest(request); err != nil {
		f.t.Fatal("FIXTURE_ERROR: map request:", err)
	}
	f.tcp(f.owner, request)
	state := f.members()
	if state.Settings.GameType != kind || state.Settings.Map != roomstate.FixedMapSelection(uint32(mapID)) {
		f.t.Fatalf("BUSINESS_FAIL: real mode/map request did not apply: %+v", state.Settings)
	}
	if kind == roomstate.GameTypeCompetitiveNoItem {
		for index, session := range []*connectionSession{f.owner, f.peer} {
			body = binary.BigEndian.AppendUint32(nil, session.UIN)
			body = binary.BigEndian.AppendUint32(body, uint32(f.completed+1))
			body = binary.BigEndian.AppendUint16(body, uint16(index+1))
			request = f.packet(session, game.ChangeTeamCommand, body)
			if _, err := game.DecodeLocalChangeTeamRequest(request); err != nil {
				f.t.Fatal("FIXTURE_ERROR: team request:", err)
			}
			f.tcp(session, request)
		}
	}
	f.t.Logf("MODE_SELECTED via=TCP game_type=%d map=%d room=7 completed_matches=%d", kind, mapID, f.completed)
}

func (f *crossmodeFixture) start(mapID uint32, adventure bool) uint32 {
	f.t.Helper()
	f.waitPreparing(2 * time.Second)
	state := f.members()
	kind := roomstate.GameTypeCompetitiveNoItem
	if adventure {
		kind = roomstate.GameTypeAdventure
	}
	if state.Settings.GameType != kind || state.Settings.Map.MapID != mapID {
		f.t.Fatal("FIXTURE_ERROR: start settings do not match selected route")
	}
	for _, member := range state.Members {
		if member.Ready || (!adventure && ((member.PlayerID == f.owner.routingPlayerID() && member.TeamID != 1) || (member.PlayerID == f.peer.routingPlayerID() && member.TeamID != 2))) {
			f.t.Fatalf("FIXTURE_ERROR: valid unready/team precondition missing: %+v", state.Members)
		}
	}
	for _, call := range []struct {
		session *connectionSession
		command uint16
	}{{f.peer, game.ReadyCommand}, {f.owner, game.StartGameCommand}} {
		body := binary.BigEndian.AppendUint32(nil, call.session.UIN)
		body = binary.BigEndian.AppendUint32(body, uint32(f.completed+1))
		f.tcp(call.session, f.packet(call.session, call.command, body))
	}
	state = f.members()
	if state.ActiveGameID == 0 || state.Phase != roomstate.PhaseInMatch {
		f.t.Fatalf("BUSINESS_FAIL: real Ready/Start did not begin game: %+v", state)
	}
	f.scene(state.ActiveGameID, state.ActiveGameID, mapID, "begin")
	return state.ActiveGameID
}

func (f *crossmodeFixture) scene(stable, wire, mapID uint32, kind string) {
	f.t.Helper()
	if wire == 0 || f.seen[wire] {
		f.t.Fatalf("BUSINESS_FAIL: reused scene ID %d", wire)
	}
	f.seen[wire] = true
	state := f.members()
	if state.Phase != roomstate.PhaseInMatch || state.ActiveGameID != stable {
		f.t.Fatalf("BUSINESS_FAIL: scene lost stable room match: %+v", state)
	}
	if mapID == 1648 && state.Settings.Map != roomstate.FixedMapSelection(1646) {
		f.t.Fatalf("BUSINESS_FAIL: second stage changed next-match room selection: got=%+v want=FixedMapSelection(1646)", state.Settings.Map)
	}
	for _, session := range []*connectionSession{f.owner, f.peer} {
		session.mu.Lock()
		current, stage, selected := session.CurrentGameID, session.CurrentStageGameID, session.CurrentMapID
		session.mu.Unlock()
		if current != stable || stage != wire || selected != mapID || f.server.currentNativeRelayGameID(7, session) != wire {
			f.t.Fatalf("BUSINESS_FAIL: scene/projection/relay identity uin=%d current=%d stage=%d map=%d expected=%d/%d/%d", session.UIN, current, stage, selected, stable, wire, mapID)
		}
	}
	f.boundaries = append(f.boundaries, crossmodeBoundary{kind: kind, gameID: wire, mapID: mapID})
	if mapID != 1210 {
		f.boundaries = append(f.boundaries, crossmodeBoundary{kind: "npc", mapID: mapID})
	}
	// Include both actual 50ms NPC-start follow-ups before a synthetic client
	// reports NPC deaths; the packet has no stage ID, so order and groups bind it.
	f.waitTCP(2 * time.Second)
	for direction, link := range f.links {
		before := link.sequence()
		label := fmt.Sprintf("scene_%d_map_%d_direction_%d", f.scenes+1, mapID, direction)
		ack := deliveryACKEncrypt(f.t, []byte{0, byte(wire), 0x12, 0x34, 0x13, 0x57, 0xa5})
		link.expectRelay(label+"_ack", link.exchange(label+"_ack", link.packet(1, ack)), link.packet(before.OutputHighWater+1, ack))
		afterACK := link.sequence()
		wantACK := before
		wantACK.OutputHighWater++
		if !reflect.DeepEqual(wantACK, afterACK) {
			f.t.Fatalf("BUSINESS_FAIL: ACK changed scene anchor: before=%+v after=%+v", before, afterACK)
		}
		if f.previous[direction] != nil {
			old := link.exchange(label+"_old_full_stage", link.packet(2, f.previous[direction]))
			if !old.rejected || old.kind != roomPeerUDPRejectStaleMatch || !reflect.DeepEqual(afterACK, link.sequence()) {
				f.t.Fatalf("BUSINESS_FAIL: old complete stage was not rejected without mutation: rejected=%t kind=%d", old.rejected, old.kind)
			}
		}
		body := deliveryACKGameplay(f.t, link.actor.routingPlayerID(), wire)
		input, output := link.packet(1, body), link.packet(afterACK.OutputHighWater+1, body)
		link.expectRelay(label+"_data", link.exchange(label+"_data", input), output)
		anchored := link.sequence()
		generation := before.Generation
		if before.GameID != 0 {
			generation++
		}
		if anchored.GameID != wire || anchored.Generation != generation || !anchored.NativeInitialized || anchored.NativePacket != 1 ||
			anchored.OutputPacket != afterACK.OutputHighWater+1 || anchored.OutputHighWater != afterACK.OutputHighWater+1 ||
			len(anchored.Recent) != 1 || anchored.Recent[1] != anchored.OutputPacket || !reflect.DeepEqual(anchored.RecentOrder, []uint32{1}) {
			f.t.Fatalf("BUSINESS_FAIL: stage did not own sole new mapping: %+v", anchored)
		}
		link.expectRelay(label+"_retry", link.exchange(label+"_retry", input), output)
		if !reflect.DeepEqual(anchored, link.sequence()) {
			f.t.Fatal("BUSINESS_FAIL: exact retry mutated mapping")
		}
		f.previous[direction] = body
	}
	f.scenes++
	f.t.Logf("SCENE_COMPLETE scene=%d kind=%s stable=%d wire=%d map=%d directions=2", f.scenes, kind, stable, wire, mapID)
}

func (f *crossmodeFixture) playHero() {
	gameID := f.start(1210, false)
	battle, err := f.server.competitiveBattle(gameID)
	if err != nil || !battle.UsesSculptureObjective() || !battle.IsArbitrator(f.owner.routingPlayerID()) {
		f.t.Fatal("FIXTURE_ERROR: actual Hero battle/arbitrator unavailable:", err)
	}
	sequence := uint32(0)
	for piece := 0; piece < 4; piece++ {
		for _, pickup := range []bool{true, false} {
			sequence++
			packet := encodeAdventurePickupFastTest(f.t, f.owner.UIN, f.peer.routingPlayerID(),
				qqt4HeroPackage(f.t, f.owner.routingPlayerID(), gameID, sequence, qqt4HeroAction(1, piece, pickup), pickup))
			f.tcp(f.owner, packet)
		}
	}
	resolution, concluded := battle.ConcludedResolution()
	if !concluded || resolution.WinnerTeamID != 1 {
		f.t.Fatalf("BUSINESS_FAIL: Hero did not settle: %+v", resolution)
	}
	f.boundaries = append(f.boundaries, crossmodeBoundary{kind: "over", mode: game.SettlementGameModeCompetitive})
	f.waitTCP(2 * time.Second)
	f.waitPreparing(2 * time.Second)
	if _, err := f.server.competitiveBattle(gameID); err == nil {
		f.t.Fatal("BUSINESS_FAIL: settled competitive battle remains registered")
	}
	f.completed++
	f.t.Logf("MATCH_COMPLETE match=%d category=competitive game=%d fast_requests=8", f.completed, gameID)
}

func (f *crossmodeFixture) clearStage(battle *match.AdventureBattle, mapID, prior, expected uint32) {
	f.t.Helper()
	rule, ok := f.server.adventureRules.Stage(mapID)
	if !ok || rule.ExpectedNPCDeaths != expected || battle.CanAdvanceStage() || !battle.IsArbitrator(f.owner.routingPlayerID()) {
		f.t.Fatal("FIXTURE_ERROR: uncleared current stage/rule/arbitrator precondition missing")
	}
	for _, session := range []*connectionSession{f.owner, f.peer} {
		stats, err := battle.PlayerStatistics(session.routingPlayerID())
		if err != nil || stats.KillCount != prior {
			f.t.Fatalf("BUSINESS_FAIL: pre-stage statistics uin=%d stats=%+v err=%v", session.UIN, stats, err)
		}
	}
	var sent uint32
	for _, group := range rule.NPCDropGroups {
		if battle.HasParticipant(group.BossID) {
			f.t.Fatal("FIXTURE_ERROR: NPC type collides with current human actor")
		}
		for instance := 0; instance < int(group.BossCount); instance++ {
			f.reports++
			tag := uint32(100000 + f.reports)
			body, err := (game.PlayerDeathEvent{PlayerID: group.BossID, ClientTime: uint32(10000 + f.reports), PosX: 40, PosY: 80}).MarshalNetworkBinary()
			if err != nil {
				f.t.Fatal("FIXTURE_ERROR: NPC report encoding:", err)
			}
			if mapID == 1648 && sent+1 == expected {
				if !f.finalReportAt.IsZero() {
					f.t.Fatal("FIXTURE_ERROR: final report timing was already captured")
				}
				// time.Now retains Go's monotonic component. This is immediately
				// before the last real report dispatch, not after its ACK. The
				// checked interval ends at each actual GAME_OVER write return;
				// it is an external observation, not exact internal timer duration.
				f.finalReportAt = time.Now()
			}
			f.event(tag, game.NotifyPlayerDieEvent, body)
			f.deathACKs = append(f.deathACKs, crossmodeDeathACK{uin: f.owner.UIN, tag: tag, body: bytes.Clone(body)})
			f.waitDeathACK(tag, body)
			sent++
			for _, session := range []*connectionSession{f.owner, f.peer} {
				stats, err := battle.PlayerStatistics(session.routingPlayerID())
				if err != nil || stats.KillCount != prior+sent {
					f.t.Fatalf("BUSINESS_FAIL: ordinary NPC accounting map=%d report=%d stats=%+v err=%v", mapID, sent, stats, err)
				}
			}
		}
	}
	if sent != expected {
		f.t.Fatalf("FIXTURE_ERROR: group reports=%d expected=%d", sent, expected)
	}
	f.t.Logf("NPC_REPORTS_ACCEPTED map=%d reports=%d source=public_BossID_BossCount independent_native_truth=false", mapID, sent)
}

func (f *crossmodeFixture) members() roomstate.Snapshot {
	f.t.Helper()
	var snapshot roomstate.Snapshot
	for _, expected := range []*connectionSession{f.owner, f.peer} {
		f.server.liveMu.RLock()
		count, exact := 0, false
		for _, session := range f.server.liveSessions {
			if session.liveUIN.Load() == expected.UIN {
				count++
				exact = exact || session == expected
			}
		}
		f.server.liveMu.RUnlock()
		member, room, present := f.server.worldState().PlayerRoom(expected.UIN)
		expected.mu.Lock()
		projectedRoom := expected.RoomID
		expected.mu.Unlock()
		if count != 1 || !exact || expected.transportClosed.Load() || !present || member.RoomID != 7 || projectedRoom != 7 ||
			member.PlayerID != expected.routingPlayerID() || expected.liveRoomID.Load() != 7 || len(room.Members) != 2 || room.OwnerID != f.owner.routingPlayerID() {
			f.t.Fatalf("BUSINESS_FAIL: current owner/member/actor mismatch uin=%d count=%d exact=%t present=%t binding=%+v room=%+v", expected.UIN, count, exact, present, member, room)
		}
		snapshot = room
	}
	if f.owner.routingPlayerID() == f.peer.routingPlayerID() {
		f.t.Fatal("BUSINESS_FAIL: duplicate authoritative actors")
	}
	for _, link := range f.links {
		f.server.roomPeerUDPMu.Lock()
		presence, found := f.server.roomPeerUDPPresence[link.actor.UIN]
		f.server.roomPeerUDPMu.Unlock()
		if !found || presence.Session != link.actor || presence.PlayerID != link.actor.routingPlayerID() || !sameDeliveryACKEndpoint(presence.Address, link.actorUDP.LocalAddr().(*net.UDPAddr)) {
			f.t.Fatalf("BUSINESS_FAIL: same-socket presence/owner changed uin=%d found=%t", link.actor.UIN, found)
		}
	}
	return snapshot
}

func (f *crossmodeFixture) waitPreparing(timeout time.Duration) {
	f.t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		state := f.members()
		ready := state.Phase == roomstate.PhasePreparing && state.ActiveGameID == 0
		for _, session := range []*connectionSession{f.owner, f.peer} {
			session.mu.Lock()
			ready = ready && session.CurrentGameID == 0 && session.CurrentStageGameID == 0 && session.CurrentMapID == 0
			session.mu.Unlock()
		}
		if ready {
			return
		}
		if time.Now().After(deadline) {
			f.t.Fatalf("FIXTURE_INCOMPLETE: real settlement/projection did not finish: %+v", state)
		}
		time.Sleep(time.Millisecond)
	}
}

func crossmodeTCPFrames(t *testing.T, connection *roundDispatchWrittenConn) ([]crossmodeTCPFrame, bool) {
	t.Helper()
	stream, _ := connection.snapshot()
	var frames []crossmodeTCPFrame
	endOffset := 0
	for len(stream) > 0 {
		if len(stream) < 4 {
			return frames, true
		}
		length := int(binary.BigEndian.Uint32(stream[:4]))
		if length < 4 || length > 1<<20 {
			t.Fatalf("BUSINESS_FAIL: invalid actual TCP frame length=%d", length)
		}
		if length > len(stream) {
			return frames, true
		}
		packet, err := game.InspectLocalPacket(stream[:length])
		if err != nil {
			t.Fatal("BUSINESS_FAIL: undecodable actual TCP write:", err)
		}
		endOffset += length
		frames = append(frames, crossmodeTCPFrame{LocalPacketInspection: packet, endOffset: endOffset})
		stream = stream[length:]
	}
	return frames, false
}

func (f *crossmodeFixture) waitTCP(timeout time.Duration) {
	f.t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		complete := true
		for receiver, connection := range f.written {
			frames, partial := crossmodeTCPFrames(f.t, connection)
			index := 0
			for _, packet := range frames {
				var kind string
				var begin game.GameBeginData
				var over game.GameOverData
				var npc game.CreatePVENPCBoss
				var err error
				if packet.Command == game.GameBeginNotifyCommand {
					kind = "begin"
					begin, err = game.ParseLengthPrefixedGameBeginDataNetwork(packet.Payload)
				} else if packet.Command == game.GameEventNotifyCommand {
					var event game.NotifyGameEvent
					event, err = game.ParseNotifyGameEventPayload(packet.Payload)
					if err == nil {
						switch event.Schema {
						case game.NotifyGameNextMap:
							kind = "next"
							begin, err = game.ParseGameBeginDataNetwork(event.Body)
						case game.NotifyGameOverEvent:
							kind = "over"
							over, err = game.ParseGameOverData(event.Body)
						case game.CreatePVENPCBossEvent:
							kind = "npc"
							npc, err = game.ParseCreatePVENPCBossNetwork(event.Body)
						}
					}
				}
				if err != nil {
					f.t.Fatal("BUSINESS_FAIL: malformed actual TCP boundary:", err)
				}
				if kind == "" {
					continue
				}
				if index >= len(f.boundaries) || kind != f.boundaries[index].kind {
					f.t.Fatalf("BUSINESS_FAIL: unexpected/duplicate/out-of-order boundary receiver=%d index=%d kind=%s", receiver, index, kind)
				}
				want := f.boundaries[index]
				if kind == "begin" || kind == "next" {
					if begin.GameID != want.gameID || begin.MapID != want.mapID || begin.ArbitratorPlayerID != f.owner.routingPlayerID() || len(begin.Players) != 2 {
						f.t.Fatalf("BUSINESS_FAIL: scene boundary receiver=%d index=%d got=%+v want=%+v", receiver, index, begin, want)
					}
					seen := make(map[uint16]bool)
					for _, player := range begin.Players {
						team := byte(1)
						if want.mapID == 1210 && player.PlayerID == f.peer.routingPlayerID() {
							team = 2
						}
						if seen[player.PlayerID] || (player.PlayerID != f.owner.routingPlayerID() && player.PlayerID != f.peer.routingPlayerID()) || player.TeamID != team {
							f.t.Fatal("BUSINESS_FAIL: actual scene actor/team roster mismatch")
						}
						seen[player.PlayerID] = true
					}
				} else if kind == "over" {
					if want.mode == game.SettlementGameModeAdventure {
						completedAt, found := f.writeTiming[receiver].completedWriteAt(packet.endOffset)
						if f.finalReportAt.IsZero() || !found || completedAt.IsZero() {
							f.t.Fatal("FIXTURE_ERROR: actual final GAME_OVER lacks report/write timing evidence")
						}
						elapsed := completedAt.Sub(f.finalReportAt)
						if elapsed >= 5*time.Second {
							f.t.Fatalf("BUSINESS_FAIL: final GAME_OVER retained an extra loot wait receiver=%d elapsed=%s", receiver, elapsed)
						}
						f.finalGameOverAt[receiver] = completedAt
					}
					if len(over.Results) != 2 || over.GameMode != want.mode {
						f.t.Fatal("BUSINESS_FAIL: actual settlement category/roster mismatch")
					}
					seen := make(map[uint16]bool)
					for _, result := range over.Results {
						outcome := game.GameResultWin
						if want.mode == game.SettlementGameModeCompetitive && result.PlayerID == f.peer.routingPlayerID() {
							outcome = game.GameResultLoss
						}
						if seen[result.PlayerID] || (result.PlayerID != f.owner.routingPlayerID() && result.PlayerID != f.peer.routingPlayerID()) || result.Result != outcome {
							f.t.Fatal("BUSINESS_FAIL: actual settlement participant/outcome mismatch")
						}
						seen[result.PlayerID] = true
					}
				} else {
					rule, ok := f.server.adventureRules.Stage(want.mapID)
					if !ok || len(npc.Bosses) != len(rule.NPCDropGroups) {
						f.t.Fatal("BUSINESS_FAIL: actual NPC initialization group count")
					}
					for i, group := range rule.NPCDropGroups {
						if npc.Bosses[i].BossID != group.BossID || npc.Bosses[i].BossCount != group.BossCount {
							f.t.Fatal("BUSINESS_FAIL: wrong stage NPC initialization order/types/counts")
						}
					}
				}
				index++
			}
			complete = complete && !partial && index == len(f.boundaries)
		}
		if complete {
			return
		}
		if time.Now().After(deadline) {
			f.t.Fatalf("FIXTURE_INCOMPLETE: missing actual ordered TCP boundaries expected=%d", len(f.boundaries))
		}
		time.Sleep(time.Millisecond)
	}
}

// The actual server reply stream also contains one secure doorway success.
// Its schema is deliberately not in ParseGameEventPayload's client-input
// allowlist. Keep the common envelope length and full DWORD schema checks,
// then admit only this fixture's exact owner/tag/success body. All other
// responses still use the original strict battle-event parser.
func (f *crossmodeFixture) decodeReliableResponse(packet crossmodeTCPFrame) (game.GameEvent, bool) {
	f.t.Helper()
	payload := packet.Payload
	if len(payload) < 14 {
		f.t.Fatalf("BUSINESS_FAIL: reliable response header too short: %d", len(payload))
	}
	objectLength := int(binary.BigEndian.Uint16(payload[8:10]))
	if objectLength < 4 || objectLength > 4096 || len(payload) != 10+objectLength {
		f.t.Fatalf("BUSINESS_FAIL: reliable response object length=%d payload=%d", objectLength, len(payload))
	}
	schema := binary.LittleEndian.Uint32(payload[10:14])
	if schema > 0xffff {
		f.t.Fatalf("BUSINESS_FAIL: reliable response schema is not a uint16: 0x%08X", schema)
	}
	if schema == uint32(game.ResponseGameNextMap) {
		event := game.GameEvent{UIN: binary.BigEndian.Uint32(payload[:4]),
			ClientTag: binary.BigEndian.Uint32(payload[4:8]), Schema: uint16(schema),
			Body: append([]byte(nil), payload[14:]...)}
		if packet.EnvelopeUIN != f.owner.UIN || event.UIN != f.owner.UIN || event.ClientTag != 900001 || !bytes.Equal(event.Body, []byte{0, 0, 0}) {
			f.t.Fatal("BUSINESS_FAIL: secure doorway response differs from exact owner/tag/success body")
		}
		return event, true
	}
	event, err := game.ParseGameEventPayload(payload)
	if err != nil {
		f.t.Fatal("BUSINESS_FAIL: malformed battle ACK:", err)
	}
	return event, false
}

func (f *crossmodeFixture) waitDeathACK(tag uint32, body []byte) {
	f.t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		frames, partial := crossmodeTCPFrames(f.t, f.written[0])
		count := 0
		for _, packet := range frames {
			if packet.Command != game.GameEventRequestCommand {
				continue
			}
			event, doorwayResponse := f.decodeReliableResponse(packet)
			if doorwayResponse {
				continue
			}
			if event.ClientTag != tag {
				continue
			}
			if event.Schema != game.NotifyPlayerDieEvent || event.UIN != f.owner.UIN || !bytes.Equal(event.Body, body) {
				f.t.Fatal("BUSINESS_FAIL: NPC report ACK lost its exact body/identity")
			}
			count++
		}
		if count > 1 {
			f.t.Fatal("BUSINESS_FAIL: duplicate reliable NPC report ACK")
		}
		if count == 1 && !partial {
			return
		}
		if time.Now().After(deadline) {
			f.t.Fatalf("FIXTURE_INCOMPLETE: NPC report ACK missing tag=%d", tag)
		}
		time.Sleep(time.Millisecond)
	}
}

// Recount the final recorded TCP streams, not only the immediate post-report
// snapshot. A late duplicate after a previously successful wait must fail.
// The secure doorway response is audited separately; other valid battle tags
// remain outside the fifteen tracked NPC death ACKs.
func (f *crossmodeFixture) assertFinalDeathACKs() {
	f.t.Helper()
	if len(f.deathACKs) != 15 {
		f.t.Fatalf("FIXTURE_ERROR: saved death reports=%d want=15", len(f.deathACKs))
	}
	expected := make(map[uint32]crossmodeDeathACK, len(f.deathACKs))
	for _, report := range f.deathACKs {
		if _, duplicate := expected[report.tag]; duplicate {
			f.t.Fatal("FIXTURE_ERROR: duplicate generated NPC report tag")
		}
		expected[report.tag] = report
	}
	for receiver, connection := range f.written {
		frames, partial := crossmodeTCPFrames(f.t, connection)
		if partial {
			f.t.Fatal("FIXTURE_INCOMPLETE: final TCP ACK audit ended inside a frame")
		}
		counts := make(map[uint32]int, len(expected))
		doorwayResponses := 0
		for _, packet := range frames {
			if packet.Command != game.GameEventRequestCommand {
				continue
			}
			event, doorwayResponse := f.decodeReliableResponse(packet)
			if doorwayResponse {
				doorwayResponses++
				continue
			}
			report, tracked := expected[event.ClientTag]
			if !tracked {
				continue
			}
			if packet.EnvelopeUIN != report.uin || event.UIN != report.uin || event.Schema != game.NotifyPlayerDieEvent || !bytes.Equal(event.Body, report.body) {
				f.t.Fatalf("BUSINESS_FAIL: final NPC ACK identity/schema/body differs receiver=%d tag=%d", receiver, event.ClientTag)
			}
			counts[event.ClientTag]++
		}
		want := 0
		if receiver == 0 {
			want = 1
		}
		if doorwayResponses != want {
			f.t.Fatalf("BUSINESS_FAIL: final secure doorway response count receiver=%d got=%d want=%d", receiver, doorwayResponses, want)
		}
		for tag := range expected {
			if counts[tag] != want {
				f.t.Fatalf("BUSINESS_FAIL: final NPC ACK count receiver=%d tag=%d got=%d want=%d", receiver, tag, counts[tag], want)
			}
		}
	}
	f.t.Log("FINAL_DEATH_ACKS tags=15 owner_exactly_once=15 peer_copies=0 source=final_actual_TCP_streams")
	f.t.Log("FINAL_DOORWAY_ACK tag=900001 owner_exactly_once=1 peer_copies=0 schema=0x1179 body=000000")
}

func (f *crossmodeFixture) finish() {
	f.t.Helper()
	f.waitPreparing(2 * time.Second)
	f.waitTCP(2 * time.Second)
	f.assertFinalDeathACKs()
	for _, socket := range []*net.UDPConn{f.links[0].actorUDP, f.links[0].peerUDP} {
		if err := socket.SetReadDeadline(time.Now().Add(25 * time.Millisecond)); err != nil {
			f.t.Fatal("FIXTURE_ERROR: final deadline:", err)
		}
		buffer := make([]byte, 4096)
		if n, _, err := socket.ReadFromUDP(buffer); err == nil {
			f.t.Fatalf("BUSINESS_FAIL: extra buffered UDP after exact reads: %x", buffer[:n])
		} else if netErr, ok := err.(net.Error); !ok || !netErr.Timeout() {
			f.t.Fatal("FIXTURE_ERROR: final UDP read:", err)
		}
	}
	f.server.roomPeerUDPMu.Lock()
	presence, sequences := len(f.server.roomPeerUDPPresence), len(f.server.roomPeerUDPSequences)
	f.server.roomPeerUDPMu.Unlock()
	sent := f.links[0].sent + f.links[1].sent
	if f.scenes != 5 || f.completed != 4 || f.reports != 15 || len(f.boundaries) != 11 || sent != 40 || f.server.connection.Load() != 40 ||
		f.links[0].actorReads != 1 || f.links[0].peerReads != 16 || f.links[1].peerReads != 15 || f.links[1].actorReads != 0 || presence != 2 || sequences != 2 {
		f.t.Fatalf("FIXTURE_INCOMPLETE: totals scenes=%d matches=%d reports=%d boundaries=%d sent=%d ingress=%d reads=%d/%d/%d/%d presence=%d sequences=%d",
			f.scenes, f.completed, f.reports, len(f.boundaries), sent, f.server.connection.Load(), f.links[0].actorReads, f.links[0].peerReads, f.links[1].actorReads, f.links[1].peerReads, presence, sequences)
	}
	f.t.Log("ACTUAL_CROSSMODE matches=4 competitive=3 adventure=1 stages=5 doorway=1 npc_reports=15 udp_ingress=40 udp_target_reads=32 begin_each=4 next_each=1 npc_init_each=2 over_each=4 real_native_matches=0")
}
