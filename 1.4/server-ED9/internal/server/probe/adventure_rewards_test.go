package probe

import (
	"bytes"
	"database/sql"
	"encoding/binary"
	"io"
	"net"
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/game/itemcatalog"
	"qqtang/internal/game/itemeffect"
	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func adventurePenaltyParty(t *testing.T, count int) (*Server, []*connectionSession, *match.AdventureBattle, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "party.sqlite")
	store, err := persistence.OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	server := &Server{playerStore: store, logWriter: io.Discard, liveSessions: make(map[net.Conn]*connectionSession)}
	t.Cleanup(func() { server.wg.Wait() })
	sessions := make([]*connectionSession, 0, count)
	for i := 1; i <= count; i++ {
		profile := game.DefaultPlayerProfile()
		profile.PlayerID = uint16(i)
		profile.GameInfo.Point = 100000
		profile.GameInfo.ExtPoint = 100000
		profile.GameInfo, _ = game.ApplyCompetitiveExperience(profile.GameInfo, 0)
		session := &connectionSession{UIN: uint32(1000000 + i), Profile: profile, remoteAddress: "203.0.113.9:60000"}
		session.setUIN(session.UIN)
		if err = store.Save(t.Context(), session.UIN, profile); err != nil {
			t.Fatal(err)
		}
		left, right := net.Pipe()
		t.Cleanup(func() { left.Close(); right.Close() })
		server.liveSessions[left] = session // transport deliberately absent: source-only room/account integration
		if i == 1 {
			if err = server.createSessionRoom(session, 1, byte(roomstate.GameTypeAdventure)); err != nil {
				t.Fatal(err)
			}
		} else {
			if err = server.worldState().EnterLobby(session.UIN, profile); err != nil {
				t.Fatal(err)
			}
			if _, err = server.worldState().JoinRoom(session.UIN, profile, sessions[0].RoomID, 1, 1); err != nil {
				t.Fatal(err)
			}
			session.setRoomID(sessions[0].RoomID)
			session.worldUIN = session.UIN
			if _, err = server.worldState().SetReady(session.UIN, true); err != nil {
				t.Fatal(err)
			}
		}
		sessions = append(sessions, session)
	}
	if _, err = server.worldState().StartMatchWithID(sessions[0].UIN, 88); err != nil {
		t.Fatal(err)
	}
	participants, err := server.localAdventureParticipants(sessions[0])
	if err != nil {
		t.Fatal(err)
	}
	if err = server.replaceAdventureBattleWithStage(88, 1649, 1, 1, 1, participants); err != nil {
		t.Fatal(err)
	}
	server.projectRoomMatch(sessions[0].RoomID, 88, 1649)
	battle, err := server.adventureBattle(88)
	if err != nil {
		t.Fatal(err)
	}
	return server, sessions, battle, path
}

func ordinaryAdventureCalendarBonus() uint32 {
	return uint32(adventureExperienceHundredths(time.Now(), 0) / 100)
}

func legacyAccountCalendarBonus() uint32 {
	switch time.Now().Weekday() {
	case time.Friday, time.Saturday, time.Sunday:
		return 2
	default:
		return 1
	}
}

