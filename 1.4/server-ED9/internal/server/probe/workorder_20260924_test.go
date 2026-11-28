package probe

import (
	"context"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"qqtang/internal/clientdata/sceneelement"
	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/capture"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestWorkorderLocalReleaseConfiguration(t *testing.T) {
	root := os.Getenv("QQT_TEST_RELEASE_ROOT")
	if root == "" {
		t.Skip("set QQT_TEST_RELEASE_ROOT to check the built local distribution")
	}
	config, err := LoadConfig(filepath.Join(root, "configs", "server-directory-local-ui.json"))
	if err != nil {
		t.Fatal(err)
	}
	if config.NetworkSettings.Mode != "local" || config.NetworkSettings.ServerIP != "127.0.0.1" || config.NetworkSettings.ClientServerIP != "127.0.0.1" {
		t.Fatalf("local distribution endpoints: %+v", config.NetworkSettings)
	}
	if config.DailyPointRules.MinimumRoundSeconds != 30 || config.DailyPointRules.ShortRoundPoints != 2 {
		t.Fatalf("stale short-round configuration: %+v", config.DailyPointRules)
	}
}

func TestOldShortRoundConfigUpgradesWithoutChangingAddressOrCaps(t *testing.T) {
	for _, old := range []string{`{}`, `{"minimum_round_seconds":30,"short_round_points":1,"daily_cap":100000,"full_rate_points":50000,"above_rate_percent":50}`} {
		path := filepath.Join(t.TempDir(), "server.json")
		data := `{"daily_point_rules":` + old + `,"listeners":[{"name":"game","network":"tcp","address":"127.0.0.1:18000","response":{}}]}`
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		config, err := LoadConfig(path)
		if err != nil {
			t.Fatal(err)
		}
		if config.DailyPointRules.MinimumRoundSeconds != 30 || config.DailyPointRules.ShortRoundPoints != 2 || config.Listeners[0].Address != "127.0.0.1:18000" {
			t.Fatalf("bad upgrade: %+v", config.DailyPointRules)
		}
		if strings.Contains(old, "100000") && config.DailyPointRules.DailyCap != 100000 {
			t.Fatal("cap overwritten")
		}
	}
}

func TestShortRoundTwoPointsBoundaryAndEffects(t *testing.T) {
	server := &Server{config: Config{DailyPointRules: DailyPointRules{MinimumRoundSeconds: 30, ShortRoundPoints: 2}}}
	for _, base := range []uint32{25, 30, 50, 1200} {
		for _, ms := range []uint32{1, 29999, 30000, 30001, 0} {
			want := base
			if ms > 0 && ms <= 30000 {
				want = 2
			}
			if got := server.applyDailyPointRules(nil, base, ms); got != want {
				t.Fatalf("base=%d time=%d got=%d want=%d", base, ms, got, want)
			}
		}
	}
}

func TestRandomCommandsAndArbitraryColors(t *testing.T) {
	server := &Server{logWriter: io.Discard}
	owner := &connectionSession{UIN: 1000001, Profile: game.DefaultPlayerProfile()}
	if err := server.createSessionRoom(owner, 1, byte(roomstate.GameTypeCompetitiveNoItem)); err != nil {
		t.Fatal(err)
	}
	state, _ := server.sessionRoom(owner)
	for input, want := range map[string]string{"开启随机队友": "random-teams on", "/关闭随机队友": "random-teams off", " 开启随机地图 ": "random-map on", "/qqt random-map 13": "random-map 13"} {
		if got, ok := normalizePlayerFeatureCommand(input); !ok || got != want {
			t.Fatalf("%q -> %q %t", input, got, ok)
		}
	}
	if _, ok := normalizePlayerFeatureCommand("请开启随机队友吧"); ok {
		t.Fatal("ordinary chat executed as command")
	}
	if err := server.updateSessionRoomTeam(owner, 8); err != nil {
		t.Fatal(err)
	}
	server.executePlayerFeatureCommand(owner, "random-teams on")
	if err := server.updateSessionRoomTeam(owner, 8); err == nil {
		t.Fatal("random teams accepted non-red/blue color")
	}
	server.executePlayerFeatureCommand(owner, "random-map on")
	if !state.Snapshot().Settings.RandomCompetitivePool || !state.Snapshot().Settings.RandomTeams {
		t.Fatal("random options not enabled")
	}
	if err := server.updateSessionRoomRandomMap(owner, 0, 0); err != nil {
		t.Fatal(err)
	}
	if !state.Snapshot().Settings.RandomCompetitivePool {
		t.Fatal("native random selection cleared pool")
	}
	server.executePlayerFeatureCommand(owner, "random-teams off")
	if err := server.updateSessionRoomTeam(owner, 8); err != nil {
		t.Fatal(err)
	}
	server.executePlayerFeatureCommand(owner, "random-map 13")
	if settings := state.Snapshot().Settings; settings.RandomCompetitivePool || settings.CompetitiveMode != 13 {
		t.Fatalf("single mode: %+v", settings)
	}
}

