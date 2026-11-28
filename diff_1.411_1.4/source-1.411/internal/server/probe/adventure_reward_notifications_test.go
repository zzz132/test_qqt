package probe

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"net"
	"reflect"
	"strings"
	"testing"
	"time"

	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/application"
	"qqtang/internal/server/persistence"
)

func TestAdventureRewardDisplayKeepsBaseAndCountsButNeverWrapsDeductions(t *testing.T) {
	battle, err := match.NewAdventureBattle(1, 2, 1, []match.AdventureParticipant{{PlayerID: 1, RoleID: 1, TeamID: 1}})
	if err != nil {
		t.Fatal(err)
	}
	battle.FreezeFinalDoorwayClock()
	data := game.GameOverData{GameMode: game.SettlementGameModeAdventure, Results: []game.GameResultData{
		{PlayerID: 1, Result: game.GameResultWin, Point: 100, Fields: []game.GameResultField{{Count: 2, Score: 50}, {Count: 3, Score: 75}}},
	}}
	display := adventureRewardDisplay(data, battle)
	if display.Results[0].Point != 0 || display.Results[0].TotalFieldScore() != 0 || display.Results[0].Fields[1].Count != 3 {
		t.Fatalf("penalized legacy result = %+v", display)
	}
	if data.Results[0].Point != 100 || data.Results[0].TotalFieldScore() != 125 {
		t.Fatalf("reward baseline mutated = %+v", data)
	}
	ordinary := adventureRewardDisplay(data, nil)
	if ordinary.Results[0].TotalFieldScore() != 125 || ordinary.Results[0].Point != 0 {
		t.Fatalf("ordinary courage display = %+v", ordinary)
	}
	ordinary.Results[0].Fields[0].Score = 1
	if data.Results[0].Fields[0].Score != 50 {
		t.Fatal("result fields still alias baseline")
	}
}

func TestAdventureRewardNoticeReportsActualChargesAndCanBeEncoded(t *testing.T) {
	for _, reward := range []persistence.AdventureReward{
		{ExperienceMultiplier: 60, CourageMultiplier: 30, DeductedExperience: 625, DeductedCourage: 0},
		{ExperienceMultiplier: 60, CourageMultiplier: 100, DeductedExperience: 0, DeductedCourage: 10000},
		{CourageMultiplier: 1, AwardedExperience: 300, DeductedCourage: 100},
		{CourageMultiplier: 100, DeductedCourage: uint64(game.MaxAdventureExperience)},
		{AwardedExperience: 100, WholeElapsedMS: 40000},
		{AwardedExperience: 200, WholeElapsedMS: 600001},
	} {
		message := adventureRewardMessage(reward, game.GameInfo{Point: 1234, ExtPoint: 5678})
		if !strings.Contains(message, "现有探险经验（勇气）5678") || strings.Contains(message, "1234") {
			t.Fatal(message)
		}
		if reward.DeductedExperience == 625 && !strings.Contains(message, "扣除625") {
			t.Fatal(message)
		}
		if reward.DeductedCourage == 10000 && !strings.Contains(message, "扣除10000") {
			t.Fatal(message)
		}
		if (reward.CourageMultiplier != 0 || reward.ExperienceMultiplier != 0) && !strings.Contains(message, "面板不显示扣分") {
			t.Fatal(message)
		}
		if strings.Contains(message, "倍率") || strings.Contains(message, "%") || strings.Contains(message, "×") {
			t.Fatal(message)
		}
		template := testLocalRoutedPacketWithPayload(t, game.GameEventRequestCommand, 3, 0xffff, 1, 1000001, nil)
		if _, err := game.BuildLocalRoomChatNotification(template, game.RoomChatNotification{
			SourcePlayerID: game.RoomChatSystemSourcePlayerID, DestinationPlayerID: 1, Content: message,
		}); err != nil {
			t.Fatalf("notice does not fit legacy client: %s: %v", message, err)
		}
	}
}