func TestAdventurePenaltyProbeEarlyStageEliminationAndWholeParty(t *testing.T) {
	calendarBonus := ordinaryAdventureCalendarBonus()
	server, sessions, battle, path := adventurePenaltyParty(t, 3)
	if _, err := battle.RecordNPCDeath(100); err != nil {
		t.Fatal(err)
	}
	if _, err := battle.RecordDeath(2); err != nil {
		t.Fatal(err)
	}
	transition, err := battle.PrepareNextStage(1)
	if err != nil {
		t.Fatal(err)
	}
	departed := sessions[1]
	departed.mu.Lock()
	err = server.commitAdventureSettlement(departed, adventureSettlementCommit{Result: game.GameResultLoss, AdventurePoints: 70, Deferred: true}, "early-stage")
	departed.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := server.playerStore.Load(t.Context(), departed.UIN); got.GameInfo.ExtPoint != 100000 {
		t.Fatal("early courage was credited before final worst-stage decision")
	}
	if _, err = server.leaveSessionRoom(departed, roomstate.LeaveEliminatedBetweenStages); err != nil {
		t.Fatal(err)
	}
	departed.CurrentGameID, departed.CurrentStageGameID, departed.CurrentMapID = 0, 0, 0
	if err = battle.AdvanceStageWithRule(1650, 2, 1, transition.ArbitratorPlayerID, transition.Survivors); err != nil {
		t.Fatal(err)
	}
	if _, err = battle.RecordNPCDeath(100); err != nil {
		t.Fatal(err)
	}
	if _, err = battle.BeginFinalStageVictory(); err != nil {
		t.Fatal(err)
	}
	resolution, err := battle.FinalizePendingVictory()
	if err != nil {
		t.Fatal(err)
	}
	data, err := adventureFinalGameOverData(battle, resolution, ^uint32(0))
	if err != nil {
		t.Fatal(err)
	}
	server.applyAdventurePetCourageBonus(&data, []*connectionSession{sessions[0], sessions[2]})
	display := adventureRewardDisplay(data, battle)
	var prepared []preparedAdventureRoomSettlement
	for _, session := range []*connectionSession{sessions[0], sessions[2]} {
		settlement, err := adventureSettlementForPlayer(data, session.Profile.PlayerID)
		if err != nil {
			t.Fatal(err)
		}
		item, err := server.prepareAdventureRoomSettlement(session, settlement)
		if err != nil {
			t.Fatal(err)
		}
		prepared = append(prepared, item)
	}
	if err = server.persistAdventureRoomSettlements(prepared); err != nil {
		t.Fatal(err)
	}
	server.applyAdventureRoomSettlementProfiles(prepared, nil)
	server.wg.Wait()
	for _, index := range []int{0, 2} {
		profile, err := server.playerStore.Load(t.Context(), sessions[index].UIN)
		if err != nil {
			t.Fatal(err)
		}
		if profile.GameInfo.Point != 100000 || profile.GameInfo.ExtPoint != int64(100000-30000*calendarBonus) {
			t.Fatalf("winner%d balance=%+v", index, profile.GameInfo)
		}
	}
	profile, err := server.playerStore.Load(t.Context(), departed.UIN)
	if err != nil {
		t.Fatal(err)
	}
	// This departed player's fixture supplied an already-final reward of 70;
	// only the winners above passed through the account/calendar projection.
	// Its positive award still receives the separate low-total growth double.
	if profile.GameInfo.Point != 100000 || profile.GameInfo.ExtPoint != 100042 {
		t.Fatalf("early loser omitted/wrong XP base=%+v", profile.GameInfo)
	}
	for _, row := range display.Results {
		if row.Point != 0 || row.TotalFieldScore() != 0 {
			t.Fatal("unsigned legacy display could credit a penalty")
		}
	}
	if data.Results[0].TotalFieldScore() != 300*calendarBonus {
		t.Fatal("display clearing destroyed server reward base")
	}
	if err = server.persistAdventureRoomSettlements(prepared); err != nil {
		t.Fatal(err)
	}
	profile, _ = server.playerStore.Load(t.Context(), departed.UIN)
	if profile.GameInfo.ExtPoint != 100042 {
		t.Fatal("whole-party replay charged a departed account twice")
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var rows int
	var ips int
	if err = db.QueryRow(`SELECT COUNT(*),COUNT(DISTINCT remote_ip) FROM adventure_reward_ledger WHERE finalized=1`).Scan(&rows, &ips); err != nil {
		t.Fatal(err)
	}
	if rows != 3 || ips != 1 {
		t.Fatalf("original account+IP audit count=%d/%d", rows, ips)
	}
}

func TestAdventurePenaltyProbeAllConnectionsDepartAndReplay(t *testing.T) {
	calendarBonus := ordinaryAdventureCalendarBonus()
	for _, won := range []bool{false, true} {
		t.Run(map[bool]string{false: "ordinary_departure", true: "winner_disconnect_during_grace"}[won], func(t *testing.T) {
			server, sessions, battle, _ := adventurePenaltyParty(t, 2)
			var departureLog bytes.Buffer
			server.logWriter = &departureLog
			if _, err := battle.RecordNPCDeath(100); err != nil {
				t.Fatal(err)
			}
			if won {
				if _, err := battle.BeginFinalStageVictory(); err != nil {
					t.Fatal(err)
				}
			}
			roomID := sessions[0].RoomID
			for index, session := range sessions {
				session.mu.Lock()
				transition := server.handleAdventureDeparture(session, "disconnect", match.AdventureDepartureDisconnected)
				if _, err := server.leaveSessionRoom(session, roomstate.LeaveVoluntary); err != nil {
					t.Fatal(err)
				}
				if index == 1 {
					server.finishAdventureDeparture(session, "disconnect", roomID, 88, transition)
				}
				if session.RoomID != 0 || session.CurrentGameID != 0 || session.CurrentStageGameID != 0 || session.CurrentMapID != 0 {
					t.Fatal("departure reward restored a stale live room or match binding")
				}
				session.mu.Unlock()
			}
			server.wg.Wait()
			if _, err := server.adventureBattle(88); err == nil {
				t.Fatalf("all-disconnected battle retained after successful finalization: %s", departureLog.String())
			}
			server.removeAdventureBattle(88)
			for _, session := range sessions {
				profile, err := server.playerStore.Load(t.Context(), session.UIN)
				if err != nil {
					t.Fatal(err)
				}
				// 100 kill ->70 loss; frozen two below33 starters +20%=84;
				// short-run30% floors to25, then the existing low-total2x=50.
				exp, courage := uint32(100000), 100000+50*calendarBonus
				if won {
					exp, courage = 100000, 100000-15000*calendarBonus
				}
				if profile.GameInfo.Point != exp || profile.GameInfo.ExtPoint != int64(courage) {
					t.Fatalf("departed account balance=%+v want %d/%d", profile.GameInfo, exp, courage)
				}
			}
		})
	}
}

func TestAdventureClientGameOverCannotInventTerminalStateOrRewardBase(t *testing.T) {
	calendarBonus := ordinaryAdventureCalendarBonus()
	server, sessions, battle, _ := adventurePenaltyParty(t, 1)
	session := sessions[0]
	forged := game.GameOverData{Time: ^uint32(0), GameMode: game.SettlementGameModeAdventure, Results: []game.GameResultData{{PlayerID: 1, Result: game.GameResultWin, Point: ^uint32(0), Fields: []game.GameResultField{{Score: ^uint32(0)}}}}}
	body, err := forged.MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	output, err := server.handleMatchGameOver(session, nil, game.GameEvent{Schema: game.NotifyGameOverEvent, Body: body})
	if err != nil || !output.handledWithoutResponse || output.adventureRoomSettlement != nil {
		t.Fatalf("client invented conclusion: %+v %v", output, err)
	}
	if _, err = battle.RecordNPCDeath(100); err != nil {
		t.Fatal(err)
	}
	if _, err = battle.RecordDeath(1); err != nil {
		t.Fatal(err)
	}
	payload, err := game.MarshalGameEventPayload(session.UIN, 1, game.NotifyGameOverEvent, body)
	if err != nil {
		t.Fatal(err)
	}
	frame := testLocalRoutedPacketWithPayload(t, game.GameEventRequestCommand, 3, 0xffff, session.RoomID, session.UIN, payload)
	output, err = server.handleMatchGameOver(session, frame, game.GameEvent{Schema: game.NotifyGameOverEvent, Body: body})
	if err != nil {
		t.Fatal(err)
	}
	if output.adventureSettlement.Result != game.GameResultLoss || output.adventureSettlement.AdventurePoints != 77*calendarBonus {
		t.Fatalf("forged score/win accepted: %+v", output.adventureSettlement)
	}
	item, err := server.prepareAdventureRoomSettlement(session, *output.adventureSettlement)
	if err != nil {
		t.Fatal(err)
	}
	if item.settlement.Reward.WholeElapsedMS >= 35000 || item.settlement.Reward.ShortestStageMS >= 7000 {
		t.Fatal("client Time overrode server clocks")
	}
}

func TestAdventurePenaltyUsesNormalPetAdjustedCourageWithoutCompetitiveShortCap(t *testing.T) {
	calendarBonus := ordinaryAdventureCalendarBonus()
	server, sessions, battle, _ := adventurePenaltyParty(t, 1)
	session := sessions[0]
	server.itemEffectCatalog = itemeffect.NewCatalog(itemeffect.Discover([]itemcatalog.Entry{{ID: 27011, Kind: "pet-skill-book", Description: "增加所获得的勇气3%。"}}))
	server.petSkillItemByID = map[byte]uint16{81: 27011}
	pet, err := server.playerStore.GrantPet(t.Context(), session.UIN, 25001, "pet")
	if err != nil {
		t.Fatal(err)
	}
	if err = server.playerStore.SetInventoryItem(t.Context(), session.UIN, game.NewPermanentItemInfo(27011, 1)); err != nil {
		t.Fatal(err)
	}
	if _, _, err = server.playerStore.LearnPetSkillFromInventory(t.Context(), session.UIN, pet.PetID, 27011, 81, 1); err != nil {
		t.Fatal(err)
	}
	if _, err = server.playerStore.SetPetActive(t.Context(), session.UIN, pet.PetID, true); err != nil {
		t.Fatal(err)
	}
	session.Profile, err = server.playerStore.Load(t.Context(), session.UIN)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = battle.RecordNPCDeath(100); err != nil {
		t.Fatal(err)
	}
	if _, err = battle.BeginFinalStageVictory(); err != nil {
		t.Fatal(err)
	}
	final, err := battle.FinalizePendingVictory()
	if err != nil {
		t.Fatal(err)
	}
	data, err := adventureFinalGameOverData(battle, final, 90000)
	if err != nil {
		t.Fatal(err)
	}
	server.applyAdventurePetCourageBonus(&data, sessions)
	settlement, err := adventureSettlementForPlayer(data, 1)
	if err != nil {
		t.Fatal(err)
	}
	if settlement.AdventurePoints != 154*calendarBonus {
		t.Fatalf("ordinary win/pet base=%d, want floor(100*1.5*1.03)*%d=%d", settlement.AdventurePoints, calendarBonus, 154*calendarBonus)
	}
	item, err := server.prepareAdventureRoomSettlement(session, settlement)
	if err != nil {
		t.Fatal(err)
	}
	prepared := []preparedAdventureRoomSettlement{item}
	if err = server.persistAdventureRoomSettlements(prepared); err != nil {
		t.Fatal(err)
	}
	audit := prepared[0].settlement.Reward
	if audit.BaseCourage != 154*calendarBonus || audit.DeductedExperience != 0 || audit.DeductedCourage != uint64(15400*calendarBonus) {
		t.Fatalf("penalty used capped or unmodified reward: %+v", audit)
	}
}

func TestAdventureProbeSettlementFailureRetainsBattleAndRetries(t *testing.T) {
	server, sessions, battle, path := adventurePenaltyParty(t, 2)
	if _, err := battle.RecordNPCDeath(100); err != nil {
		t.Fatal(err)
	}
	if _, err := battle.BeginFinalStageVictory(); err != nil {
		t.Fatal(err)
	}
	final, err := battle.FinalizePendingVictory()
	if err != nil {
		t.Fatal(err)
	}
	data, err := adventureFinalGameOverData(battle, final, 1)
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(`CREATE TRIGGER reject_probe_penalty BEFORE UPDATE ON local_players WHEN NEW.uin=1000002 BEGIN SELECT RAISE(ABORT,'injected'); END`); err != nil {
		t.Fatal(err)
	}
	commit := adventureRoomSettlementCommit{GameOver: data, Battle: battle}
	if err = server.completeAdventureRoomMatchOnRoomActor(sessions[0], "rollback", commit); err == nil {
		t.Fatal("SQL failure ignored")
	}
	state, active := server.worldState().Room(sessions[0].RoomID)
	if !active || state.Snapshot().Phase != roomstate.PhaseSettling || sessions[0].CurrentGameID != 88 {
		t.Fatal("failed transaction discarded retry state")
	}
	if _, err = server.adventureBattle(88); err != nil {
		t.Fatal("failed transaction discarded battle")
	}
	for _, session := range sessions {
		profile, _ := server.playerStore.Load(t.Context(), session.UIN)
		if profile.GameInfo.Point != 100000 || profile.GameInfo.ExtPoint != 100000 {
			t.Fatal("failed transaction committed a partial reward")
		}
	}
	if _, err = db.Exec(`DROP TRIGGER reject_probe_penalty`); err != nil {
		t.Fatal(err)
	}
	if err = server.completeAdventureRoomMatchOnRoomActor(sessions[0], "retry", commit); err != nil {
		t.Fatal(err)
	}
	if sessions[0].CurrentGameID != 0 || state.Snapshot().Phase != roomstate.PhasePreparing {
		t.Fatal("successful retry did not complete room")
	}
	for _, session := range sessions {
		profile, _ := server.playerStore.Load(t.Context(), session.UIN)
		if profile.GameInfo.Point != 100000 || profile.GameInfo.ExtPoint != 85000 {
			t.Fatalf("retry balance=%+v", profile.GameInfo)
		}
	}
}

func TestAuthenticatedAdventureNextMapDispatchCarriesCipherFrameToAckAndStage(t *testing.T) {
	catalog, err := mapdata.LoadCatalog(filepath.Join("..", "..", "..", "runtime", "client-patched"))
	if err != nil {
		t.Skipf("verified client catalog unavailable: %v", err)
	}
	server, sessions, battle, _ := adventurePenaltyParty(t, 1)
	session := sessions[0]
	server.mapCatalog = catalog
	// This fixture normally exercises domain rules without a transport. Secure
	// next-map dispatch must use the actual registered owning connection.
	for connection, member := range server.liveSessions {
		if member == session {
			session.connection = connection
			break
		}
	}
	if session.connection == nil {
		t.Fatal("secure next-map fixture has no registered connection")
	}
	server.authenticationState = newAuthenticationState()
	server.adventureSecurity = make(map[accountAuthGrant]*adventureLoginSecurity)
	t.Cleanup(server.closeAdventureSecurity)
	key := bytes.Repeat([]byte{0x47}, 32)
	if err = server.grantSecureAccountAuth(session, session.remoteAddress, session.UIN, key); err != nil {
		t.Fatal(err)
	}
	if !server.bindAdventureSecurity(session, session.remoteAddress, session.UIN, nil) {
		t.Fatal("secure login binding failed")
	}
	if _, err = battle.RecordNPCDeath(100); err != nil {
		t.Fatal(err)
	}
	current, exists := catalog.Map(session.CurrentMapID)
	if !exists {
		t.Fatal("current catalog map absent")
	}
	next, exists := catalog.Next(session.CurrentMapID)
	if !exists {
		t.Fatal("next catalog map absent")
	}
	event, err := game.SealSecureNextMap(secureTestContext(session), 1, game.GameNextMapRequest{
		PlayerID: session.Profile.PlayerID, ClientTime: ^uint32(0), ContinueID: uint32(current.SequenceID), NextMapID: next.ID}, key)
	if err != nil {
		t.Fatal(err)
	}
	payload, err := game.MarshalGameEventPayload(event.UIN, event.ClientTag, event.Schema, event.Body)
	if err != nil {
		t.Fatal(err)
	}
	frame := testLocalRoutedPacketWithPayload(t, game.GameEventRequestCommand, 3, 0xffff, session.RoomID, session.UIN, payload)
	config := ListenerConfig{Response: ResponseConfig{QQTGameEventRelay: true}}
	output := server.handleGameEventMessage(config, session, "secure-stage", "local", session.remoteAddress, frame)
	if !output.handled || len(output.response) == 0 || len(output.followUp) == 0 || output.completeAdventureAfterSend {
		t.Fatalf("A178 dispatch failed: %+v", output)
	}
	inspection, err := game.InspectLocalPacket(output.response)
	if err != nil {
		t.Fatal(err)
	}
	// 0x1179 is a response, outside the inbound battle-event allowlist.
	// Check the documented ACK wire layout, including its original auth metadata.
	ack := inspection.Payload
	if len(ack) != 17 || binary.LittleEndian.Uint32(ack[10:14]) != game.ResponseGameNextMap ||
		binary.BigEndian.Uint32(ack[:4]) != session.UIN || binary.BigEndian.Uint32(ack[4:8]) != event.ClientTag ||
		!bytes.Equal(ack[14:], []byte{0, 0, 0}) {
		t.Fatalf("encrypted frame ACK=%x", ack)
	}
	inspection, err = game.InspectLocalPacket(output.followUp)
	if err != nil {
		t.Fatal(err)
	}
	notification, err := game.ParseNotifyGameEventPayload(inspection.Payload)
	if err != nil || notification.Schema != game.NotifyGameNextMap {
		t.Fatalf("encrypted frame stage notify=%+v %v", notification, err)
	}
	if session.CurrentGameID != 88 || session.CurrentStageGameID == 88 || session.CurrentMapID != next.ID {
		t.Fatal("secure transition did not retain whole match and advance stage")
	}
	if battle.ShortestCompletedStageMilliseconds() == 0 || battle.ShortestCompletedStageMilliseconds() >= 7000 {
		t.Fatal("secure transition ignored authoritative stage clock")
	}
	replay := server.handleGameEventMessage(config, session, "secure-replay", "local", session.remoteAddress, frame)
	if len(replay.response) != 0 || len(replay.followUp) != 0 {
		t.Fatal("encrypted replay ACKed or advanced a second stage")
	}
	legacyBody := make([]byte, 14)
	legacyPayload, err := game.MarshalGameEventPayload(session.UIN, 42, game.RequestGameNextMap, legacyBody)
	if err != nil {
		t.Fatal(err)
	}
	legacy := testLocalRoutedPacketWithPayload(t, game.GameEventRequestCommand, 3, 0xffff, session.RoomID, session.UIN, legacyPayload)
	if output = server.handleGameEventMessage(config, session, "downgrade", "local", session.remoteAddress, legacy); len(output.response) != 0 || len(output.followUp) != 0 {
		t.Fatal("secure login accepted legacy1178 downgrade")
	}
}