func TestTankArbitraryTwoColorsPreserveIdentityAndBaseBinding(t *testing.T) {
	players, err := normalizeTankParticipants([]match.CompetitiveParticipant{{PlayerID: 1, TeamID: 8}, {PlayerID: 2, TeamID: 3}})
	if err != nil {
		t.Fatal(err)
	}
	if players[0].TeamID != 3 || players[1].TeamID != 8 {
		t.Fatalf("colors changed: %+v", players)
	}
	bindings := competitiveTankTeamBindings(mapdata.CompetitiveMap{ObjectiveCells: []mapdata.CompetitiveCell{{Row: 2, Col: 8}, {Row: 2, Col: 4}}}, players)
	if bindings[0].BaseTeamID != 3 || bindings[0].SpawnGroup != "A" || bindings[1].BaseTeamID != 8 || bindings[1].SpawnGroup != "B" {
		t.Fatalf("bases: %+v", bindings)
	}
}

func TestBossNormalConclusionDoesNotBlockTCPOrDeferNativeGameOver(t *testing.T) {
	serverConn, clientConn := net.Pipe()
	defer serverConn.Close()
	defer clientConn.Close()
	cap, err := capture.Open(filepath.Join(t.TempDir(), "capture.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer cap.Close()
	server := &Server{capture: cap, logWriter: io.Discard, serverLifecycle: newServerLifecycle()}
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	server.playerStore = store
	defer func() {
		// End the test peer before draining writers; the scheduled result can
		// be followed by a currency refresh that this reader no longer needs.
		clientConn.Close()
		serverConn.Close()
		close(server.done)
		server.wg.Wait()
	}()
	owner := &connectionSession{UIN: 1000001, Profile: game.DefaultPlayerProfile()}
	owner.setUIN(owner.UIN)
	server.registerLiveSession(owner, serverConn, "boss-loot", "local", "remote")
	if err := server.createSessionRoom(owner, 1, byte(roomstate.GameTypeCompetitiveNoItem)); err != nil {
		t.Fatal(err)
	}
	initialPoints := owner.Profile.GameInfo.Point
	if err := store.Save(context.Background(), owner.UIN, owner.Profile); err != nil {
		t.Fatal(err)
	}
	owner.CurrentGameID = 10
	room, _ := server.sessionRoom(owner)
	if _, err := room.StartMatch(10); err != nil {
		t.Fatal(err)
	}
	battle, err := match.NewCompetitiveBattleWithRuleConfig(10, 11, owner.Profile.PlayerID, []match.CompetitiveParticipant{{UIN: owner.UIN, PlayerID: owner.Profile.PlayerID, RoleID: 1, TeamID: 1}}, match.CompetitiveRuleConfig{
		Objective: match.CompetitiveObjectiveBoss, TeamTopology: match.CompetitiveTeamsCooperative, ConclusionPolicy: match.CompetitiveConclusionClientRule,
		BossID: "sailor", BossEntityIDs: []uint16{30001}, BossDeathItems: map[uint16]map[uint32]uint32{30001: {uint32(sceneelement.Experience50): 6}},
	})
	if err != nil {
		t.Fatal(err)
	}
	setCompetitiveElapsedForTest(t, battle, 60_000)
	// Fix the synthetic battle's start day: Boss retains its legacy Friday
	// factor independently of the test machine's current day or a midnight.
	fixedAt := time.Date(2026, time.October, 9, 12, 0, 0, 0, workbookExperienceLocation)
	battle.PinExperiencePolicy(fixedAt, func(at time.Time, mapID uint32, participants []match.CompetitiveParticipant) match.CompetitiveExperiencePolicySnapshot {
		return bossExperienceSnapshot(server.buildWorkbookExperiencePolicy(at, mapID, participants), "sailor")
	})
	server.competitiveBattles = map[uint32]*match.CompetitiveBattle{10: battle}
	policy, ok := battle.ExperiencePolicy()
	if !ok || policy.InitialHumans != 1 || policy.At != fixedAt || policy.BeijingDay != "2026-10-09" {
		t.Fatalf("Boss fixture needs one authenticated human on its fixed Friday: %+v, %t", policy, ok)
	}
	resolution, err := battle.RecordBossDeath(30001)
	if err != nil {
		t.Fatal(err)
	}
	base := competitiveGameOverData(90000, resolution)
	done := make(chan bool, 1)
	scheduledAfter := time.Now()
	go func() {
		done <- server.deliverTCPSequence(tcpSequenceDelivery{connection: serverConn, session: owner, response: []byte("ack"), startFollowUp: []byte("deferred"), startFollowUpDelay: competitiveBossVictoryConclusionDelay, completeCompetitive: true, competitiveRoomSettlement: &competitiveRoomSettlementCommit{Battle: battle, GameOver: base, BossVictory: true}})
	}()
	_ = clientConn.SetReadDeadline(time.Now().Add(time.Second))
	buf := make([]byte, 3)
	if _, err := io.ReadFull(clientConn, buf); err != nil {
		t.Fatal(err)
	}
	select {
	case ok := <-done:
		if !ok {
			t.Fatal("delivery failed")
		}
	case <-time.After(time.Second):
		t.Fatal("Boss delay blocked TCP read loop")
	}
	if recorded, err := battle.RecordNativeSceneReward(owner.Profile.PlayerID, 90001, uint32(sceneelement.Experience50), 40, 60); err != nil || !recorded {
		t.Fatalf("late pickup=%t %v", recorded, err)
	}
	projected := server.competitiveDisplay(base, battle, 0)
	if projected.Results[0].Point != base.Results[0].Point+50 {
		t.Fatal("last-HP score missing")
	}
	// The old 750ms elimination timer cut off the native Boss countdown.
	// Keep the live scene past that boundary, then let normal GAME_OVER close
	// it immediately instead of waiting for the remaining fallback or loot.
	time.Sleep(time.Second)
	if _, active := battle.BossVictoryGraceSignal(); !active {
		t.Fatal("native Boss countdown was cut off before normal GAME_OVER")
	}
	body, err := base.MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	payload, err := game.MarshalGameEventPayload(owner.UIN, 1, game.NotifyGameOverEvent, body)
	if err != nil {
		t.Fatal(err)
	}
	packet := testLocalRoutedPacketWithPayload(t, game.GameEventRequestCommand, 3, 0xffff, owner.Profile.PlayerID, owner.UIN, payload)
	output, err := server.handleMatchGameOver(owner, packet, game.GameEvent{UIN: owner.UIN, Schema: game.NotifyGameOverEvent, Body: body})
	if err != nil || output.handledWithoutResponse || !output.completeCompetitiveAfterSend {
		t.Fatalf("normal native game over was deferred: %+v %v", output, err)
	}
	if _, active := battle.BossVictoryGraceSignal(); active {
		t.Fatal("normal GAME_OVER left pickups open")
	}
	if recorded, err := battle.RecordNativeSceneReward(owner.Profile.PlayerID, 90002, uint32(sceneelement.Experience50), 80, 60); err == nil || recorded {
		t.Fatal("pickup after normal GAME_OVER was accepted")
	}
	// Already collected rewards remain durable when the normal result is delivered.
	owner.notePacket(packet)
	profile, err := store.Load(context.Background(), owner.UIN)
	if err != nil || profile.GameInfo.Point != initialPoints {
		t.Fatalf("native GAME_OVER committed before the grace: %+v, %v", profile.GameInfo, err)
	}
	// Use the start-frozen Boss calendar, not a second settlement-time clock.
	// Outcome 50 receives the legacy Friday/weekend factor, solo 80%, then
	// low-balance x2; the final-HP pickup remains an unmultiplied 50.
	const calendar uint32 = 2 // Frozen Friday Boss policy, not a live-clock guess.
	if base.Results[0].Point != 50 {
		t.Fatalf("native Boss outcome base=%d, want 50", base.Results[0].Point)
	}
	want := initialPoints + 50*calendar*80/100*2 + 50
	type terminalRead struct {
		packet []byte
		at     time.Time
		err    error
	}
	terminal := make(chan terminalRead, 1)
	_ = clientConn.SetReadDeadline(time.Now().Add(competitiveBossVictoryConclusionDelay + 5*time.Second))
	go func() {
		// Drain actual inventory/currency notifications, rather than assuming
		// GAME_OVER occupies a fixed frame number on this TCP stream.
		for i := 0; i < 32; i++ {
			frame := <-readChatPacket(clientConn)
			if frame.err != nil {
				terminal <- terminalRead{err: frame.err}
				return
			}
			if competitiveGameOverNotification(frame.packet) {
				terminal <- terminalRead{packet: frame.packet, at: time.Now()}
				return
			}
		}
		terminal <- terminalRead{err: io.ErrNoProgress}
	}()
	nativeDone := make(chan bool, 1)
	go func() {
		nativeDone <- server.deliverTCPSequence(tcpSequenceDelivery{connection: serverConn, session: owner, response: output.response, followUp: output.followUp, followUpResult: output.followUpResult, completeCompetitive: output.completeCompetitiveAfterSend, competitiveRoomSettlement: output.competitiveRoomSettlement})
	}()
	var delivered terminalRead
	select {
	case delivered = <-terminal:
		if delivered.err != nil {
			t.Fatal("scheduled Boss GAME_OVER was not delivered", delivered.err)
		}
	case <-time.After(competitiveBossVictoryConclusionDelay + 5*time.Second):
		t.Fatal("scheduled Boss GAME_OVER exceeded its bounded wait")
	}
	if elapsed := delivered.at.Sub(scheduledAfter); elapsed >= 5*time.Second {
		t.Fatalf("Boss normal GAME_OVER retained an extra loot wait: %s", elapsed)
	}
	select {
	case ok := <-nativeDone:
		if !ok {
			t.Fatal("normal GAME_OVER delivery failed")
		}
	case <-time.After(time.Second):
		t.Fatal("normal GAME_OVER delivery blocked")
	}
	inspection, err := game.InspectLocalPacket(delivered.packet)
	if err != nil {
		t.Fatal(err)
	}
	notification, err := game.ParseNotifyGameEventPayload(inspection.Payload)
	if err != nil {
		t.Fatal(err)
	}
	shown, err := game.ParseGameOverData(notification.Body)
	if err != nil || len(shown.Results) != 1 || shown.Results[0].Point != want-initialPoints {
		t.Fatalf("scheduled Boss table=%+v, want award %d, %v", shown, want-initialPoints, err)
	}
	profile, err = store.Load(context.Background(), owner.UIN)
	if err != nil || profile.GameInfo.Point != want {
		t.Fatalf("last-HP points not persisted: %d want %d, %v", profile.GameInfo.Point, want, err)
	}
	if snapshot := room.Snapshot(); snapshot.Phase != roomstate.PhasePreparing || snapshot.ActiveGameID != 0 {
		t.Fatalf("GAME_OVER became visible before room completion: %+v", snapshot)
	}
	t.Logf("frozen Boss day=%s humans=%d calendar=%d; actual scheduled GAME_OVER after %s; shown=%d durable=%d", policy.At, policy.InitialHumans, calendar, delivered.at.Sub(scheduledAfter), shown.Results[0].Point, profile.GameInfo.Point)
	commit := competitiveRoomSettlementCommit{Battle: battle, GameOver: base}
	if err := server.completeCompetitiveRoomMatch(owner, "duplicate", commit); err == nil {
		t.Fatal("duplicate settlement accepted")
	}
	profile, err = store.Load(context.Background(), owner.UIN)
	if err != nil || profile.GameInfo.Point != want {
		t.Fatal("duplicate settlement credited points twice")
	}
}