func TestLateAdventureRewardBalanceSyncPreservesAnotherMatchAndPendingShopChanges(t *testing.T) {
	profile := game.DefaultPlayerProfile()
	profile.PlayerID, profile.SectionID = 123, 7
	profile.GameInfo.RoleID, profile.GameInfo.Money = 9, 625
	session := &connectionSession{UIN: 1000001, Profile: profile, RoomID: 66,
		CurrentGameID: 987, CurrentStageGameID: 988, CurrentMapID: 1602,
		SelectedRoleID: 9, SelectedTeamID: 3}
	pending := clonePlayerProfile(profile)
	pending.GameInfo.Point, pending.GameInfo.ExtPoint, pending.GameInfo.Money = 999, 888, 25
	session.pendingProfile.Store(&pending)
	applyAdventureRewardBalances(session, game.GameInfo{Point: 12, ExtPoint: 34, Degree: 2})
	if session.RoomID != 66 || session.CurrentGameID != 987 || session.CurrentStageGameID != 988 || session.CurrentMapID != 1602 ||
		session.Profile.PlayerID != 123 || session.Profile.SectionID != 7 || session.SelectedRoleID != 9 || session.SelectedTeamID != 3 || session.Profile.GameInfo.Money != 625 {
		t.Fatalf("late reward overwrote live routing/profile: %+v", session.Profile)
	}
	if session.Profile.GameInfo.Point != 12 || session.Profile.GameInfo.ExtPoint != 34 || session.Profile.GameInfo.Degree != 2 {
		t.Fatal("late reward did not replace balances")
	}
	queued := session.pendingProfile.Load()
	if queued.GameInfo.Point != 12 || queued.GameInfo.ExtPoint != 34 || queued.GameInfo.Money != 25 || pending.GameInfo.Point != 999 {
		t.Fatalf("pending snapshot lost unrelated shop changes or still has old balances: %+v", queued)
	}
}

type adventureRewardNotificationRepository struct {
	application.PlayerRepository
	profile game.PlayerProfile
	err     error
	loaded  []uint32
}

func (repository *adventureRewardNotificationRepository) Load(_ context.Context, uin uint32) (game.PlayerProfile, error) {
	repository.loaded = append(repository.loaded, uin)
	return clonePlayerProfile(repository.profile), repository.err
}

