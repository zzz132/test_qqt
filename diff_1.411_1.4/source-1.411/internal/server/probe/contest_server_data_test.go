package probe

import (
	"context"
	"encoding/binary"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"qqtang/internal/game/contests"
	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func newServerDataParty(t *testing.T, kind contests.Kind, mapID uint32) (*Server, *connectionSession, *contestRuntime) {
	t.Helper()
	root := os.Getenv("QQT_TEST_CLIENT_ROOT")
	if root == "" {
		t.Fatal("explicit actual candidate resources required")
	}
	config := Config{ClientRoot: root, AdventureRulesPath: filepath.Join("..", "..", "..", "configs", "adventure-rules.json"), Listeners: []ListenerConfig{{Response: ResponseConfig{QQTGameBegin: true}}}}
	// This fixture audits actual map geometry and contest recording. Loading
	// unrelated pet/shop catalogs couples it to a different client's item set.
	catalog, err := mapdata.LoadCatalog(root)
	if err != nil {
		t.Fatal(err)
	}
	rules, err := mapdata.LoadAdventureRules(config.AdventureRulesPath)
	if err != nil {
		t.Fatal(err)
	}
	if err = catalog.AddAdventureStageVariant(contests.DamageClientMapID, contests.DamageMapID); err != nil {
		t.Fatal(err)
	}
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "accounts.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	profile := game.DefaultPlayerProfile()
	profile.PlayerID = 2
	if err = store.Save(t.Context(), 2, profile); err != nil {
		t.Fatal(err)
	}
	server := &Server{config: config, playerStore: store, mapCatalog: catalog, adventureRules: rules, logWriter: io.Discard, liveSessions: map[net.Conn]*connectionSession{}}
	server.serverLifecycle = newServerLifecycle()
	t.Cleanup(func() {
		server.mu.Lock()
		server.closed = true
		close(server.done)
		server.mu.Unlock()
		server.wg.Wait()
		for _, r := range server.contestRuns {
			r.archive.Close(r.elapsed())
			if r.serverData != nil {
				facts, e := server.contestServerDataFacts(r)
				if e == nil {
					r.serverData.Close(r.recordingElapsed(), contests.ServerDataEnd{}, facts)
				}
			}
		}
		for _, g := range server.screenGrants {
			if g.replay != nil {
				g.replay.Close()
			}
		}
	})
	owner := &connectionSession{UIN: 2, Profile: profile, localAddress: "127.0.0.1:8000", remoteAddress: "127.0.0.1:9000"}
	owner.liveUIN.Store(2)
	owner.livePlayerID.Store(2)
	owner.contestReady.Store(true)
	owner.contestPlan = &contestPlan{UIN: 2, Kind: kind, MapID: mapID, PreparedAt: time.Now()}
	if err = server.createSessionRoom(owner, 63, byte(roomstate.GameTypeAdventure)); err != nil {
		t.Fatal(err)
	}
	room, _ := server.worldState().Room(63)
	if _, err = room.StartMatch(99); err != nil {
		t.Fatal(err)
	}
	clientMap := mapID
	if kind == contests.Damage {
		clientMap = contests.DamageClientMapID
	}
	owner.CurrentGameID, owner.CurrentStageGameID, owner.CurrentMapID = 99, 99, clientMap
	stage, ok := server.mapCatalog.Map(clientMap)
	if !ok {
		t.Fatal("actual stage missing")
	}
	rule, ok := server.adventureStageRule(clientMap)
	if !ok {
		t.Fatal("actual NPC rule missing")
	}
	battle, err := match.NewAdventureBattleWithStage(99, clientMap, 42, rule.ExpectedNPCDeaths, 2, []match.AdventureParticipant{{UIN: 2, PlayerID: 2, RoleID: 1, TeamID: 1}})
	if err != nil {
		t.Fatal(err)
	}
	if kind == contests.Damage {
		if err = battle.ConfigureTimeLimit(contests.DamageDuration); err != nil {
			t.Fatal(err)
		}
	}
	server.battles = map[uint32]*match.AdventureBattle{99: battle}
	begin := game.GameBeginData{GameID: 99, MapID: clientMap, SpawnSeed: 41, ItemSeed: 42, MapHash: stage.MapHash, Players: []game.PlayerGameInfo{{PlayerID: 2, RoleID: 1}}}
	if kind == contests.LowTier {
		points, combatErr := server.contestCombatPoints(owner, battle.ReplaySnapshot().Players[0].Participant, owner.Profile)
		if combatErr != nil {
			t.Fatal(combatErr)
		}
		begin.Players[0].ExtPoint = points
	}
	if err = server.startContest(owner, battle, begin); err != nil {
		t.Fatal(err)
	}
	run := server.contest(99)
	if run.serverData == nil || run.dataFailed {
		g := run.dataGeometry[clientMap]
		t.Fatalf("real stage data recorder unavailable map%d: data=%v failed=%v error=%s geometry=%dx%d cells%d", clientMap, run.serverData != nil, run.dataFailed, run.dataError, g.Width, g.Height, len(g.Collision))
	}
	return server, owner, run
}
func finishServerDataDamage(t *testing.T, server *Server, owner *connectionSession, run *contestRuntime) contests.Result {
	t.Helper()
	if !server.contestDamage(run, 1, 10, 321, time.Now()) {
		t.Fatal("accepted hit refused")
	}
	replies := server.executeContestCommand(owner, []string{"events", "attest", run.id, "1", "321", "0"})
	if !run.attested {
		t.Fatalf("attestation failed: %v", replies)
	}
	run.finishingAt = time.Now()
	run.finishStatus = "quit"
	if !server.finalizeContestAt(run.gameID, run.finishingAt.Add(3*time.Second), true) {
		t.Fatal("finish did not commit")
	}
	result, err := server.playerStore.ContestResult(t.Context(), run.id)
	if err != nil {
		t.Fatal(err)
	}
	if !result.ServerDataComplete || result.VideoComplete || !result.InformationComplete || result.ServerDataStatus != "complete" {
		t.Fatalf("image-less authoritative proof not valid: %+v", result)
	}
	return result
}
func TestContestServerDataActualMapNoUploadPublishesAndReplays(t *testing.T) {
	server, owner, run := newServerDataParty(t, contests.Damage, contests.DamageMapID)
	result := finishServerDataDamage(t, server, owner, run)
	if out := os.Getenv("QQT_SERVER_DATA_VECTOR_DIR"); out != "" {
		if err := os.WriteFile(filepath.Join(out, "end-complete.txt"), []byte(contestEndRecord(result)), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := server.playerStore.SelectContest(t.Context(), owner.UIN, result.ID, time.Now()); err != nil {
		t.Fatal(err)
	}
	view, err := server.playerStore.ContestBestBoard(t.Context(), contests.Damage, contests.DamageMapID, 0, owner.UIN)
	if err != nil || view.Total != 1 || len(view.Entries) != 1 || view.Entries[0].Rank != 1 || view.Entries[0].Result.ReplayState != "verified" || view.Mine.Entry == nil {
		t.Fatalf("image-less valid data not official: %+v %v", view, err)
	}
	viewer := &connectionSession{UIN: 7, localAddress: "127.0.0.1:8000", remoteAddress: "127.0.0.1:9007"}
	if err = server.playerStore.Save(t.Context(), 7, game.DefaultPlayerProfile()); err != nil {
		t.Fatal(err)
	}
	viewer.liveUIN.Store(7)
	viewer.contestReady.Store(true)
	reply := server.contestReplayMessagesV2(viewer, []string{"events", "replay2", result.ID, "data_1"})
	if len(reply) != 1 {
		t.Fatal(reply)
	}
	p := strings.Split(reply[0], "|")
	if len(p) != 10 || p[2] != "VIEW2" || p[4] != result.ID || p[9] != contests.ServerDataReplayFormat {
		t.Fatalf("not correctly labelled data replay: %v", reply)
	}
	ticket := p[5]
	request := screenRequest(ticket, 'V', binary.BigEndian.AppendUint32(nil, 0x80000000))
	frame := server.spectatorScreenReply("127.0.0.1:9007", request)
	if len(frame) < 15 || frame[0] != 'C' || frame[1] != 'S' {
		t.Fatalf("ordinary authenticated account cannot receive real reconstruction: %x", frame)
	}
	// A second request gets a fresh file handle, clock and ticket. Old grants die.
	viewer.contestReads = contestReadBudget{}
	again := strings.Split(server.createContestReplay(viewer, result), "|")
	if len(again) != 8 || again[3] == ticket {
		t.Fatalf("reconnect did not rotate ticket: %v", again)
	}
	if rejected := server.spectatorScreenReply("127.0.0.1:9007", request); len(rejected) != 1 || rejected[0] != 'E' {
		t.Fatalf("revoked old ticket accepted: %x", rejected)
	}
	badRun := result
	badRun.ID = strings.Repeat("f", 32)
	if msg := server.createContestReplay(viewer, badRun); !strings.Contains(msg, "|ERR|") {
		t.Fatalf("wrong-run file served: %s", msg)
	}
	t.Logf("real map=%d grid=%dx%d damage=%d rank=%d VIEW2 fields=%d ticket rotated, original VideoComplete=%v", result.CurrentMapID, run.dataGeometry[result.CurrentMapID].Width, run.dataGeometry[result.CurrentMapID].Height, result.Damage, view.Entries[0].Rank, len(p), result.VideoComplete)
}
func TestContestServerDataGapAndMissingAttestationRemainUnranked(t *testing.T) {
	for _, tc := range []string{"gap", "missing-attestation"} {
		t.Run(tc, func(t *testing.T) {
			server, _, run := newServerDataParty(t, contests.Damage, contests.DamageMapID)
			if !server.contestDamage(run, 1, 10, 100, time.Now()) {
				t.Fatal("first damage rejected")
			}
			if tc == "gap" {
				if server.contestDamage(run, 3, 30, 100, time.Now()) {
					t.Fatal("sequence gap accepted")
				}
			}
			run.finishingAt = time.Now()
			run.finishStatus = "quit"
			server.finalizeContestAt(run.gameID, run.finishingAt.Add(10*time.Second), true)
			result, err := server.playerStore.ContestResult(context.Background(), run.id)
			if err != nil {
				t.Fatal(err)
			}
			if result.ServerDataComplete || result.InformationComplete || contests.HistoricalState(result) == "ranked" {
				t.Fatalf("incomplete audit published: %+v", result)
			}
			if result.ServerDataStatus != "failed" {
				t.Fatalf("failed recorder left forever pending: %s", result.ServerDataStatus)
			}
			if out := os.Getenv("QQT_SERVER_DATA_VECTOR_DIR"); out != "" {
				if err := os.WriteFile(filepath.Join(out, "end-incomplete.txt"), []byte(contestEndRecord(result)), 0600); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestContestServerDataNPCRequestIdempotenceKeepsSameKindEntities(t *testing.T) {
	server, owner, run := newServerDataParty(t, contests.Speedrun, 1601)
	if run.battle.ReplaySnapshot().ExpectedNPCDeaths < 3 {
		t.Fatal("real fixture needs multiple NPC objectives")
	}
	death := game.PlayerDeathEvent{PlayerID: 30001, ClientTime: 100, PosX: 80, PosY: 80}
	makePacket := func(tag uint32) []byte {
		body, err := death.MarshalNetworkBinary()
		if err != nil {
			t.Fatal(err)
		}
		payload, err := game.MarshalGameEventPayload(owner.UIN, tag, game.NotifyPlayerDieEvent, body)
		if err != nil {
			t.Fatal(err)
		}
		return testLocalRoutedPacketWithPayload(t, game.GameEventRequestCommand, 3, 0xffff, owner.RoomID, owner.UIN, payload)
	}
	first := makePacket(1)
	if _, err := server.handleAdventureNPCDeath(owner, first, death, run.battle, adventureDeathDispatchResult{}); err != nil {
		t.Fatal(err)
	}
	if run.battle.ReplaySnapshot().NPCDeaths != 1 || run.dataFailed {
		t.Fatal("first accepted NPC event missing")
	}
	duplicate, err := server.handleAdventureNPCDeath(owner, first, death, run.battle, adventureDeathDispatchResult{})
	if err != nil || !strings.Contains(duplicate.result, "duplicate_not_counted") || run.battle.ReplaySnapshot().NPCDeaths != 1 || run.dataFailed {
		t.Fatalf("exact reliable request duplicated progress: %+v %v", duplicate, err)
	}
	// Even an identical kind/time/position is allowed when it is a different
	// reliable request identity; NPC template IDs are not unique entity IDs.
	if _, err = server.handleAdventureNPCDeath(owner, makePacket(2), death, run.battle, adventureDeathDispatchResult{}); err != nil {
		t.Fatal(err)
	}
	if run.battle.ReplaySnapshot().NPCDeaths != 2 || run.dataFailed {
		t.Fatal("different same-kind request was suppressed")
	}
	// A new stage seed scopes identity independently; no ordinary room is changed.
	original := run.battle
	replacement, err := match.NewAdventureBattleWithStage(run.gameID, 1601, 43, original.ReplaySnapshot().ExpectedNPCDeaths, 2, []match.AdventureParticipant{{UIN: 2, PlayerID: 2, RoleID: 1, TeamID: 1}})
	if err != nil {
		t.Fatal(err)
	}
	run.battle = replacement
	fresh, release := server.reserveContestNPCDeath(owner, replacement, first, death)
	if !fresh {
		t.Fatal("new stage seed inherited old exact-request token")
	}
	release(false)
	run.battle = original
	run.finishingAt = time.Now()
	run.finishStatus = "quit"
	server.finalizeContestAt(run.gameID, run.finishingAt, false)
	result, err := server.playerStore.ContestResult(t.Context(), run.id)
	if err != nil || !result.ServerDataComplete {
		t.Fatalf("valid accepted NPC ledger incomplete %+v %v", result, err)
	}
	r, err := contests.OpenServerDataReplayContext(t.Context(), server.playerStore.ContestArchiveRoot(), result)
	if err != nil {
		t.Fatal(err)
	}
	r.Close()
}
func TestContestServerDataRejectedBossDeathLeavesValidDamageLedger(t *testing.T) {
	server, owner, run := newServerDataParty(t, contests.Damage, contests.DamageMapID)
	if _, err := server.handleAdventureNPCDeath(owner, nil, game.PlayerDeathEvent{PlayerID: 30104}, run.battle, adventureDeathDispatchResult{}); err == nil {
		t.Fatal("damage boss death accepted")
	}
	if run.battle.ReplaySnapshot().NPCDeaths != 0 || run.dataFailed {
		t.Fatal("rejected event changed progress or poisoned proof")
	}
	finishServerDataDamage(t, server, owner, run)
}

func TestContestServerDataImageFailureDoesNotEraseValidAuthority(t *testing.T) {
	server, owner, run := newServerDataParty(t, contests.Damage, contests.DamageMapID)
	server.contestCapture(run, time.Now(), []byte{0xff, 0xd8, 0x01, 0x02})
	if !run.videoFailed || !run.complete || run.dataFailed {
		t.Fatal("image and independent authority flags were mixed")
	}
	finishServerDataDamage(t, server, owner, run)
}

type contestAuditPauseContext struct {
	context.Context
	once             sync.Once
	entered, release chan struct{}
}

func (c *contestAuditPauseContext) Err() error {
	var pcs [64]uintptr
	n := runtime.Callers(2, pcs[:])
	frames := runtime.CallersFrames(pcs[:n])
	for {
		f, more := frames.Next()
		if strings.Contains(f.Function, "contests.OpenServerDataReplayContext") {
			c.once.Do(func() {
				close(c.entered)
				select {
				case <-c.release:
				case <-c.Context.Done():
				}
			})
			break
		}
		if !more {
			break
		}
	}
	return c.Context.Err()
}
func TestContestServerDataPausedDeepAuditDoesNotBlockOtherRoomScreen(t *testing.T) {
	server, owner, run := newServerDataParty(t, contests.Damage, contests.DamageMapID)
	a := strings.Split(server.executeSpectatorScreenCommand(owner, []string{"screen", "source"}), "|")
	if len(a) != 6 {
		t.Fatal(a)
	}
	aTicket := a[3]
	if reply := server.spectatorScreenReply(owner.remoteAddress, screenRequest(aTicket, 'Q', nil)); len(reply) != 1 || reply[0] == 'E' {
		t.Fatalf("initial source rejected: %x", reply)
	}
	run.mu.Lock()
	run.recordingProbeAt = time.Now().Add(-2100 * time.Millisecond)
	run.mu.Unlock()
	if reply := server.spectatorScreenReply(owner.remoteAddress, screenRequest(aTicket, 'Q', nil)); len(reply) != 1 || reply[0] != 'A' {
		t.Fatalf("fixed fallback deadline not reached: %x", reply)
	}
	otherProfile := game.DefaultPlayerProfile()
	otherProfile.PlayerID = 3
	if err := server.playerStore.Save(t.Context(), 3, otherProfile); err != nil {
		t.Fatal(err)
	}
	other := &connectionSession{UIN: 3, Profile: otherProfile, localAddress: "127.0.0.1:8000", remoteAddress: "127.0.0.1:9303"}
	other.liveUIN.Store(3)
	other.livePlayerID.Store(3)
	if err := server.createSessionRoom(other, 64, byte(roomstate.GameTypeAdventure)); err != nil {
		t.Fatal(err)
	}
	otherRoom, _ := server.sessionRoom(other)
	if _, err := otherRoom.StartMatch(100); err != nil {
		t.Fatal(err)
	}
	other.CurrentGameID, other.CurrentStageGameID, other.CurrentMapID = 100, 100, 1601
	b := strings.Split(server.executeSpectatorScreenCommand(other, []string{"screen", "source"}), "|")
	if len(b) != 6 {
		t.Fatal(b)
	}
	bTicket := b[3]
	if !server.contestDamage(run, 1, 10, 321, time.Now()) {
		t.Fatal("hit rejected")
	}
	server.executeContestCommand(owner, []string{"events", "attest", run.id, "1", "321", "0"})
	server.finishContest(run.gameID, "quit")
	room, _ := server.sessionRoom(owner)
	if _, err := room.CompleteMatch(run.gameID); err != nil {
		t.Fatal(err)
	}
	run.mu.Lock()
	elapsed, recording := run.elapsed(), run.recordingElapsed()
	summary, complete, err := server.closeContestServerData(run, "quit", elapsed, recording)
	if err != nil || !complete {
		run.mu.Unlock()
		t.Fatalf("real proof seal failed: %v", err)
	}
	finish := persistence.ContestFinish{Status: "quit", ElapsedMS: elapsed, RecordingMS: recording, CurrentMapID: run.result.CurrentMapID, Damage: run.result.Damage, InformationComplete: true, ServerDataComplete: true, ServerDataSHA256: summary.SHA256, ServerDataStatus: "complete"}
	run.finishSnapshot = &finish
	run.mu.Unlock()
	pause := &contestAuditPauseContext{Context: t.Context(), entered: make(chan struct{}), release: make(chan struct{})}
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(pause.release) }) }
	auditDone := make(chan error, 1)
	go func() {
		// Exactly the production finalizer's private-lock boundary, with its real
		// persistence/deep-verifier call paused by a cancellable Context.Err.
		run.mu.Lock()
		_, saveErr := server.playerStore.FinishContest(pause, run.id, finish, run.finishingAt)
		run.mu.Unlock()
		auditDone <- saveErr
	}()
	defer func() {
		release()
		select {
		case err := <-auditDone:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(3 * time.Second):
			t.Error("deep audit did not release")
		}
	}()
	select {
	case <-pause.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("real deep verifier was not reached")
	}
	requestFast := func(who *connectionSession, ticket string, kind byte, payload []byte) []byte {
		t.Helper()
		done := make(chan []byte, 1)
		go func() { done <- server.spectatorScreenReply(who.remoteAddress, screenRequest(ticket, kind, payload)) }()
		select {
		case reply := <-done:
			return reply
		case <-time.After(200 * time.Millisecond):
			release()
			t.Fatalf("room%d %c waited behind another run deep audit", who.RoomID, kind)
			return nil
		}
	}
	if reply := requestFast(other, bTicket, 'Q', nil); len(reply) != 1 || reply[0] == 'E' {
		t.Fatalf("other real room heartbeat failed: %x", reply)
	}
	if reply := requestFast(owner, aTicket, 'Q', nil); len(reply) != 1 || reply[0] != 'A' {
		t.Fatalf("same-run fixed fallback/grace failed: %x", reply)
	}
	_, asset := sceneTestAsset(t)
	packet := []byte{'A'}
	packet = binary.BigEndian.AppendUint32(packet, 1)
	packet = binary.BigEndian.AppendUint32(packet, uint32(len(asset)))
	packet = binary.BigEndian.AppendUint32(packet, 0)
	packet = append(packet, asset...)
	if reply := requestFast(owner, aTicket, 'G', packet); len(reply) != 1 || reply[0] != 'A' {
		t.Fatalf("material activity renewed deadline or blocked: %x", reply)
	}
	// P may queue its per-run capture, but it must release screenMu first.
	pDone := make(chan []byte, 1)
	viewport := reviewViewportJPEG(t)
	go func() {
		pDone <- server.spectatorScreenReply(owner.remoteAddress, screenRequest(aTicket, 'P', viewport))
	}()
	deadline := time.Now().Add(time.Second)
	seenP := false
	for time.Now().Before(deadline) {
		if server.screenMu.TryLock() {
			seenP = len(server.screenGrants[aTicket].frame) > 0
			server.screenMu.Unlock()
			if seenP {
				break
			}
		}
		time.Sleep(time.Millisecond)
	}
	if !seenP {
		release()
		t.Fatal("P held screenMu before queued per-run capture")
	}
	if reply := requestFast(other, bTicket, 'Q', nil); len(reply) != 1 || reply[0] == 'E' {
		t.Fatalf("P capture blocked other room: %x", reply)
	}
	// Atomic projection must never bypass revoked/closed-session authority.
	owner.transportClosed.Store(true)
	if reply := requestFast(owner, aTicket, 'Q', nil); len(reply) != 1 || reply[0] != 'E' {
		t.Fatalf("busy run allowed closed publisher: %x", reply)
	}
	release()
	select {
	case <-pDone:
	case <-time.After(time.Second):
		t.Fatal("queued capture did not drain")
	}
	t.Log("actual public deep-audit pause with run mutex held: independent room Q, same-run Q/G and P global-lock release remain responsive; closed source denied")
}

func TestContestServerDataBusyScreenGrantStillExpiresAndRevokes(t *testing.T) {
	for _, tc := range []struct {
		name     string
		kind     contests.Kind
		age      time.Duration
		finished bool
		allowed  bool
	}{
		{"damage_within_eight_seconds", contests.Damage, 7 * time.Second, false, true},
		{"damage_expired", contests.Damage, 9 * time.Second, false, false},
		{"ordinary_within_three_seconds", contests.Speedrun, 2 * time.Second, false, true},
		{"ordinary_expired", contests.Speedrun, 4 * time.Second, false, false},
		{"committed_run_not_in_grace", contests.Damage, time.Second, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server, owner, _ := contestTestParty(t)
			run := server.contest(99)
			parts := strings.Split(server.executeSpectatorScreenCommand(owner, []string{"screen", "source"}), "|")
			if len(parts) != 6 {
				t.Fatal(parts)
			}
			room, _ := server.sessionRoom(owner)
			if _, err := room.CompleteMatch(99); err != nil {
				t.Fatal(err)
			}
			run.mu.Lock()
			run.kind, run.finishingAt, run.finished = tc.kind, time.Now().Add(-tc.age), tc.finished
			run.publishScreenStateLocked()
			var unlock sync.Once
			defer unlock.Do(run.mu.Unlock)
			query := func() []byte {
				t.Helper()
				done := make(chan []byte, 1)
				go func() { done <- server.spectatorScreenReply(owner.remoteAddress, screenRequest(parts[3], 'Q', nil)) }()
				select {
				case reply := <-done:
					return reply
				case <-time.After(200 * time.Millisecond):
					unlock.Do(run.mu.Unlock)
					t.Fatal("screen validation waited for busy private run")
					return nil
				}
			}
			reply := query()
			if (len(reply) == 1 && reply[0] != 'E') != tc.allowed {
				t.Fatalf("bounded grace got %x allowed=%t", reply, tc.allowed)
			}
			if tc.allowed {
				owner.transportClosed.Store(true)
				if reply = query(); len(reply) != 1 || reply[0] != 'E' {
					t.Fatalf("grace bypassed closed-session revocation: %x", reply)
				}
			}
		})
	}
}
