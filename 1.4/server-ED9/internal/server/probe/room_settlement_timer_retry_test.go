package probe

import (
	"bytes"
	"database/sql"
	"encoding/binary"
	"fmt"
	"testing"
	"time"

	"qqtang/internal/clientdata/sceneelement"
	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/application"
	"qqtang/internal/server/gm"
)

func retryTimerCompetitiveBattle(t *testing.T, server *Server, sessions []*connectionSession, boss bool) *match.CompetitiveBattle {
	t.Helper()
	parts := []match.CompetitiveParticipant{{UIN: sessions[0].UIN, PlayerID: 1, RoleID: 7, TeamID: 1}, {UIN: sessions[1].UIN, PlayerID: 2, RoleID: 8, TeamID: 2}}
	rules := match.CompetitiveRuleConfig{}
	if boss {
		parts[1].TeamID = 1
		rules = match.CompetitiveRuleConfig{Objective: match.CompetitiveObjectiveBoss, TeamTopology: match.CompetitiveTeamsCooperative, ConclusionPolicy: match.CompetitiveConclusionClientRule, BossID: "sailor", BossEntityIDs: []uint16{30001}, InitialSceneItems: map[uint32]uint32{uint32(sceneelement.Experience20): 2}, BossDeathItems: map[uint16]map[uint32]uint32{30001: {uint32(sceneelement.Experience50): 6, uint32(sceneelement.SugarCoin100): 1}}}
	}
	battle, err := match.NewCompetitiveBattleWithRuleConfig(77, 11, 1, parts, rules)
	if err != nil {
		t.Fatal(err)
	}
	battle.PinExperiencePolicy(workbookTestTime(8), server.buildWorkbookExperiencePolicy)
	server.battleMu.Lock()
	server.competitiveBattles[77] = battle
	server.battleMu.Unlock()
	return battle
}

func retryTimerRecordWires(server *Server, sessions []*connectionSession) []*roundDispatchWrittenConn {
	var wires []*roundDispatchWrittenConn
	for _, p := range sessions {
		wire := &roundDispatchWrittenConn{Conn: p.connection}
		server.liveMu.Lock()
		delete(server.liveSessions, p.connection)
		p.connection = wire
		server.liveSessions[wire] = p
		server.liveMu.Unlock()
		wires = append(wires, wire)
	}
	return wires
}

