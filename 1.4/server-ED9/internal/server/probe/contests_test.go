package probe

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/jpeg"
	"io"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"qqtang/internal/game/contests"
	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func contestTestParty(t *testing.T) (*Server, *connectionSession, *match.AdventureBattle) {
	t.Helper()
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "events.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	profile := game.DefaultPlayerProfile()
	profile.PlayerID = 2
	if err = store.Save(t.Context(), 2, profile); err != nil {
		t.Fatal(err)
	}
	server := &Server{playerStore: store, logWriter: io.Discard, liveSessions: make(map[net.Conn]*connectionSession)}
	server.serverLifecycle = newServerLifecycle()
	t.Cleanup(func() {
		server.mu.Lock()
		server.closed = true
		close(server.done)
		server.mu.Unlock()
		server.wg.Wait()
		for _, run := range server.contestRuns {
			run.archive.Close(run.elapsed())
		}
		for _, grant := range server.screenGrants {
			if grant.replay != nil {
				grant.replay.Close()
			}
		}
	})
	owner := &connectionSession{UIN: 2, Profile: profile, localAddress: "127.0.0.1:8000", remoteAddress: "127.0.0.1:9000"}
	owner.liveUIN.Store(2)
	owner.livePlayerID.Store(2)
	owner.contestReady.Store(true)
	owner.contestPlan = &contestPlan{UIN: 2, Kind: contests.Damage, MapID: 1650, PreparedAt: time.Now()}
	if err = server.createSessionRoom(owner, 63, byte(roomstate.GameTypeAdventure)); err != nil {
		t.Fatal(err)
	}
	state, _ := server.worldState().Room(63)
	if err = server.validateSessionRoomStart(owner, state); err != nil {
		t.Fatalf("contest still requires ordinary single-player card: %v", err)
	}
	if _, err = state.StartMatch(99); err != nil {
		t.Fatal(err)
	}
	owner.CurrentGameID = 99
	owner.CurrentStageGameID = 99
	owner.CurrentMapID = 1900
	battle, err := match.NewAdventureBattleWithStage(99, 1900, 42, 1, 2, []match.AdventureParticipant{{PlayerID: 2, RoleID: 1, TeamID: 1}})
	if err != nil {
		t.Fatal(err)
	}
	if err = battle.ConfigureTimeLimit(contests.DamageDuration); err != nil {
		t.Fatal(err)
	}
	if err = server.startContest(owner, battle, game.GameBeginData{GameID: 99, MapID: 1900, SpawnSeed: 41, ItemSeed: 42}); err != nil {
		t.Fatal(err)
	}
	return server, owner, battle
}

func TestContestSoloAdmissionCannotChangeMapOrAdmitPeer(t *testing.T) {
	server, owner, _ := contestTestParty(t)
	state, _ := server.sessionRoom(owner)
	settings := state.Snapshot().Settings
	if settings.Map.MapID != 1900 || settings.GameType != roomstate.GameTypeAdventure {
		t.Fatalf("wrong isolated challenge settings %+v", settings)
	}
	if err := server.updateSessionRoomSettings(owner, 1650, 2, 0); err == nil {
		t.Fatal("event map changed")
	}
	profile := game.DefaultPlayerProfile()
	profile.PlayerID = 3
	peer := &connectionSession{UIN: 3, Profile: profile}
	_, _, err := server.enterSessionRoom(peer, game.EnterRoomRequest{UIN: 3, RoomID: 63})
	if err == nil {
		t.Fatal("a second player entered the solo event")
	}
	if used, err := server.playerStore.ContestAttempts(t.Context(), owner.UIN, time.Now()); err != nil || used != 0 {
		t.Fatalf("damage event consumed speedrun allowance=%d %v", used, err)
	}
	server.contestMu.Lock()
	delete(server.contestRooms, 63)
	server.contestMu.Unlock()
	if err := server.validateContestStart(owner, state.Snapshot()); err == nil {
		t.Fatal("an ordinary room bypassed event admission for the isolated map")
	}
}

