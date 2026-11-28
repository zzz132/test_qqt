package probe

import (
	"bytes"
	"fmt"
	"net"
	"reflect"
	"testing"
	"time"

	"qqtang/internal/game/adventurereward"
	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/gm"
)

func qqt4ReserveCompetitiveDay(t *testing.T, server *Server, at time.Time, mode uint32) {
	t.Helper()
	day := at.In(workbookExperienceLocation).Format("2006-01-02")
	if err := server.playerStore.SetTomorrowDailyRotation(t.Context(), at.AddDate(0, 0, -1), day, &mode, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := server.playerStore.EnsureDailyCompetitiveMode(t.Context(), day); err != nil {
		t.Fatal(err)
	}
}

func TestQQT4TodayCompetitivePrivateState(t *testing.T) {
	for _, mode := range []uint32{1, 2, 3, 4, 5, 6, 7, 8, 13} {
		t.Run(fmt.Sprint(mode), func(t *testing.T) {
			const uin = uint32(1000001)
			request := testLocalRoutedPacketWithPayload(t, game.SectionChatCommand, 2, 0xffff, 1, uin, nil)
			serverEnd, clientEnd := net.Pipe()
			peerServer, peerClient := net.Pipe()
			t.Cleanup(func() { serverEnd.Close(); clientEnd.Close(); peerServer.Close(); peerClient.Close() })
			actor := newChatSession(uin, 1, 7, 0, serverEnd, request)
			peer := newChatSession(uin+1, 2, 7, 0, peerServer, request)
			actor.RoomID, peer.RoomID = 7, 7
			actor.liveRoomID.Store(7)
			peer.liveRoomID.Store(7)
			server := newChatTestServer(t, map[net.Conn]*connectionSession{serverEnd: actor, peerServer: peer})
			server.playerStore = openStaffMuteStore(t)
			qqt4ReserveCompetitiveDay(t, server, time.Now(), mode)
			server.config.GMSettings = gm.NewSettingsStore("")
			settings := server.config.GMSettings.Snapshot()
			settings.CompetitiveDailyMode = mode
			if err := server.config.GMSettings.Update(settings); err != nil {
				t.Fatal(err)
			}
			result, ok := server.handlePlayerFeatureCommand(actor, request, "/qqt today-competitive sync 9", false)
			if !ok || result.postResponse == nil || result.result != "qqt_today_competitive" {
				t.Fatalf("daily competitive request not handled: %s", result.result)
			}
			clientEnd.SetReadDeadline(time.Now().Add(time.Second))
			packets := readChatPackets(clientEnd, 1)
			result.postResponse()
			frame := <-packets
			if frame.err != nil {
				t.Fatal(frame.err)
			}
			notice, err := game.InspectLocalPacket(frame.packet)
			want := fmt.Sprintf("QQT_COMPETITIVE_TODAY|9|%d|7|%d|30", uin, mode)
			if err != nil || notice.Command != game.SectionChatNotifyCommand || !bytes.Contains(notice.Payload, []byte(want)) {
				t.Fatalf("private state mismatch: %+v, %v, want %s", notice, err, want)
			}
			expectNoAdventurePacket(t, peerClient)
		})
	}
}

func TestQQT4TodayCompetitiveRejectsMalformedAndHasNoSideEffects(t *testing.T) {
	request := testLocalRoutedPacketWithPayload(t, game.RoomChatCommand, 2, 0xffff, 1, 1000001, nil)
	actor := newChatSession(1000001, 1, 7, 0, nil, request)
	server := newChatTestServer(t, nil)
	server.config.GMSettings = gm.NewSettingsStore("")
	before := server.config.GMSettings.Snapshot()
	for _, command := range []string{
		"/qqt today-competitive", "/qqt today-competitive sync", "/qqt today-competitive sync 0",
		"/qqt today-competitive sync -1", "/qqt today-competitive sync 4294967296",
		"/qqt today-competitive sync x", "/qqt today-competitive sync 1 extra", "/qqt today-competitive set 8",
	} {
		result, ok := server.handlePlayerFeatureCommand(actor, request, command, true)
		if !ok || result.postResponse != nil || result.result != "qqt_today_competitive_invalid_request" {
			t.Fatalf("invalid command escaped private dispatcher: %s: %s", command, result.result)
		}
	}
	if got := server.config.GMSettings.Snapshot(); got.CompetitiveDailyMode != before.CompetitiveDailyMode || got.CompetitiveDailyExperienceBase != before.CompetitiveDailyExperienceBase {
		t.Fatal("read-only request changed settings")
	}
}

func TestQQT4TodayCompetitiveTracksGMWithoutChangingFrozenBattle(t *testing.T) {
	server, session := qqt1ExperienceFixture(t)
	settings := server.config.GMSettings.Snapshot()
	settings.CompetitiveDailyMode = 1
	if err := server.config.GMSettings.Update(settings); err != nil {
		t.Fatal(err)
	}
	qqt4ReserveCompetitiveDay(t, server, workbookTestTime(8), 1)
	old := qqt1ExperienceStart(t, server, session, 810, 3, workbookTestTime(8), false)
	oldPolicy, _ := old.ExperiencePolicy()
	if !oldPolicy.Featured || oldPolicy.Uncapped || oldPolicy.DailyLimit != 400000 {
		t.Fatal("featured policy not active")
	}
	settings.CompetitiveDailyMode = 8
	if err := server.config.GMSettings.Update(settings); err != nil {
		t.Fatal(err)
	}
	qqt4ReserveCompetitiveDay(t, server, workbookTestTime(9), 8)
	request := testLocalRoutedPacketWithPayload(t, game.SectionChatCommand, 2, 0xffff, 1, session.UIN, nil)
	result, _ := server.handlePlayerFeatureCommand(session, request, "/qqt today-competitive sync 1", false)
	if result.result != "qqt_today_competitive" || result.postResponse == nil {
		t.Fatal(result.result)
	}
	newBattle := qqt1ExperienceStart(t, server, session, 811, 3, workbookTestTime(9), false)
	newPolicy, _ := newBattle.ExperiencePolicy()
	stillOld, _ := old.ExperiencePolicy()
	if newPolicy.FeaturedModeID != 8 || newPolicy.Featured || !reflect.DeepEqual(stillOld, oldPolicy) {
		t.Fatal("GM refresh changed frozen round or ignored next-game setting", newPolicy, stillOld)
	}
}

func TestQQT4TodayCompetitiveAutomaticSelectionMatchesRealStart(t *testing.T) {
	server, session := qqt1ExperienceFixture(t)
	now := time.Now()
	selected, err := server.todayCompetitiveAt(now)
	if err != nil {
		t.Fatal(err)
	}
	var mapID uint32
	for _, id := range server.mapCatalog.CompetitiveIDs() {
		entry, _ := server.mapCatalog.CompetitiveMap(id)
		if entry.NativeRule == selected {
			mapID = id
			break
		}
	}
	if mapID == 0 {
		t.Fatalf("random mode %d has no native map", selected)
	}
	participants := []match.CompetitiveParticipant{{PlayerID: 1, UIN: 1, RoleID: 1, TeamID: 1}, {PlayerID: 2, UIN: 2, RoleID: 1, TeamID: 2}, {PlayerID: 3, UIN: 3, RoleID: 1, TeamID: 2}}
	if err := server.replaceCompetitiveBattle(850, mapID, session.Profile.PlayerID, participants, match.CompetitiveRuleConfig{}); err != nil {
		t.Fatal(err)
	}
	battle, err := server.competitiveBattle(850)
	if err != nil {
		t.Fatal(err)
	}
	policy, ok := battle.ExperiencePolicy()
	if !ok || policy.FeaturedModeID != selected || policy.ModeID != selected || !policy.Featured || policy.Uncapped || policy.DailyLimit != 400000 {
		t.Fatal("daily display selection and real GAME_BEGIN disagree", policy)
	}
	day, route, _, err := server.todayAdventureAt(now)
	if err != nil {
		t.Fatal(err)
	}
	entry, ok := adventurereward.LookupRoute(route)
	if !ok {
		t.Fatal(route)
	}
	courage, err := server.adventureCouragePolicyAt(entry.FirstMap, now)
	if err != nil || courage.DayKey != day || courage.DailyRouteID != route || courage.DailyMultiplier != 2 {
		t.Fatal(courage, err)
	}
}