func retryTimerWaitSettling(t *testing.T, server *Server, roomID uint16, wait time.Duration) {
	t.Helper()
	deadline := time.Now().Add(wait + 10*time.Second)
	for time.Now().Before(deadline) {
		room, _ := server.worldState().Room(roomID)
		if room.Snapshot().Phase == roomstate.PhaseSettling {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("terminal did not attempt its real SQLite write")
}

func TestRoomSettlementRetryEveryActorTerminalCommitsBeforeVisibleResult(t *testing.T) {
	const bossDailyMoneyLimit, bossStartingMoney = 43000, 1000000
	for _, kind := range []string{"boss-loot", "adventure-loot", "competitive-timeout", "adventure-timeout", "ai", "fast-loss", "competitive-departure", "adventure-departure"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			adventure := kind == "adventure-loot" || kind == "adventure-timeout" || kind == "adventure-departure"
			var server *Server
			var sessions []*connectionSession
			var battle *match.CompetitiveBattle
			var adventureBattle *match.AdventureBattle
			if adventure {
				server, sessions, adventureBattle, _ = newDamageProbeFixture(t)
			} else {
				server, sessions, battle, _, _, _ = retryCompetitiveFixture(t)
				if kind == "boss-loot" {
					server.config.GMSettings = gm.NewSettingsStore("")
					config := server.moneyRewardConfig()
					config.Competitive.DailyLimit = bossDailyMoneyLimit
					if err := server.config.GMSettings.UpdateMoneyRewards(config, 0); err != nil {
						t.Fatal(err)
					}
					for _, p := range sessions {
						p.Profile.GameInfo.Money = bossStartingMoney
					}
				}
				battle = retryTimerCompetitiveBattle(t, server, sessions, kind == "boss-loot" || kind == "fast-loss")
			}
			db := retrySettlementDatabase(t, server, sessions)
			wires := retryTimerRecordWires(server, sessions)
			rejectRetrySettlement(t, db)
			roomID := sessions[0].RoomID
			wait := time.Duration(0)
			var resolution match.CompetitiveResolution
			switch kind {
			case "boss-loot":
				for i, p := range sessions {
					if ok, err := battle.RecordNativeSceneReward(p.Profile.PlayerID, uint32(i+1), uint32(sceneelement.Experience20), uint16(i+1), 1); err != nil || !ok {
						t.Fatal("pre-loot pickup", err)
					}
				}
				var err error
				resolution, err = battle.RecordBossDeath(30001)
				if err != nil {
					t.Fatal(err)
				}
				server.scheduleCompetitiveBossVictory(tcpSequenceDelivery{session: sessions[0], competitiveRoomSettlement: &competitiveRoomSettlementCommit{RoomID: roomID, Battle: battle, GameOver: competitiveGameOverData(90000, resolution)}})
				if ok, err := battle.RecordNativeSceneReward(1, 100, uint32(sceneelement.Experience50), 2, 2); err != nil || !ok {
					t.Fatal("grace pickup", err)
				}
				if ok, err := battle.RecordNativeSceneReward(1, 101, uint32(sceneelement.SugarCoin100), 3, 2); err != nil || !ok {
					t.Fatal("Boss coin pickup", err)
				}
				wait = competitiveBossVictoryConclusionDelay
			case "adventure-loot":
				if _, err := adventureBattle.RecordNPCDeath(1000); err != nil {
					t.Fatal(err)
				}
				if _, err := adventureBattle.BeginFinalStageVictory(); err != nil {
					t.Fatal(err)
				}
				server.scheduleAdventureFinalVictory(adventureFinalVictorySchedule{gameID: 77, roomID: roomID, clientTime: 90000, battle: adventureBattle})
				wait = adventureFinalConclusionDelay
			case "competitive-timeout":
				server.scheduleCompetitiveTimeout(competitiveTimeoutSchedule{RoomID: roomID, GameID: 77, Duration: time.Millisecond, ResultTimeMS: 90000})
			case "adventure-timeout":
				for _, p := range sessions {
					if err := adventureBattle.RecordPlayerRescue(p.Profile.PlayerID, 100); err != nil {
						t.Fatal(err)
					}
				}
				if err := adventureBattle.ConfigureTimeLimit(time.Millisecond); err != nil {
					t.Fatal(err)
				}
				server.scheduleAdventureTimeout(adventureTimeoutSchedule{RoomID: roomID, GameID: 77, Battle: adventureBattle})
			case "ai":
				var err error
				resolution, err = battle.RecordDeath(2)
				if err != nil {
					t.Fatal(err)
				}
				err = runRoomActor(server, roomID, "retry-ai-production-callback", func() error {
					server.completeCompetitiveAIConclusionOnRoomActor(&liveCompetitiveAIRuntime{roomID: roomID, gameID: 77}, competitiveGameOverData(90000, resolution), battle, resolution)
					return nil
				})
				if err != nil {
					t.Fatal(err)
				}
			case "fast-loss":
				if _, err := battle.RecordDeath(1); err != nil {
					t.Fatal(err)
				}
				var err error
				resolution, err = battle.RecordDeath(2)
				if err != nil {
					t.Fatal(err)
				}
				after := server.competitiveFastSettlementAfterUnlock(sessions[0], sessions[0].connectionID, roomID, &competitiveRoomSettlementCommit{RoomID: roomID, Battle: battle, GameOver: competitiveGameOverData(90000, resolution)})
				if after == nil {
					t.Fatal("no actual fast completion callback")
				}
				after()
			case "competitive-departure", "adventure-departure":
				if adventure {
					for _, p := range sessions {
						if err := adventureBattle.RecordPlayerRescue(p.Profile.PlayerID, 100); err != nil {
							t.Fatal(err)
						}
					}
					if _, err := adventureBattle.RecordDeath(2); err != nil {
						t.Fatal(err)
					}
				}
				body := binary.BigEndian.AppendUint32(nil, sessions[0].UIN)
				body = binary.BigEndian.AppendUint32(body, 1)
				request := testLocalRoutedPacketWithPayload(t, game.LeaveRoomCommand, 3, 0xffff, roomID, sessions[0].UIN, body)
				finished := make(chan bool, 1)
				go func() {
					finished <- server.handleTCPMessage(sessions[0].connection, ListenerConfig{Response: ResponseConfig{QQTRoomList: true}}, sessions[0], sessions[0].connectionID, "local", "remote", request)
				}()
				select {
				case ok := <-finished:
					if !ok {
						t.Fatal("real departure closed TCP")
					}
				case <-time.After(time.Second):
					t.Fatal("departure actor/session lock deadlocked")
				}
			}
			retryTimerWaitSettling(t, server, roomID, wait)
			if err := runRoomActor(server, roomID, "failed-timer-drain", func() error { return nil }); err != nil {
				t.Fatal(err)
			}
			for i, p := range sessions {
				if !server.writeTCP(p.connection, p.connectionID, "local", p.remoteAddress, nil, "failed-timer-writer-barrier") {
					t.Fatal("writer blocked")
				}
				stream, _ := wires[i].snapshot()
				if len(retryGameOvers(t, stream)) != 0 {
					t.Fatal("successful GAME_OVER visible before SQLite committed")
				}
			}
			if kind == "competitive-departure" {
				profile, err := server.playerStore.Load(t.Context(), sessions[0].UIN)
				// An active exit records a loss without currency/XP, independently
				// of the remaining room transaction. Retrying must not revive rewards.
				if err != nil || profile.GameInfo.Point != application.CompetitiveProgressionBonusLimit {
					t.Fatal("departure individual settlement changed", profile.GameInfo, err)
				}
			}
			releaseRetrySettlement(t, db)
			waitRetryState(t, server, roomID, roomstate.PhasePreparing)
			for i, p := range sessions {
				if !server.writeTCP(p.connection, p.connectionID, "local", p.remoteAddress, nil, "recovered-timer-writer-barrier") {
					t.Fatal("recovery writer failed")
				}
				stream, _ := wires[i].snapshot()
				finals := retryGameOvers(t, stream)
				departed := i == 0 && (kind == "competitive-departure" || kind == "adventure-departure")
				if departed {
					if len(finals) != 0 {
						t.Fatal("departed client received original-room terminal")
					}
					if kind == "competitive-departure" {
						want := "本次竞技获得糖币 +0（今日 0/50000）"
						if notices := competitiveMoneyNotices(t, stream, p.Profile.PlayerID); len(notices) != 1 || notices[0] != want {
							t.Fatalf("departure money notice = %q, want %q", notices, want)
						}
					}
					continue
				}
				if len(finals) != 1 {
					t.Fatalf("terminal count %d after automatic recovery", len(finals))
				}
				if kind == "boss-loot" {
					var awarded uint32
					if i == 0 {
						awarded = 100
					}
					stored, err := server.playerStore.Load(t.Context(), p.UIN)
					if err != nil || stored.GameInfo.Money != bossStartingMoney+awarded {
						t.Fatalf("wrong Boss coin credit: balance=%d want=%d err=%v", stored.GameInfo.Money, bossStartingMoney+awarded, err)
					}
					want := fmt.Sprintf("本次竞技获得糖币 +%d（今日 %d/%d）", awarded, awarded, bossDailyMoneyLimit)
					if notices := competitiveMoneyNotices(t, stream, p.Profile.PlayerID); len(notices) != 1 || notices[0] != want {
						t.Fatalf("Boss money notice = %q, want %q", notices, want)
					}
				}
				if kind == "competitive-departure" || kind == "adventure-departure" {
					leaveIndex, finalIndex := -1, -1
					for j, packet := range frameLocalPackets(stream) {
						inspection, err := game.InspectLocalPacket(packet)
						if err != nil {
							t.Fatal(err)
						}
						if inspection.Command == game.LeaveRoomNotifyCommand {
							leaveIndex = j
						}
						if inspection.Command == game.GameEventNotifyCommand {
							event, err := game.ParseNotifyGameEventPayload(inspection.Payload)
							if err == nil && event.Schema == game.NotifyGameOverEvent {
								finalIndex = j
							}
						}
					}
					if leaveIndex < 0 || finalIndex <= leaveIndex {
						t.Fatal("departure did not preserve LEAVE before committed GAME_OVER")
					}
				}
				for _, result := range finals[0].Results {
					profile, err := server.playerStore.Load(t.Context(), sessions[int(result.PlayerID)-1].UIN)
					if err != nil {
						t.Fatal(err)
					}
					if adventure {
						if int64(result.TotalFieldScore()) != profile.GameInfo.ExtPoint-application.AdventureProgressionBonusLimit {
							t.Fatal("adventure table differs from actual SQLite", result, profile.GameInfo)
						}
					} else if kind == "competitive-departure" && result.PlayerID == 1 {
						// Departure retains the first actual receipt, including
						// account effects; room retries must not award it again.
						if result.Point != 0 || result.TotalFieldScore() != 0 || profile.GameInfo.Point != application.CompetitiveProgressionBonusLimit {
							t.Fatal("room retry repeated or changed departed account reward")
						}
					} else if result.Point != profile.GameInfo.Point-application.CompetitiveProgressionBonusLimit {
						t.Fatal("competitive table differs from actual SQLite", result, profile.GameInfo)
					}
				}
			}
		})
	}
}

