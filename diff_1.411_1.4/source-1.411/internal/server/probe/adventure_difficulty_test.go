package probe

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"net"
	"testing"
	"time"

	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

func TestAdventureDifficultyCommandAndOldClientGate(t *testing.T) {
	server, owner, state := eveningRoomFixture(t)
	server.adventureDifficultyClock = func() time.Time { return time.Date(2026, 10, 25, 12, 0, 0, 0, adventureExperienceLocation) }
	if _, err := state.UpdateMatchSettings(owner.Profile.PlayerID, roomstate.MatchSettings{Map: roomstate.FixedMapSelection(1623), GameType: roomstate.GameTypeAdventure}); err != nil {
		t.Fatal(err)
	}
	send := func(level byte) {
		s := state.Snapshot()
		server.handleAdventureDifficultyCommand(owner, nil, []string{"pve-difficulty", "set", fmt.Sprint(owner.RoomID), fmt.Sprint(s.Signup.Instance), fmt.Sprint(s.Revision), fmt.Sprint(level)}, true)
	}
	send(9)
	if state.Snapshot().Settings.AdventureDifficulty != 0 {
		t.Fatal("unnegotiated client changed rule")
	}
	server.handleAdventureDifficultyCommand(owner, nil, []string{"pve-difficulty", "sync", "1"}, true)
	send(9)
	if state.Snapshot().Settings.AdventureDifficulty != 0 {
		t.Fatal("negotiated client restored retired difficulty")
	}
	party := []match.AdventureParticipant{{PlayerID: owner.Profile.PlayerID, TeamID: 1}}
	owner.adventureDifficultyReady.Store(false)
	if level, err := server.adventureDifficultyForStart(owner, party); err != nil || level != 0 {
		t.Fatal("ordinary legacy start blocked", level, err)
	}
	owner.transportClosed.Store(true)
	server.handleAdventureDifficultyCommand(owner, nil, []string{"pve-difficulty", "sync", "1"}, true)
	if owner.adventureDifficultyReady.Load() {
		t.Fatal("closed connection negotiated capability")
	}
}

func TestAdventureFixedBonusesAreUnaffectedByRetiredDifficulty(t *testing.T) {
	wants := []uint32{25500, 29325, 33150, 36975, 40800, 44625, 63750, 84150, 112200, 255000}
	for selected := range wants {
		want := uint32(25500)
		level := byte(selected)
		// Synthetic fixed input: 30% pet + 75% codex + 50% additional = +155%.
		effects := finalizePetRewardEffects(petRewardEffects{BaseValue: 10000, Percent: 30, CodexBasisPoints: 7500, AdditionalBasisPoints: 5000})
		if got := adventureDifficultyExperience(effects.FinalValue, level); got != want {
			t.Fatalf("level %d = %d want %d", level, got, want)
		}
		effects.DoubleApplied = true
		effects = finalizePetRewardEffects(effects)
		if got := adventureDifficultyExperience(effects.FinalValue, level); got != want+10000 {
			t.Fatal("triggered bonus must add one original base", got, want+10000)
		}
	}
	pig := finalizePetRewardEffects(petRewardEffects{BaseValue: 10000, Percent: -100, CodexBasisPoints: 7500, AdditionalBasisPoints: 5000, DoubleApplied: true})
	if adventureDifficultyExperience(pig.FinalValue, 9) != 0 {
		t.Fatal("bonuses resurrect pig veto")
	}
	if adventureDifficultyExperience(math.MaxUint32, 9) != math.MaxUint32 {
		t.Fatal("difficulty overflow")
	}
}