func TestContestCaptureAndDamageRequireLiveTicketAndReplayNeedsNoPatrol(t *testing.T) {
	server, owner, _ := contestTestParty(t)
	parts := strings.Split(server.executeSpectatorScreenCommand(owner, []string{"screen", "source"}), "|")
	if len(parts) != 6 {
		t.Fatal(parts)
	}
	call := func(kind byte, payload []byte) []byte {
		return server.spectatorScreenReply("127.0.0.1:9300", screenRequest(parts[3], kind, payload))
	}
	if demand := string(call('Q', nil)); demand != "S" && demand != "B" {
		t.Fatal("challenge recording depends on a live viewer")
	}
	var frame bytes.Buffer
	if err := jpeg.Encode(&frame, image.NewRGBA(image.Rect(0, 0, 600, 520)), nil); err != nil {
		t.Fatal(err)
	}
	rawAsset, encodedAsset := sceneTestAsset(t)
	if response := sceneTestUpload(t, server, parts[3], 'A', 1, encodedAsset, 58000); response != 'S' && response != 'B' {
		t.Fatal("material rejected")
	}
	for index := uint32(1); index <= 2; index++ {
		server.screenMu.Lock()
		server.screenGrants[parts[3]].scene.at = time.Time{}
		server.screenMu.Unlock()
		if response := sceneTestUpload(t, server, parts[3], 'S', index+1, sceneTestZip(t, sceneTestFrame(index, rawAsset[4:36])), 58000); response != 'S' && response != 'B' {
			t.Fatal("drawing snapshot rejected")
		}
	}
	// A drawing-capable renderer commits the first complete scene. Later JPEG
	// proof frames remain usable by live viewers without changing the archive.
	for index := 0; index < 2; index++ {
		server.screenMu.Lock()
		server.screenGrants[parts[3]].lastUpload = time.Time{}
		server.screenMu.Unlock()
		if reply := string(call('P', frame.Bytes())); reply != "S" && reply != "B" {
			t.Fatal("valid frame rejected")
		}
	}
	hit := func(seq, tick, amount uint32) []byte {
		payload := binary.BigEndian.AppendUint32(nil, seq)
		payload = binary.BigEndian.AppendUint32(payload, tick)
		return binary.BigEndian.AppendUint32(payload, amount)
	}
	if string(call('D', hit(1, 15, 35500))) != "A" {
		t.Fatal("damage rejected")
	}
	if string(call('D', hit(1, 15, 35500))) != "A" {
		t.Fatal("retry not idempotent")
	}
	if string(server.spectatorScreenReply("192.0.2.1:1", screenRequest(parts[3], 'D', hit(2, 20, 99999)))) != "E" {
		t.Fatal("foreign damage accepted")
	}
	r := server.contest(99)
	if r.result.Damage != 35500 {
		t.Fatalf("damage counted twice: %d", r.result.Damage)
	}
	server.executeContestCommand(owner, []string{"events", "attest", r.result.ID, "1", "35500", "0"})
	r.mu.Lock()
	r.finishingAt = time.Now()
	r.finishStatus = "failed"
	r.mu.Unlock()
	server.finalizeContest(99)
	result, err := server.playerStore.ContestResult(t.Context(), r.result.ID)
	if err != nil || !result.InformationComplete || !result.VideoComplete || result.Damage != 35500 {
		t.Fatalf("final evidence=%+v err=%v", result, err)
	}
	viewer := &connectionSession{UIN: 3, Profile: game.DefaultPlayerProfile(), localAddress: "127.0.0.1:8000", remoteAddress: "127.0.0.1:9010"}
	viewer.liveUIN.Store(3)
	view := strings.Split(server.createContestReplay(viewer, result), "|")
	if len(view) != 7 || view[2] != "VIEW" {
		t.Fatalf("ordinary player replay denied %+v", view)
	}
	server.screenMu.Lock()
	server.screenGrants[view[3]].replayStart = time.Now().Add(-time.Second)
	server.screenMu.Unlock()
	if old := server.spectatorScreenReply("127.0.0.1:9020", screenRequest(view[3], 'V', make([]byte, 4))); string(old) != "E" {
		t.Fatal("legacy viewer silently received a data replay")
	}
	got := server.spectatorScreenReply("127.0.0.1:9020", screenRequest(view[3], 'V', binary.BigEndian.AppendUint32(nil, 0x80000000)))
	if len(got) < 16 || got[0] != 'C' || got[1] != 'A' {
		t.Fatalf("replay frame missing %q", got)
	}
	if got = server.spectatorScreenReply("127.0.0.1:9020", screenRequest(view[3], 'P', frame.Bytes())); string(got) != "E" {
		t.Fatal("replay viewer published")
	}
	server.screenMu.Lock()
	grant := server.screenGrants[view[3]]
	delete(server.screenGrants, view[3])
	server.screenMu.Unlock()
	grant.replay.Close()
}