func TestRoomSettlementRetryActorTimerCannotFinishReplacementRound(t *testing.T) {
	for _, adventure := range []bool{false, true} {
		name := "competitive"
		if adventure {
			name = "adventure"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var server *Server
			var sessions []*connectionSession
			var adventureBattle *match.AdventureBattle
			if adventure {
				server, sessions, adventureBattle, _ = newDamageProbeFixture(t)
			} else {
				server, sessions, _, _, _, _ = retryCompetitiveFixture(t)
				retryTimerCompetitiveBattle(t, server, sessions, false)
			}
			db := retrySettlementDatabase(t, server, sessions)
			wires := retryTimerRecordWires(server, sessions)
			rejectRetrySettlement(t, db)
			roomID := sessions[0].RoomID
			if adventure {
				if err := adventureBattle.ConfigureTimeLimit(time.Millisecond); err != nil {
					t.Fatal(err)
				}
				server.scheduleAdventureTimeout(adventureTimeoutSchedule{RoomID: roomID, GameID: 77, Battle: adventureBattle})
			} else {
				server.scheduleCompetitiveTimeout(competitiveTimeoutSchedule{RoomID: roomID, GameID: 77, Duration: time.Millisecond, ResultTimeMS: 90000})
			}
			retryTimerWaitSettling(t, server, roomID, 0)
			if err := runRoomActor(server, roomID, "replacement-round-before-old-retry", func() error {
				if _, err := server.worldState().FinishSettlement(sessions[0].UIN, 77); err != nil {
					return err
				}
				if _, err := server.worldState().SetReady(sessions[1].UIN, true); err != nil {
					return err
				}
				if _, err := server.worldState().StartMatchWithID(sessions[0].UIN, 99); err != nil {
					return err
				}
				server.projectRoomMatch(roomID, 99, 1804)
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			releaseRetrySettlement(t, db)
			time.Sleep(time.Second) // Let the real captured retry execute.
			state, _ := server.worldState().Room(roomID)
			if snapshot := state.Snapshot(); snapshot.Phase != roomstate.PhaseInMatch || snapshot.ActiveGameID != 99 {
				t.Fatal("old terminal timer reset replacement round", snapshot)
			}
			for i, p := range sessions {
				profile, err := server.playerStore.Load(t.Context(), p.UIN)
				if err != nil || (!adventure && profile.GameInfo.Point != application.CompetitiveProgressionBonusLimit) || (adventure && profile.GameInfo.ExtPoint != application.AdventureProgressionBonusLimit) {
					t.Fatal("old timer credited a replacement round", profile.GameInfo, err)
				}
				if !server.writeTCP(p.connection, p.connectionID, "local", p.remoteAddress, nil, "replacement-round-barrier") {
					t.Fatal("writer failed")
				}
				stream, _ := wires[i].snapshot()
				if len(retryGameOvers(t, stream)) != 0 {
					t.Fatal("old terminal reached replacement round")
				}
			}
		})
	}
}

func TestRoomSettlementRetryExpiredFirstWriteKeepsOriginalTCP(t *testing.T) {
	server, _, _, db, delivery, _ := retryCompetitiveFixture(t)
	rejectRetrySettlement(t, db)
	delivery.settlementRetry = &roomCompletionRetry{deadline: time.Now().Add(-time.Second)}
	if !server.deliverTCPSequence(delivery) {
		t.Fatal("expired database retry budget was mistaken for a socket failure")
	}
	if delivery.settlementRetry.queued.Load() {
		t.Fatal("expired budget scheduled a timer")
	}
}

type retryExhaustedLogWriter struct {
	reached       chan struct{}
	cleanupFailed chan struct{}
}

func (writer retryExhaustedLogWriter) Write(data []byte) (int, error) {
	if bytes.Contains(data, []byte(`"event":"room_settlement_retry_exhausted"`)) {
		select {
		case writer.reached <- struct{}{}:
		default:
		}
	}
	if bytes.Contains(data, []byte(`"event":"adventure_damage_completion_failed"`)) ||
		bytes.Contains(data, []byte(`"event":"abandoned_room_settlement_retry_failed"`)) ||
		bytes.Contains(data, []byte(`"event":"room_settlement_escrow_void_failed"`)) {
		select {
		case writer.cleanupFailed <- struct{}{}:
		default:
		}
	}
	return len(data), nil
}

func TestRoomSettlementRetryPermanentDatabaseFailureNeverPublishesSuccess(t *testing.T) {
	server, sessions, _, _, _, _ := retryCompetitiveFixture(t)
	retryTimerCompetitiveBattle(t, server, sessions, false)
	db := retrySettlementDatabase(t, server, sessions)
	wires := retryTimerRecordWires(server, sessions)
	rejectRetrySettlement(t, db)
	reached := make(chan struct{}, 1)
	server.logMu.Lock()
	server.logWriter = retryExhaustedLogWriter{reached: reached}
	server.logMu.Unlock()
	roomID := sessions[0].RoomID
	server.scheduleCompetitiveTimeout(competitiveTimeoutSchedule{RoomID: roomID, GameID: 77, Duration: time.Millisecond, ResultTimeMS: 90000})
	select {
	case <-reached:
	case <-time.After(10 * time.Second):
		t.Fatal("permanent database fault never reached its bounded retry limit")
	}
	if err := runRoomActor(server, roomID, "permanent-fault-drain", func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	room, _ := server.worldState().Room(roomID)
	if snapshot := room.Snapshot(); snapshot.Phase != roomstate.PhaseSettling || snapshot.ActiveGameID != 77 {
		t.Fatal("permanent fault discarded uncommitted room", snapshot)
	}
	if _, err := server.competitiveBattle(77); err != nil {
		t.Fatal("permanent fault discarded original battle", err)
	}
	for i, p := range sessions {
		profile, err := server.playerStore.Load(t.Context(), p.UIN)
		if err != nil || profile.GameInfo.Point != application.CompetitiveProgressionBonusLimit {
			t.Fatal("permanent fault partially credited a player", profile.GameInfo, err)
		}
		if !server.writeTCP(p.connection, p.connectionID, "local", p.remoteAddress, nil, "permanent-fault-writer-barrier") {
			t.Fatal("database fault closed a working connection")
		}
		stream, _ := wires[i].snapshot()
		if len(retryGameOvers(t, stream)) != 0 {
			t.Fatal("permanent fault emitted successful GAME_OVER")
		}
	}
}

func TestRoomSettlementRetryDestroyedRoomRetiresOnlyOriginalBattle(t *testing.T) {
	for _, name := range []string{"competitive", "adventure", "adventure-deferred", "adventure-void-blocked"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			adventure := name != "competitive"
			deferred := name == "adventure-deferred" || name == "adventure-void-blocked"
			voidBlocked := name == "adventure-void-blocked"
			var server *Server
			var sessions []*connectionSession
			var adventureBattle *match.AdventureBattle
			if adventure {
				server, sessions, adventureBattle, _ = newDamageProbeFixture(t)
			} else {
				server, sessions, _, _, _, _ = retryCompetitiveFixture(t)
				retryTimerCompetitiveBattle(t, server, sessions, false)
			}
			db := retrySettlementDatabase(t, server, sessions)
			if deferred {
				// A legitimate earlier departure froze its deferred escrow and
				// its durable receipt while the game was still open (before the
				// injected fault). The later terminal must never pay it twice.
				for _, p := range sessions {
					if err := adventureBattle.RecordPlayerRescue(p.Profile.PlayerID, 100); err != nil {
						t.Fatal(err)
					}
					if err := server.deferAdventureDepartureReward(p, adventureBattle, p.connectionID); err != nil {
						t.Fatal(err)
					}
				}
			}
			rejectRetrySettlement(t, db)
			if voidBlocked {
				// The frozen escrow has no durable settlement receipt, so the
				// terminal is proven unpaid and must void it; block that write
				// to prove the cleanup keeps the row instead of paying it.
				if _, err := db.Exec("DELETE FROM player_match_reward_events WHERE stage_game_id=77"); err != nil {
					t.Logf("receipt cleanup skipped: %v", err)
				}
				rejectRetryLedgerVoid(t, db)
			}
			cleanupFailed := make(chan struct{}, 1)
			server.logMu.Lock()
			server.logWriter = retryExhaustedLogWriter{reached: make(chan struct{}, 1), cleanupFailed: cleanupFailed}
			server.logMu.Unlock()
			roomID := sessions[0].RoomID
			var deferredExtPoint int64
			if deferred {
				profile, err := server.playerStore.Load(t.Context(), sessions[0].UIN)
				if err != nil {
					t.Fatal(err)
				}
				deferredExtPoint = profile.GameInfo.ExtPoint
			}
			if adventure {
				if err := adventureBattle.ConfigureTimeLimit(time.Millisecond); err != nil {
					t.Fatal(err)
				}
				server.scheduleAdventureTimeout(adventureTimeoutSchedule{RoomID: roomID, GameID: 77, Battle: adventureBattle})
			} else {
				server.scheduleCompetitiveTimeout(competitiveTimeoutSchedule{RoomID: roomID, GameID: 77, Duration: time.Millisecond, ResultTimeMS: 90000})
			}
			retryTimerWaitSettling(t, server, roomID, 0)
			for _, session := range sessions {
				body := binary.BigEndian.AppendUint32(nil, session.UIN)
				body = binary.BigEndian.AppendUint32(body, 1)
				request := testLocalRoutedPacketWithPayload(t, game.LeaveRoomCommand, 3, 0xffff, roomID, session.UIN, body)
				finished := make(chan bool, 1)
				go func() {
					finished <- server.handleTCPMessage(session.connection, ListenerConfig{Response: ResponseConfig{QQTRoomList: true}}, session, session.connectionID, "local", "remote", request)
				}()
				select {
				case ok := <-finished:
					if !ok {
						t.Fatal("leave closed working TCP")
					}
				case <-time.After(time.Second):
					t.Fatal("leave deadlocked")
				}
			}
			if _, exists := server.worldState().Room(roomID); exists {
				t.Fatal("actual empty room was not destroyed")
			}
			if !adventure {
				waitRetryBattleRemoved(t, server, 77, false)
				return
			}
			if name == "adventure" {
				// No frozen receipt exists for any participant: the game is
				// proven unpaid and denied permanently. Nothing may be paid.
				waitRetryBattleRemoved(t, server, 77, true)
				decision, ok := server.roomSettlementDecision(77)
				if !ok || decision != roomstate.MatchSettlementAbandoned {
					t.Fatalf("proven-unpaid game was not denied permanently: %v %t", decision, ok)
				}
				var rows, final, voided int
				if err := db.QueryRow("SELECT COUNT(*), COALESCE(SUM(finalized),0), COALESCE(SUM(voided),0) FROM adventure_reward_ledger WHERE game_id=77").Scan(&rows, &final, &voided); err != nil || final != 0 || voided != 0 {
					t.Fatal("denied game created or paid escrow", rows, final, voided, err)
				}
				for _, p := range sessions {
					profile, err := server.playerStore.Load(t.Context(), p.UIN)
					if err != nil || profile.GameInfo.ExtPoint != application.AdventureProgressionBonusLimit {
						t.Fatal("denied game paid adventure experience", profile.GameInfo, err)
					}
				}
				return
			}
			if deferred {
				if voidBlocked {
					select {
					case <-cleanupFailed:
					case <-time.After(8 * time.Second):
						t.Fatal("denied game logged no escrow void failure")
					}
					var rows, final, voided int
					if err := db.QueryRow("SELECT COUNT(*), COALESCE(SUM(finalized),0), COALESCE(SUM(voided),0) FROM adventure_reward_ledger WHERE game_id=77").Scan(&rows, &final, &voided); err != nil || rows == 0 || final != 0 || voided != 0 {
						t.Fatal("blocked cleanup paid or falsely closed the unpaid ledger", rows, final, voided, err)
					}
					for _, p := range sessions {
						profile, err := server.playerStore.Load(t.Context(), p.UIN)
						if err != nil || profile.GameInfo.ExtPoint != deferredExtPoint {
							t.Fatal("blocked cleanup paid the denied ledger", profile.GameInfo, deferredExtPoint, err)
						}
					}
					releaseRetryLedgerVoid(t, db)
					deadline := time.Now().Add(25 * time.Second)
					for time.Now().Before(deadline) {
						var voided int
						if err := db.QueryRow("SELECT COALESCE(SUM(voided),0) FROM adventure_reward_ledger WHERE game_id=77").Scan(&voided); err == nil && voided > 0 {
							break
						}
						time.Sleep(5 * time.Millisecond)
					}
					if err := db.QueryRow("SELECT COUNT(*), COALESCE(SUM(finalized),0), COALESCE(SUM(voided),0) FROM adventure_reward_ledger WHERE game_id=77").Scan(&rows, &final, &voided); err != nil || rows == 0 || final != 0 || voided != rows {
						t.Fatal("retried cleanup did not void the unpaid ledger", rows, final, voided, err)
					}
					return
				}
				// A departure stage receipt is not proof that the final room batch
				// committed: the deferred ledger row is still pending. Once the fault
				// clears, the same terminal retry must commit and finalize that frozen
				// escrow exactly once. The per-account ledger delta is the paid amount,
				// so compare it with the profile change instead of assuming zero or
				// double payment.
				releaseRetrySettlement(t, db)
				waitRetryBattleRemoved(t, server, 77, true)
				var rows, final, voided int
				if err := db.QueryRow("SELECT COUNT(*), COALESCE(SUM(finalized),0), COALESCE(SUM(voided),0) FROM adventure_reward_ledger WHERE game_id=77").Scan(&rows, &final, &voided); err != nil || rows != 2 || final != 2 || voided != 0 {
					t.Fatal("terminal retry did not finalize the frozen escrow exactly once", rows, final, voided, err)
				}
				paid := make(map[uint32]int64, len(sessions))
				for _, p := range sessions {
					var awarded int64
					if err := db.QueryRow("SELECT COALESCE(awarded_experience,0) FROM adventure_reward_ledger WHERE game_id=77 AND uin=?", p.UIN).Scan(&awarded); err != nil {
						t.Fatal("read finalized ledger award", p.UIN, err)
					}
					profile, err := server.playerStore.Load(t.Context(), p.UIN)
					if err != nil || profile.GameInfo.ExtPoint-deferredExtPoint != awarded || awarded < 0 {
						t.Fatalf("finalized escrow paid %d but profile moved %d (before %d): %v", awarded, profile.GameInfo.ExtPoint-deferredExtPoint, deferredExtPoint, err)
					}
					paid[p.UIN] = profile.GameInfo.ExtPoint
				}
				// A second finalize pass has no pending row left: it must not pay again.
				players, err := server.players()
				if err != nil {
					t.Fatal(err)
				}
				if _, err := players.FinalizeDeferredAdventureRewards(t.Context(), 77, 0, 0); err != nil {
					t.Fatal("second finalize of a closed ledger failed", err)
				}
				for _, p := range sessions {
					profile, err := server.playerStore.Load(t.Context(), p.UIN)
					if err != nil || profile.GameInfo.ExtPoint != paid[p.UIN] {
						t.Fatal("replayed finalize paid the frozen escrow twice", profile.GameInfo, paid[p.UIN], err)
					}
				}
				return
			}
		})
	}
}