func TestAdventureDifficultyDisplayAndCreditUseFrozenBattle(t *testing.T) {
	server, sessions, battle, _ := adventurePenaltyParty(t, 2)
	if err := battle.SetDifficulty(9); err != nil {
		t.Fatal(err)
	}
	data := game.GameOverData{GameMode: game.SettlementGameModeAdventure, Results: []game.GameResultData{
		{PlayerID: 1, Result: game.GameResultWin, Fields: (game.AdventureResultStatistics{KillScore: 200}).GameResultFields()},
		{PlayerID: 2, Result: game.GameResultWin, Fields: (game.AdventureResultStatistics{KillScore: 200}).GameResultFields()},
	}}
	server.applyAdventurePetCourageBonus(&data, sessions, battle)
	// A frozen legacy level nine must not multiply ordinary awards; check the
	// final display, settlement payload and persisted account balance.
	want := uint32(200 * ordinaryAdventureCalendarBonus())
	// This fixture consumed no prepared prop, so the whole-party active-item
	// rule adds its 130% after the ordinary low-total doubling. Both the wire
	// display and the durable credit must carry it.
	itemUse := server.adventureItemUseSnapshotForGame(88)
	wantCredit := itemUse.apply(want * 2)
	prepared := make([]preparedAdventureRoomSettlement, 0, len(sessions))
	for _, result := range data.Results {
		if result.TotalFieldScore() != want {
			t.Fatalf("display %d want %d", result.TotalFieldScore(), want)
		}
		commit, err := adventureSettlementForPlayer(data, result.PlayerID)
		if err != nil || commit.AdventurePoints != want {
			t.Fatalf("credit %+v %v", commit, err)
		}
		item, err := server.prepareAdventureRoomSettlement(sessions[int(result.PlayerID)-1], commit)
		if err != nil {
			t.Fatal(err)
		}
		// Persist a normal-duration synthetic round; the existing short-clear
		// penalty remains active and is tested by its own regressions.
		item.settlement.Reward.WholeElapsedMS = 90_000
		item.settlement.Reward.ShortestStageMS = 11_000
		prepared = append(prepared, item)
	}
	display := adventureRewardDisplayWithPolicy(data, adventureDisplayAward{multiplier: 1, elapsedMS: 90_000, shortestStageMS: 11_000, penaltiesEnabled: true, itemUse: itemUse})
	if display.Results[0].TotalFieldScore() != wantCredit {
		t.Fatal("low-courage bonus missing from wire display", display)
	}
	if err := server.persistAdventureRoomSettlements(prepared); err != nil {
		t.Fatal(err)
	}
	for _, session := range sessions {
		profile, err := server.playerStore.Load(t.Context(), session.UIN)
		if err != nil || profile.GameInfo.ExtPoint != 100000+int64(wantCredit) {
			t.Fatal("stored reward differs from display", profile.GameInfo.ExtPoint, wantCredit, err)
		}
	}
}