func TestAdventureRewardNotificationUsesLatestAccountSnapshotWithoutChangingCurrentMatch(t *testing.T) {
	for _, tc := range []struct {
		name    string
		pending bool
		loadErr error
	}{
		{name: "latest_durable_account", pending: true},
		{name: "read_failure_queued_shop_metadata", pending: true, loadErr: errors.New("temporary read failure")},
		{name: "read_failure_committed_profile", loadErr: errors.New("temporary read failure")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const uin = uint32(1000001)
			profile := game.DefaultPlayerProfile()
			profile.PlayerID, profile.SectionID = 123, 7
			profile.GameInfo.Point, profile.GameInfo.ExtPoint, profile.GameInfo.Degree = 12, 4_500_097_925, 2
			profile.GameInfo.RoleID, profile.GameInfo.Money = 9, 625
			serverEnd, clientEnd := net.Pipe()
			defer serverEnd.Close()
			defer clientEnd.Close()
			if err := clientEnd.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
				t.Fatal(err)
			}
			session := &connectionSession{UIN: uin, Profile: profile, RoomID: 66,
				CurrentGameID: 987, CurrentStageGameID: 988, CurrentMapID: 1602,
				SelectedRoleID: 9, SelectedTeamID: 3, connection: serverEnd}
			session.notePacket(testLocalRoutedPacketWithPayload(t, game.GameEventRequestCommand, 3, 0xffff, session.RoomID, uin, nil))
			session.adventureStateReady.Store(true)
			latest := clonePlayerProfile(profile)
			latest.PlayerID, latest.SectionID, latest.GameInfo.RoleID = 1, 1, 0
			latest.GameInfo.Money = 25
			latest.GameInfo.WinNum, latest.GameInfo.LossNum, latest.GameInfo.EqualNum = 101, 102, 103
			latest.GameInfo.ExtWinNum, latest.GameInfo.ExtLossNum, latest.GameInfo.ExtEqualNum = 104, 105, 106
			latest.GameInfo.PetID, latest.GameInfo.OrgID = 107, 108
			latest.Identity, latest.Honor = 109, 110
			latest.PatternPoints = []game.PatternPoint{{GameMode: game.PatternGameModeMatch, PatternPoint: 211, PatternLevel: 2, LevelValue: 2000}}
			pending := clonePlayerProfile(latest)
			pending.GameInfo.Point, pending.GameInfo.ExtPoint, pending.GameInfo.Degree = 999, 888, 77
			if tc.loadErr == nil {
				// A queued projection can itself be older than durable account data.
				pending.GameInfo.Money, pending.GameInfo.WinNum = 45, 50
			}
			if tc.pending {
				session.pendingProfile.Store(&pending)
			}
			repository := &adventureRewardNotificationRepository{profile: latest, err: tc.loadErr}
			players, err := application.NewPlayerService(repository, nil)
			if err != nil {
				t.Fatal(err)
			}
			var logs bytes.Buffer
			server := &Server{playerService: players, logWriter: &logs}
			reward := persistence.AdventureReward{UIN: uin, GameID: 88, Final: true, AwardedExperience: 100}
			reads := readChatPackets(clientEnd, 3)
			server.writeAdventureRewardNotifications(session, &reward, session.RoomID, reward.GameID)
			refreshRead := <-reads
			if refreshRead.err != nil {
				t.Fatal(refreshRead.err)
			}
			refresh, err := game.InspectLocalPacket(refreshRead.packet)
			if err != nil || refresh.Command != game.PointsRefreshNotifyCommand || len(refresh.Payload) < 60 {
				t.Fatalf("balance notification = %+v, %v", refresh, err)
			}
			want := latest
			if tc.loadErr != nil {
				want = profile
				if tc.pending {
					want = clonePlayerProfile(pending)
					want.GameInfo.Point, want.GameInfo.ExtPoint, want.GameInfo.Degree = profile.GameInfo.Point, profile.GameInfo.ExtPoint, profile.GameInfo.Degree
				}
			}
			wantBody, err := (game.PointsRefreshNotification{UIN: uin, Time: binary.BigEndian.Uint32(refresh.Payload[4:8]),
				GameInfo: want.GameInfo, Identity: want.Identity, Honor: want.Honor, Patterns: want.PatternPoints}).MarshalNetworkBinary()
			if err != nil || !bytes.Equal(refresh.Payload, wantBody) {
				t.Fatalf("account snapshot rolled back on wire: got=%x want=%x (%v)", refresh.Payload, wantBody, err)
			}
			progressRead := <-reads
			if progressRead.err != nil {
				t.Fatal(progressRead.err)
			}
			progress, err := game.InspectLocalPacket(progressRead.packet)
			if err != nil || progress.Command != game.SectionChatNotifyCommand ||
				binary.BigEndian.Uint32(progress.Payload[len(progress.Payload)-24:]) != 0 ||
				!bytes.Contains(progress.Payload, []byte(game.AdventureProgressPrefix)) {
				t.Fatalf("exact courage did not follow committed balance: %+v, %v", progress, err)
			}
			noticeRead := <-reads
			if noticeRead.err != nil {
				t.Fatal(noticeRead.err)
			}
			notice, err := game.InspectLocalPacket(noticeRead.packet)
			if err != nil || notice.Command != game.RoomChatNotifyCommand || len(notice.Payload) < 4 || binary.BigEndian.Uint16(notice.Payload[2:4]) != session.Profile.PlayerID {
				t.Fatalf("notice lost current room player routing = %+v, %v", notice, err)
			}
			if !reflect.DeepEqual(session.Profile, profile) || session.RoomID != 66 || session.CurrentGameID != 987 || session.CurrentStageGameID != 988 ||
				session.CurrentMapID != 1602 || session.SelectedRoleID != 9 || session.SelectedTeamID != 3 {
				t.Fatal("notification overwrote current match/profile")
			}
			if queued := session.pendingProfile.Load(); tc.pending && (queued != &pending || !reflect.DeepEqual(*queued, pending)) {
				t.Fatal("notification changed queued shop snapshot")
			}
			if len(repository.loaded) != 1 || repository.loaded[0] != uin {
				t.Fatalf("authority read accounts = %v", repository.loaded)
			}
			if strings.Contains(logs.String(), "adventure_reward_notification_reload_failed") != (tc.loadErr != nil) {
				t.Fatalf("read failure warning = %s", logs.String())
			}
		})
	}
}