func TestContestMissingHitSequenceInvalidatesCertification(t *testing.T) {
	server, _, _ := contestTestParty(t)
	r := server.contest(99)
	if server.contestDamage(r, 2, 20, 35500, time.Now()) {
		t.Fatal("gap accepted")
	}
	if r.complete || r.result.Damage != 0 {
		t.Fatalf("gap silently certified %+v", r.result)
	}
	if server.contestDamage(r, 1, 300001, 100, time.Now()) {
		t.Fatal("damage after the five-minute clock counted")
	}
	r.mu.Lock()
	r.finishingAt = time.Now()
	r.finishStatus = "quit"
	r.mu.Unlock()
	server.finalizeContest(99)
	result, err := server.playerStore.ContestResult(t.Context(), r.result.ID)
	if err != nil || result.InformationComplete {
		t.Fatalf("broken attempt certified %+v %v", result, err)
	}
}

func TestContestBossVariantLeavesOrdinarySecondStageUnchanged(t *testing.T) {
	rules, err := mapdata.LoadAdventureRules(filepath.Join("..", "..", "..", "configs", "adventure-rules.json"))
	if err != nil {
		t.Fatal(err)
	}
	server := &Server{adventureRules: rules}
	ordinary, _ := server.adventureStageRule(1650)
	challenge, ok := server.adventureStageRule(1900)
	if !ok || challenge.ExpectedNPCDeaths != 1 || len(challenge.NPCDropGroups) != 1 || challenge.NPCDropGroups[0].BossID != 30104 || challenge.NPCDropGroups[0].BossCount != 1 {
		t.Fatalf("challenge roster=%+v", challenge)
	}
	again, _ := server.adventureStageRule(1650)
	if ordinary.ExpectedNPCDeaths != 3 || again.ExpectedNPCDeaths != 3 || len(again.NPCDropGroups) != 2 {
		t.Fatal("ordinary 1650 roster was changed")
	}
}

func TestContestRecordingKeepsLootTimelineAndExcludesFlushWait(t *testing.T) {
	server, _, _ := contestTestParty(t)
	r := server.contest(99)
	r.kind, r.result.Kind = contests.Speedrun, contests.Speedrun
	r.result.StartedAt = time.Now().Add(-12 * time.Second)
	r.finishingAt = r.result.StartedAt.Add(10 * time.Second)
	if got := r.recordingElapsed(); got != 10000 {
		t.Fatalf("recording includes flush/persistence wait: %d", got)
	}
	r.finishingAt = time.Time{}
	if got := r.recordingElapsed(); got < 12000 || got > 13000 {
		t.Fatalf("loot timeline was compressed: %d", got)
	}
}

func TestContestSpeedrunConsumesAttemptOnlyAfterFormalStart(t *testing.T) {
	server, sessions := lostForestEntryParty(t)
	owner := sessions[0]
	if _, err := server.leaveSessionRoom(sessions[1], roomstate.LeaveVoluntary); err != nil {
		t.Fatal(err)
	}
	owner.contestReady.Store(true)
	owner.contestPlan = &contestPlan{UIN: owner.UIN, Kind: contests.Speedrun, MapID: 1800, PreparedAt: time.Now()}
	server.bindContestRoom(owner, owner.RoomID)
	request := testLocalRoutedPacketWithPayload(t, game.StartGameCommand, 3, 0xffff, owner.RoomID, owner.UIN, nil)
	if _, err := server.prepareAdventureRoomMatchStart(owner, request); err == nil {
		t.Fatal("missing forest entry fee was admitted")
	}
	if attempts, err := server.playerStore.ContestAttempts(t.Context(), owner.UIN, time.Now()); err != nil || attempts != 0 {
		t.Fatalf("failed preparation charged an attempt: %d %v", attempts, err)
	}
	if err := server.playerStore.SetInventoryItem(t.Context(), owner.UIN, game.NewPermanentItemInfo(473, 1)); err != nil {
		t.Fatal(err)
	}
	if _, err := server.prepareAdventureRoomMatchStart(owner, request); err != nil {
		t.Fatal(err)
	}
	if attempts, err := server.playerStore.ContestAttempts(t.Context(), owner.UIN, time.Now()); err != nil || attempts != 1 {
		t.Fatalf("formal start did not charge exactly once: %d %v", attempts, err)
	}
	server.finishContest(owner.CurrentGameID, "quit")
	if attempts, _ := server.playerStore.ContestAttempts(t.Context(), owner.UIN, time.Now()); attempts != 1 {
		t.Fatal("quitting refunded a formal attempt")
	}
}

