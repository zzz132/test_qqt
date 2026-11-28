package probe

import (
	"bytes"
	"io"
	"net"
	"testing"
	"time"

	"qqtang/internal/game/adventurereward"
	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/gm"
)

func TestAdventureAndCompetitiveGMSettingsAreIndependent(t *testing.T) {
	settings := gm.NewSettingsStore("")
	server := &Server{config: Config{GMSettings: settings}, logWriter: io.Discard}
	current := settings.Snapshot()
	current.ExperienceMultiplier = 5
	if err := settings.Update(current); err != nil {
		t.Fatal(err)
	}
	if server.applyExperienceMultiplier(101) != 505 || server.applyAdventureAccountRewardMultipliers(game.PlayerProfile{}, 101, workbookTestTime(8)) != 101 {
		t.Fatal("competitive multiplier leaked into courage")
	}
	extra := 2.0
	current.AdventureExperienceExtra = &extra
	if err := settings.Update(current); err != nil {
		t.Fatal(err)
	}
	if server.applyExperienceMultiplier(101) != 505 || server.applyAdventureAccountRewardMultipliers(game.PlayerProfile{}, 101, workbookTestTime(8)) != 303 {
		t.Fatal("courage multiplier changed competitive points")
	}
	profile := game.DefaultPlayerProfile()
	profile.PlayerID, profile.Identity, profile.Inventory = 1, 0, nil
	actor := &connectionSession{UIN: 1, Profile: profile}
	data := game.GameOverData{GameMode: game.SettlementGameModeAdventure, Results: []game.GameResultData{{
		PlayerID: 1, Result: game.GameResultWin, Fields: (game.AdventureResultStatistics{KillScore: 100}).GameResultFields(),
	}}}
	server.applyAdventurePetCourageBonus(&data, []*connectionSession{actor})
	want := server.applyAdventureAccountRewardMultipliers(profile, 100, data.CodexAt)
	if got := data.Results[0].TotalFieldScore(); got != want {
		t.Fatal("courage projection used the wrong setting", got, want)
	}
}