// Real ordinary adventure preparation and ordered TCP writes to two isolated
// clients. No production database, security policy or native client is run.
func TestAdventureDifficultyStartAndNextStageOrderedForBothPlayers(t *testing.T) {
	server, sessions := lostForestEntryParty(t)
	now := time.Date(2026, 10, 25, 23, 59, 59, 0, adventureExperienceLocation)
	server.adventureDifficultyClock = func() time.Time { return now }
	owner, peer := sessions[0], sessions[1]
	// The current forest-entry rule requires a feather from every participant.
	// Keep that prerequisite valid so this test reaches difficulty/TCP ordering.
	for _, session := range sessions {
		if err := server.playerStore.SetInventoryItem(t.Context(), session.UIN, game.NewPermanentItemInfo(473, 2)); err != nil {
			t.Fatal(err)
		}
	}
	owner.adventureDifficultyReady.Store(true)
	peer.adventureDifficultyReady.Store(true)
	request := testLocalRoutedPacketWithPayload(t, game.StartGameCommand, 3, 0xffff, owner.RoomID, owner.UIN, nil)
	clients := make([]net.Conn, 2)
	server.liveSessions = make(map[net.Conn]*connectionSession)
	for i, session := range sessions {
		left, right := net.Pipe()
		clients[i] = right
		t.Cleanup(func() { server.stopTCP(left); left.Close(); right.Close() })
		session.connection = left
		server.liveSessions[left] = session
		session.notePacket(testLocalRoutedPacketWithPayload(t, game.StartGameCommand, 3, 0xffff, owner.RoomID, session.UIN, nil))
	}
	prepared, err := server.prepareAdventureRoomMatchStart(owner, request)
	if err != nil {
		t.Fatal(err)
	}
	battle, err := server.adventureBattle(owner.CurrentGameID)
	if err != nil || battle.Difficulty() != 0 {
		t.Fatal("frozen battle missing", err)
	}
	check := func(client net.Conn, send func(), marker string) {
		t.Helper()
		received := readChatPackets(client, 2)
		send()
		for i := 0; i < 2; i++ {
			select {
			case p := <-received:
				if p.err != nil {
					t.Fatal(p.err)
				}
				frame, e := game.InspectLocalPacket(p.packet)
				if e != nil {
					t.Fatal(e)
				}
				if i == 0 && !bytes.Contains(frame.Payload, []byte(marker)) {
					t.Fatal("difficulty must precede scene", marker)
				}
				if i == 1 && bytes.Contains(frame.Payload, []byte("QQT_DIFFICULTY")) {
					t.Fatal("scene missing")
				}
				if i == 1 {
					var scene game.GameBeginData
					if frame.Command == game.GameEventNotifyCommand {
						event, err := game.ParseNotifyGameEventPayload(frame.Payload)
						if err != nil || event.Schema != game.NotifyGameNextMap {
							t.Fatal("next scene event", err)
						}
						scene, e = game.ParseGameBeginDataNetwork(event.Body)
					} else {
						scene, e = game.ParseLengthPrefixedGameBeginDataNetwork(frame.Payload)
					}
					if e != nil || scene.GameTime != 1500 {
						t.Fatalf("native scene clock = %d, want 1500 seconds: %v", scene.GameTime, e)
					}
				}
			case <-time.After(3 * time.Second):
				t.Fatal("ordered frame absent")
			}
		}
	}
	check(clients[0], func() {
		if !server.deliverTCPSequence(tcpSequenceDelivery{connection: owner.connection, session: owner, beforeResponse: prepared.difficulty.prefix(owner, request), followUp: prepared.followUp}) {
			t.Fatal("owner delivery")
		}
	}, fmt.Sprintf("QQT_DIFFICULTY|ARM|1|%d|%d|1800|0", owner.CurrentGameID, owner.CurrentStageGameID))
	check(clients[1], func() {
		server.broadcastTeamStepMatchNotification(nil, owner.RoomID, owner.UIN, "difficulty_test", prepared.followUp, nil, prepared.difficulty)
	}, fmt.Sprintf("QQT_DIFFICULTY|ARM|1|%d|%d|1800|0", owner.CurrentGameID, owner.CurrentStageGameID))
	// Ordinary adventure is independent of the retired Sunday calendar. The frozen
	// battle and ordered stage protocol remain valid after Monday midnight.
	now = now.Add(2 * time.Second)
	rule, _ := server.adventureStageRule(1800)
	for n := uint32(0); n < rule.ExpectedNPCDeaths; n++ {
		if _, err = battle.RecordNPCDeath(1); err != nil {
			t.Fatal(err)
		}
	}
	body := binary.BigEndian.AppendUint16(nil, owner.Profile.PlayerID)
	body = binary.BigEndian.AppendUint32(body, 1000)
	body = binary.BigEndian.AppendUint32(body, 13)
	body = binary.BigEndian.AppendUint32(body, 1801)
	payload, err := game.MarshalGameEventPayload(owner.UIN, 1, game.RequestGameNextMap, body)
	if err != nil {
		t.Fatal(err)
	}
	request = testLocalRoutedPacketWithPayload(t, game.GameEventRequestCommand, 3, 0xffff, owner.RoomID, owner.UIN, payload)
	next, err := server.handleAdventureNextMap(owner, request)
	if err != nil {
		t.Fatal(err)
	}
	if next.difficulty == nil || next.difficulty.Level != 0 || next.difficulty.Wire == prepared.difficulty.Wire || next.difficulty.Stable != prepared.difficulty.Stable {
		t.Fatal("next stage lost frozen rule")
	}
	frames := frameLocalPackets(next.response)
	if len(frames) != 2 {
		t.Fatal("missing owner stage arm/ACK", len(frames))
	}
	frame, err := game.InspectLocalPacket(frames[0])
	if err != nil || !bytes.Contains(frame.Payload, []byte(fmt.Sprintf("|%d|1801|0", next.difficulty.Wire))) {
		t.Fatal("owner next stage arm missing", err)
	}
	check(clients[0], func() {
		if !server.deliverTCPSequence(tcpSequenceDelivery{connection: owner.connection, session: owner, beforeResponse: next.difficulty.prefix(owner, request), followUp: next.followUp}) {
			t.Fatal("owner next-stage delivery")
		}
	}, fmt.Sprintf("QQT_DIFFICULTY|ARM|1|%d|%d|1801|0", next.difficulty.Stable, next.difficulty.Wire))
	check(clients[1], func() {
		server.broadcastTeamStepMatchNotification(nil, owner.RoomID, owner.UIN, "difficulty_next", next.followUp, next.followUpPeerPlayers, next.difficulty)
	}, fmt.Sprintf("QQT_DIFFICULTY|ARM|1|%d|%d|1801|0", next.difficulty.Stable, next.difficulty.Wire))
}