func TestContestPersistenceRetryKeepsArchiveAndFinalTime(t *testing.T) {
	server, owner, _ := contestTestParty(t)
	r := server.contest(99)
	r.kind, r.result.Kind = contests.Speedrun, contests.Speedrun
	r.finishingAt, r.finishStatus = time.Now(), "cleared"
	ended := r.finishingAt
	// Stop automatic callbacks so this test can inspect the failed write,
	// reopen the same database, and explicitly retry it.
	server.closed = true
	root := server.playerStore.ContestArchiveRoot()
	path := filepath.Join(filepath.Dir(root), "events.sqlite")
	if err := server.playerStore.Close(); err != nil {
		t.Fatal(err)
	}
	server.finalizeContest(99)
	if r.finished || r.finishSnapshot == nil || r.finishSnapshot.ArchiveSHA256 == "" || r.finishRetries != 1 {
		t.Fatal("failed persistence discarded the completed archive")
	}
	digest := r.finishSnapshot.ArchiveSHA256
	store, err := persistence.OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	server.playerStore = store
	server.finalizeContest(99)
	result, err := store.ContestResult(t.Context(), r.id)
	if err != nil || !r.finished || result.ArchiveSHA256 != digest || result.ClearedStages != 1 || !result.FinishedAt.Equal(ended) {
		t.Fatalf("retry changed the result/archive: %+v %v", result, err)
	}
	if _, err = store.StartContest(t.Context(), contests.Result{ID: strings.Repeat("b", 32), UIN: owner.UIN, Kind: contests.Damage, MapID: 1650, StartedAt: ended.Add(time.Second), Status: "running", Metadata: []byte(`{}`)}); err != nil {
		t.Fatalf("completed run still blocks the next challenge: %v", err)
	}
}

func TestContestCourageBonusProjectsOnceIntoSettlementTotal(t *testing.T) {
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "events.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	server := &Server{playerStore: store, logWriter: io.Discard}
	var sessions []*connectionSession
	for _, id := range []uint16{2, 3} {
		profile := game.DefaultPlayerProfile()
		profile.PlayerID = id
		if err = store.Save(t.Context(), uint32(id), profile); err != nil {
			t.Fatal(err)
		}
		sessions = append(sessions, &connectionSession{UIN: uint32(id), Profile: profile})
	}
	yesterday := time.Now().AddDate(0, 0, -1)
	result := contests.Result{ID: strings.Repeat("e", 32), UIN: 2, Kind: contests.Speedrun, MapID: 1649, StartedAt: yesterday.Add(-time.Minute), Status: "running", Metadata: []byte(`{}`)}
	if _, err = store.StartContest(t.Context(), result); err != nil {
		t.Fatal(err)
	}
	if _, err = store.FinishContest(t.Context(), result.ID, persistence.ContestFinish{Status: "cleared", ElapsedMS: 60000, InformationComplete: true, VideoComplete: true, ArchiveSHA256: strings.Repeat("f", 64)}, yesterday); err != nil {
		t.Fatal(err)
	}
	if err = store.SelectContest(t.Context(), 2, result.ID, yesterday); err != nil {
		t.Fatal(err)
	}
	data := game.GameOverData{Results: []game.GameResultData{{PlayerID: 2}, {PlayerID: 3}}}
	for index := range data.Results {
		data.Results[index].Fields = make([]game.GameResultField, game.GameResultKnownFieldCount)
		data.Results[index].Fields[game.GameResultKillFieldIndex].Score = 10000
	}
	server.applyAdventurePetCourageBonus(&data, sessions)
	if rewarded, ordinary := data.Results[0].TotalFieldScore(), data.Results[1].TotalFieldScore(); ordinary == 0 || rewarded != ordinary+ordinary*30/100 {
		t.Fatalf("contest courage display/payout differs: awarded=%d ordinary=%d", rewarded, ordinary)
	}
	if data.Results[0].Fields[game.GameResultKillFieldIndex].Score != 10000 || data.Results[0].Fields[game.GameResultRewardFieldIndex].Score != data.Results[0].TotalFieldScore()-10000 {
		t.Fatal("contest bonus replaced the base rather than the award portion")
	}
}