// waitRetryBattleRemoved waits for the original registration to be retired.
func waitRetryBattleRemoved(t *testing.T, server *Server, gameID uint32, adventure bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		var err error
		if adventure {
			_, err = server.adventureBattle(gameID)
		} else {
			_, err = server.competitiveBattle(gameID)
		}
		if err != nil {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("game %d kept its original battle", gameID)
}

func TestRoomSettlementRetryCleanupUsesWorldMembershipAndExactBattle(t *testing.T) {
	for _, adventure := range []bool{false, true} {
		name := "competitive"
		if adventure {
			name = "adventure"
		}
		t.Run(name, func(t *testing.T) {
			var server *Server
			var sessions []*connectionSession
			var a *match.AdventureBattle
			var c *match.CompetitiveBattle
			if adventure {
				server, sessions, a, _ = newDamageProbeFixture(t)
			} else {
				server, sessions, c, _, _, _ = retryCompetitiveFixture(t)
			}
			roomID := sessions[0].RoomID
			state, _ := server.worldState().Room(roomID)
			pending := &roomActorCompletion{roomID: roomID, gameID: 77, room: state}
			if adventure {
				pending.adventure = &adventureRoomSettlementCommit{Battle: a}
			} else {
				pending.competitive = &competitiveRoomSettlementCommit{Battle: c}
			}
			server.liveMu.Lock()
			for _, p := range sessions {
				delete(server.liveSessions, p.connection)
			}
			server.liveMu.Unlock()
			if err := runRoomActor(server, roomID, "temporary-socket-absence", func() error {
				server.retireAbandonedRoomResultOnRoomActor(pending)
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			server.liveMu.Lock()
			for _, p := range sessions {
				server.liveSessions[p.connection] = p
			}
			server.liveMu.Unlock()
			if adventure {
				if current, err := server.adventureBattle(77); err != nil || current != a {
					t.Fatal("temporary socket absence erased actual room membership")
				}
			} else if current, err := server.competitiveBattle(77); err != nil || current != c {
				t.Fatal("temporary socket absence erased actual room membership")
			}
			// Synthetic registration-replacement guard, separate from the real
			// native double-Leave path above and game-99 dispatch test.
			if err := runRoomActor(server, roomID, "replacement-battle-not-original", func() error {
				for _, p := range sessions {
					if _, err := server.worldState().LeaveRoom(p.UIN, roomstate.LeaveVoluntary); err != nil {
						return err
					}
				}
				if adventure {
					replacement, err := match.NewAdventureBattleWithStage(77, 1804, 1, 1, 1, a.Participants())
					if err != nil {
						return err
					}
					server.battleMu.Lock()
					server.battles[77] = replacement
					server.battleMu.Unlock()
					server.retireAbandonedRoomResultOnRoomActor(pending)
					if current, err := server.adventureBattle(77); err != nil || current != replacement {
						return fmt.Errorf("old continuation removed another registered adventure battle: %v", err)
					}
				} else {
					replacement, err := match.NewCompetitiveBattleWithRuleConfig(77, 11, 1, c.Participants(), match.CompetitiveRuleConfig{})
					if err != nil {
						return err
					}
					server.battleMu.Lock()
					server.competitiveBattles[77] = replacement
					server.battleMu.Unlock()
					server.retireAbandonedRoomResultOnRoomActor(pending)
					if current, err := server.competitiveBattle(77); err != nil || current != replacement {
						return fmt.Errorf("old continuation removed another registered competitive battle: %v", err)
					}
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// rejectRetryLedgerVoid makes the unpaid-ledger void fail until released, so
// the cleanup path must retain the unfinalized rows instead of pretending the
// denial was fully cleaned up or paying them.
func rejectRetryLedgerVoid(t *testing.T, db *sql.DB) {
	t.Helper()
	if _, err := db.Exec("CREATE TRIGGER reject_retry_ledger_void BEFORE UPDATE ON adventure_reward_ledger BEGIN SELECT RAISE(ABORT,'transient ledger test failure'); END"); err != nil {
		t.Fatal(err)
	}
}

func releaseRetryLedgerVoid(t *testing.T, db *sql.DB) {
	t.Helper()
	if _, err := db.Exec("DROP TRIGGER reject_retry_ledger_void"); err != nil {
		t.Fatal(err)
	}
}