func TestTodayAdventureStateIsPrivateAndMatchesSettlementPolicy(t *testing.T) {
	const uin = uint32(1000001)
	request := testLocalRoutedPacketWithPayload(t, game.SectionChatCommand, 2, 0xffff, 1, uin, nil)
	serverEnd, clientEnd := net.Pipe()
	peerServer, peerClient := net.Pipe()
	t.Cleanup(func() { serverEnd.Close(); clientEnd.Close(); peerServer.Close(); peerClient.Close() })
	actor := newChatSession(uin, 1, 1, 0, serverEnd, request)
	peer := newChatSession(uin+1, 2, 1, 0, peerServer, request)
	server := newChatTestServer(t, map[net.Conn]*connectionSession{serverEnd: actor, peerServer: peer})
	server.playerStore = openStaffMuteStore(t)
	result, ok := server.handlePlayerFeatureCommand(actor, request, "/qqt today-adventure sync 9", false)
	if !ok || result.postResponse == nil || result.result != "qqt_today_adventure" {
		t.Fatal("daily request not handled")
	}
	clientEnd.SetReadDeadline(time.Now().Add(time.Second))
	packets := readChatPackets(clientEnd, 1)
	result.postResponse()
	frame := <-packets
	if frame.err != nil {
		t.Fatal(frame.err)
	}
	notice, err := game.InspectLocalPacket(frame.packet)
	if err != nil || notice.Command != game.SectionChatNotifyCommand || !bytes.Contains(notice.Payload, []byte("QQT_ADVENTURE_TODAY|9|")) {
		t.Fatal(notice, err)
	}
	expectNoAdventurePacket(t, peerClient)
	day, picked, _, err := server.todayAdventureAt(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	route, _ := adventurereward.LookupRoute(picked)
	policy, err := server.adventureCouragePolicyAt(route.LastMap, time.Now())
	if err != nil || policy.DayKey != day || policy.Multiplier() != route.PermanentMultiplier*2 {
		t.Fatal("UI route and reward route differ", policy, err)
	}
	for _, command := range []string{"/qqt today-adventure sync 0", "/qqt today-adventure sync 4294967296", "/qqt today-adventure sync", "/qqt today-adventure sync 1 extra"} {
		bad, _ := server.handlePlayerFeatureCommand(actor, request, command, false)
		if bad.postResponse != nil {
			t.Fatal("invalid request received private state", command)
		}
	}
}

func TestDailyRolloverDoesNotReplaceBattlePolicy(t *testing.T) {
	server, _, battle, _ := adventurePenaltyParty(t, 1)
	beforeMidnight := time.Date(2026, 10, 4, 15, 59, 59, 0, time.UTC)
	policy, err := server.adventureCouragePolicyAt(1649, beforeMidnight)
	if err != nil {
		t.Fatal(err)
	}
	if err := battle.SetCourageRewardPolicy(policy); err != nil {
		t.Fatal(err)
	}
	next, err := server.adventureCouragePolicyAt(1649, beforeMidnight.Add(time.Second))
	if err != nil || next.DayKey != "2026-10-05" {
		t.Fatal(next, err)
	}
	if battle.CourageRewardPolicy() != policy {
		t.Fatal("midnight changed an in-progress party")
	}
}

func TestMechanicalDailyBonusReachesDisplayAndDurableSettlementAfterBaseCap(t *testing.T) {
	server, sessions, _, _ := adventurePenaltyParty(t, 1)
	actor := sessions[0]
	battle, err := match.NewAdventureBattle(88, 1612, actor.Profile.PlayerID, []match.AdventureParticipant{{PlayerID: actor.Profile.PlayerID, TeamID: 1}})
	if err != nil {
		t.Fatal(err)
	}
	if err := battle.SetCourageRewardPolicy(adventurereward.ForMap(1612, 3, "2026-10-04")); err != nil {
		t.Fatal(err)
	}
	server.battles[88] = battle
	if _, err := battle.RecordNPCDeath(match.MaxAdventureBaseScore + 1); err != nil {
		t.Fatal(err)
	}
	statistics, _ := battle.PlayerStatistics(actor.Profile.PlayerID)
	if statistics.KillScore != 400_000 {
		t.Fatal("raw courage base cap regressed", statistics)
	}
	data := game.GameOverData{GameMode: game.SettlementGameModeAdventure, Results: []game.GameResultData{{
		PlayerID: actor.Profile.PlayerID, Result: game.GameResultLoss,
		Fields: (game.AdventureResultStatistics{KillCount: statistics.KillCount, KillScore: statistics.KillScore}).GameResultFields(),
	}}}
	applyAdventureOutcomeCourageMultiplier(&data)
	server.applyAdventurePetCourageBonus(&data, sessions)
	base := data.Results[0].TotalFieldScore()
	// This battle consumed no prepared prop, so the whole-party 130% rule
	// scales its final positive award once; the display and SQLite must both
	// show it without changing the unboosted base ranking below.
	itemUse := adventureItemUseSnapshotFor(battle)
	want := itemUse.apply(base * 12)
	display := adventureRewardDisplayWithPolicy(data, adventureDisplayAward{
		multiplier: battle.CourageRewardPolicy().Multiplier(), elapsedMS: 90_000,
		penaltiesEnabled: true, routeID: battle.CourageRewardPolicy().RouteID, itemUse: itemUse,
	})
	if display.Results[0].TotalFieldScore() != want || data.Results[0].TotalFieldScore() != base {
		t.Fatal("daily display changed the authoritative unboosted base")
	}
	settlement, err := adventureSettlementForPlayer(data, actor.Profile.PlayerID)
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := server.prepareAdventureRoomSettlement(actor, settlement)
	if err != nil {
		t.Fatal(err)
	}
	if prepared.settlement.Reward.AwardMultiplier != 6 || *prepared.settlement.Reward.RankingBaseCourage != 280_000 {
		t.Fatal("wrong reward or base ranking multiplier", prepared.settlement.Reward)
	}
	prepared.settlement.Reward.WholeElapsedMS = 90_000
	before := actor.Profile.GameInfo
	if err := server.persistAdventureRoomSettlements([]preparedAdventureRoomSettlement{prepared}); err != nil {
		t.Fatal(err)
	}
	profile, err := server.playerStore.Load(t.Context(), actor.UIN)
	if err != nil || profile.GameInfo.ExtPoint-before.ExtPoint != int64(want) {
		t.Fatal("map bonus did not reach persisted courage", profile.GameInfo, err)
	}
	if profile.GameInfo.Point != before.Point || profile.GameInfo.Degree != before.Degree {
		t.Fatal("map bonus changed competitive experience")
	}
}
