package probe

import (
	"bytes"
	"fmt"
	"io"
	"math"
	"net"
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/clientdata/sceneelement"
	"qqtang/internal/game/itemcatalog"
	"qqtang/internal/game/itemeffect"
	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/gm"
	"qqtang/internal/server/persistence"
)

func TestStaffFinalRewardIdentityScopeAndOverflow(t *testing.T) {
	for _, test := range []struct {
		name     string
		identity game.PlayerIdentity
		reward   uint32
		want     uint32
	}{
		{"ordinary", game.IdentityOrdinary, 100, 100},
		{"purple", game.IdentityPurpleDiamond, 100, 100},
		{"patrol", game.IdentityPatrol, 100, 120},
		{"patrol-purple", game.IdentityPatrol | game.IdentityPurpleDiamond, 100, 150},
		{"patrol-referee", game.IdentityPatrol | game.IdentityReferee, 100, 120},
		{"patrol-round-down", game.IdentityPatrol, 9, 10},
		{"patrol-zero", game.IdentityPatrol, 0, 0},
		{"patrol-overflow", game.IdentityPatrol, 3_579_139_414, math.MaxUint32},
		{"patrol-maximum", game.IdentityPatrol, math.MaxUint32, math.MaxUint32},
		{"referee", game.IdentityReferee | game.IdentityPurpleDiamond, 100, 100},
		{"streamer", game.IdentityStreamer | game.IdentityPurpleDiamond, 100, 145},
		{"streamer-patrol-purple", game.IdentityStreamer | game.IdentityPatrol | game.IdentityPurpleDiamond, 100, 165},
		{"captain-purple", game.IdentityAntiCheatCaptain | game.IdentityPatrol | game.IdentityPurpleDiamond, 100, 180},
		{"netadmin", game.IdentityNetAdmin, 100, 200},
		{"netadmin-purple", game.IdentityNetAdmin | game.IdentityPurpleDiamond, 100, 230},
		{"combined-titles", game.IdentityNetAdmin | game.IdentityPatrol, 100, 200},
		{"zero", game.IdentityNetAdmin, 0, 0},
		{"overflow", game.IdentityNetAdmin, math.MaxUint32/2 + 1, math.MaxUint32},
		{"maximum", game.IdentityNetAdmin, math.MaxUint32, math.MaxUint32},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := applyStaffFinalRewardBonus(uint32(test.identity), test.reward); got != test.want {
				t.Fatalf("final award = %d, want %d", got, test.want)
			}
		})
	}
	profile := game.DefaultPlayerProfile()
	profile.Identity = uint32(game.IdentityNetAdmin | game.IdentityPurpleDiamond)
	profile.Inventory = nil
	numerator, denominator := accountCalendarRewardMultiplier(profile, time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC))
	if numerator != 1 || denominator != 1 || applyStaffFinalRewardBonus(profile.Identity, 100) != 230 {
		t.Fatalf("staff diamond was multiplied separately: %d/%d", numerator, denominator)
	}
}

func TestNetAdminLegacyCompetitiveRewardDoublesAfterExistingBonusesAndCaps(t *testing.T) {
	for _, test := range []struct {
		name       string
		settlement competitiveSettlementCommit
		marriage   uint32
	}{
		{"purple-and-marriage", competitiveSettlementCommit{Result: game.GameResultWin, Points: 100, MoneyReward: 9}, 8},
		{"scene-pickups", competitiveSettlementCommit{Result: game.GameResultWin, Points: 100, SceneExperience: 20, MoneyReward: 9}, 0},
		{"cap-before-final-double", competitiveSettlementCommit{Result: game.GameResultWin, Points: 1000, SceneExperience: 7, PointCap: 40, MoneyReward: 9}, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := &Server{logWriter: io.Discard}
			ordinary := newChatSession(1_000_001, 1, 1, 1, nil, nil)
			ordinary.Profile.Identity = 0
			ordinary.Profile.Inventory = nil
			admin := newChatSession(1_000_002, 2, 1, 1, nil, nil)
			admin.Profile.Identity = uint32(game.IdentityNetAdmin | game.IdentityPurpleDiamond)
			admin.Profile.Inventory = nil
			ordinary.CurrentGameID, admin.CurrentGameID = 1, 1
			ordinary.departureRewardContext = &departureRewardContext{elapsedMS: 60_000}
			admin.departureRewardContext = &departureRewardContext{elapsedMS: 60_000}
			baseline, err := server.prepareCompetitiveRoomSettlement(ordinary, test.settlement, test.marriage)
			if err != nil {
				t.Fatal(err)
			}
			prepared, err := server.prepareCompetitiveRoomSettlement(admin, test.settlement, test.marriage)
			if err != nil {
				t.Fatal(err)
			}
			personal := baseline.pointEffects.FinalPoints - baseline.pointEffects.ScenePoints
			want := personal*230/100 + baseline.pointEffects.ScenePoints
			if prepared.pointEffects.FinalPoints != want || prepared.pointEffects.ScenePoints != test.settlement.SceneExperience || prepared.settlement.MoneyReward != 9 {
				t.Fatalf("admin reward = %d / money %d, ordinary reward = %d", prepared.pointEffects.FinalPoints, prepared.settlement.MoneyReward, baseline.pointEffects.FinalPoints)
			}
			cappedWant := uint32(40)*legacyAccountCalendarBonus()*230/100 + 7
			if test.settlement.PointCap != 0 && (prepared.pointEffects.BaseAllowance != 40 || prepared.pointEffects.FinalPoints != cappedWant) {
				t.Fatalf("capped award = %d, allowed base = %d, want base 40 followed by bonuses = %d", prepared.pointEffects.FinalPoints, prepared.pointEffects.BaseAllowance, cappedWant)
			}
			if test.marriage == 0 {
				before := admin.Profile.GameInfo.Point
				if err := server.commitCompetitiveSettlement(admin, test.settlement, "staff-reward"); err != nil {
					t.Fatal(err)
				}
				if got := admin.Profile.GameInfo.Point - before; got != (prepared.pointEffects.FinalPoints-prepared.pointEffects.ScenePoints)*2+prepared.pointEffects.ScenePoints {
					t.Fatalf("single-player commit = %d, room award = %d", got, prepared.pointEffects.FinalPoints)
				}
			}
		})
	}
}

func TestPatrolCompetitiveSingleAndRoomSettlementRespectBaseCap(t *testing.T) {
	server := &Server{logWriter: io.Discard}
	patrol := newChatSession(1_000_001, 1, 1, 1, nil, nil)
	patrol.CurrentGameID = 1
	patrol.departureRewardContext = &departureRewardContext{elapsedMS: 60_000}
	patrol.Profile.Identity = uint32(game.IdentityPatrol | game.IdentityPurpleDiamond)
	patrol.Profile.GameInfo.Money = 100 // keep this fixture below the unrelated wallet cap
	patrol.Profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(vipCardItemID, 1)}
	settlement := competitiveSettlementCommit{Result: game.GameResultWin, Points: 1000, SceneExperience: 7, PointCap: 40, MoneyReward: 9,
		CodexAt: time.Date(2026, 10, 8, 12, 0, 0, 0, workbookExperienceLocation)}
	prepared, err := server.prepareCompetitiveRoomSettlement(patrol, settlement, 0)
	if err != nil {
		t.Fatal(err)
	}
	// Pin Thursday; VIP adds one to the calendar factor. Staff/diamond add
	// 50%. Account progression doubles only the 120 reward points at commit.
	want := uint32(40)*(1+1)*150/100 + 7
	if prepared.pointEffects.BaseAllowance != 40 || prepared.pointEffects.FinalPoints != want || prepared.pointEffects.ScenePoints != 7 || prepared.settlement.MoneyReward != 9 {
		t.Fatalf("patrol settlement = %+v, money=%d, want %d points", prepared.pointEffects, prepared.settlement.MoneyReward, want)
	}
	before := patrol.Profile.GameInfo
	if err := server.commitCompetitiveSettlement(patrol, settlement, "patrol-single-settlement"); err != nil {
		t.Fatal(err)
	}
	if patrol.Profile.GameInfo.Point-before.Point != (want-7)*2+7 || patrol.Profile.GameInfo.Money-before.Money != 9 {
		t.Fatalf("single settlement disagrees with room reward: %+v", patrol.Profile.GameInfo)
	}
}

func TestStaffCompetitiveDisplayMatchesPersistedAward(t *testing.T) {
	for _, staff := range []struct {
		name     string
		identity game.PlayerIdentity
		want     uint32
	}{
		{"netadmin", game.IdentityNetAdmin, 595},
		{"patrol", game.IdentityPatrol, 395},
		{"streamer", game.IdentityStreamer, 382},
		{"combined", game.IdentityStreamer | game.IdentityPatrol, 432},
		{"captain", game.IdentityAntiCheatCaptain | game.IdentityPatrol, 470},
		{"netadmin-patrol", game.IdentityNetAdmin | game.IdentityPatrol, 595},
	} {
		t.Run(staff.name, func(t *testing.T) {
			store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = store.Close() })
			settings := gm.NewSettingsStore("")
			current := settings.Snapshot()
			current.ExperienceMultiplier = 9 // Independent legacy/Boss setting.
			extra := 0.5
			current.CompetitiveExperienceExtra = &extra
			if err := settings.Update(current); err != nil {
				t.Fatal(err)
			}
			admin := newChatSession(1_000_001, 1, 1, 1, nil, nil)
			admin.Profile.Identity = uint32(staff.identity | game.IdentityPurpleDiamond)
			admin.Profile.Inventory = nil
			admin.CurrentGameID = 11
			if err := store.Save(t.Context(), admin.UIN, admin.Profile); err != nil {
				t.Fatal(err)
			}
			server := &Server{config: Config{GMSettings: settings, DailyPointRules: DailyPointRules{FullRatePoints: 40_000, AboveRatePercent: 100}}, playerStore: store, logWriter: io.Discard, liveSessions: map[net.Conn]*connectionSession{nil: admin}}
			at := time.Date(2026, 10, 8, 12, 0, 0, 0, workbookExperienceLocation)
			battle := startWorkbookXPFixtureBattle(t, server, at, 11, 11, 1, []match.CompetitiveParticipant{
				{UIN: admin.UIN, PlayerID: 1, RoleID: 1, TeamID: 1}, {UIN: 1_000_002, PlayerID: 2, RoleID: 2, TeamID: 2},
			}, match.CompetitiveRuleConfig{InitialSceneItems: map[uint32]uint32{uint32(sceneelement.Experience20): 1}})
			if recorded, err := battle.RecordNativeSceneReward(1, 100, uint32(sceneelement.Experience20), 20, 40); err != nil || !recorded {
				t.Fatalf("scene pickup = %t, %v", recorded, err)
			}
			data := game.GameOverData{GameMode: game.SettlementGameModeCompetitive, Results: []game.GameResultData{{
				PlayerID: 1, Result: game.GameResultWin, Point: 100,
				Fields: []game.GameResultField{{}, {}, {Score: 100}},
			}}}
			display := server.competitiveDisplay(data, battle, 1)
			settlement := competitiveSettlementCommit{Result: game.GameResultWin, Points: 100, SceneExperience: 20}
			server.applyCompetitiveEconomyRules(&settlement, battle)
			prepared, err := server.prepareCompetitiveRoomSettlement(admin, settlement, 0)
			if err != nil {
				t.Fatal(err)
			}
			// Thursday, two humans: floor(100*(1+staff+diamond)*(2+0.5)+20).
			// The collected scene points stay outside every reward factor.
			want := (staff.want-20)*2 + 20
			if prepared.pointEffects.BaseAllowance != 100 || prepared.pointEffects.FinalPoints != staff.want || display.Results[0].Point != want || display.Results[0].TotalFieldScore() != want {
				t.Fatalf("award=%d display=%d rows=%d, want base 100 and final %d", prepared.pointEffects.FinalPoints, display.Results[0].Point, display.Results[0].TotalFieldScore(), want)
			}
			if prepared.rankingBasePoints != 120 {
				t.Fatalf("base ranking includes reward bonuses: %d, want 100+20", prepared.rankingBasePoints)
			}
			if battle.SceneRewards()[1].Experience != 20 || data.Results[0].Point != 100 {
				t.Fatal("staff bonus changed the shared scene pickup or authoritative base result")
			}
			before := admin.Profile.GameInfo.Point
			if err := server.persistCompetitiveRoomSettlements([]preparedCompetitiveRoomSettlement{prepared}); err != nil {
				t.Fatal(err)
			}
			stored, err := store.Load(t.Context(), admin.UIN)
			if err != nil || stored.GameInfo.Point-before != want {
				t.Fatalf("stored experience=%d err=%v, want increase %d", stored.GameInfo.Point, err, want)
			}
			if err := server.persistCompetitiveRoomSettlements([]preparedCompetitiveRoomSettlement{prepared}); err != nil {
				t.Fatal(err)
			}
			replayed, err := store.Load(t.Context(), admin.UIN)
			if err != nil || replayed.GameInfo.Point != stored.GameInfo.Point {
				t.Fatalf("replayed settlement awarded twice: point=%d, want %d, err=%v", replayed.GameInfo.Point, stored.GameInfo.Point, err)
			}
			rankings, err := store.PlayerRankings(t.Context(), at.Add(time.Second), 100)
			if err != nil {
				t.Fatal(err)
			}
			var basePoints int64
			for _, hour := range rankings.Hourly {
				for _, entry := range hour.Points {
					if entry.UIN == admin.UIN {
						basePoints += entry.Change
					}
				}
			}
			if basePoints != 120 {
				t.Fatalf("boosted/replayed settlement ranked as %d, want 120", basePoints)
			}
		})
	}
}

func TestStaffAdventureCourageProjectionAndPersistence(t *testing.T) {
	for _, staff := range []struct {
		name     string
		identity game.PlayerIdentity
		percent  uint32
	}{
		{"netadmin", game.IdentityNetAdmin, 230},
		{"patrol", game.IdentityPatrol, 150},
		{"streamer", game.IdentityStreamer, 145},
		{"combined", game.IdentityStreamer | game.IdentityPatrol, 165},
		{"captain", game.IdentityAntiCheatCaptain | game.IdentityPatrol, 180},
	} {
		t.Run(staff.name, func(t *testing.T) {
			for _, outcome := range []game.GameResultCode{game.GameResultWin, game.GameResultLoss} {
				t.Run(fmt.Sprint(outcome), func(t *testing.T) {
					server, sessions, _, _ := adventurePenaltyParty(t, 2)
					store := server.playerStore
					settings := gm.NewSettingsStore("")
					current := settings.Snapshot()
					extra := 1.5
					current.AdventureExperienceExtra = &extra
					if err := settings.Update(current); err != nil {
						t.Fatal(err)
					}
					admin := sessions[0]
					admin.Profile.Identity = uint32(staff.identity | game.IdentityPurpleDiamond)
					ordinary := sessions[1]
					ordinary.Profile.Identity = uint32(game.IdentityPurpleDiamond)
					for _, member := range []*connectionSession{admin, ordinary} {
						member.Profile.Inventory = nil
						if err := store.Save(t.Context(), member.UIN, member.Profile); err != nil {
							t.Fatal(err)
						}
					}
					server.config.GMSettings = settings
					data := game.GameOverData{GameMode: game.SettlementGameModeAdventure, Results: []game.GameResultData{
						{PlayerID: 1, Result: outcome, Fields: (game.AdventureResultStatistics{KillScore: 100}).GameResultFields()},
						{PlayerID: 2, Result: outcome, Fields: (game.AdventureResultStatistics{KillScore: 100}).GameResultFields()},
					}}
					applyAdventureOutcomeCourageMultiplier(&data)
					unboosted := data.Results[0].TotalFieldScore()
					server.applyAdventurePetCourageBonus(&data, []*connectionSession{admin, ordinary})
					want := (unboosted * (ordinaryAdventureCalendarBonus()*100 + 150) / 100) * staff.percent / 100
					if got := data.Results[0].TotalFieldScore(); got != want {
						t.Fatalf("staff courage=%d, ordinary=%d, want %d%% final courage", got, data.Results[1].TotalFieldScore(), staff.percent)
					}
					settlement, err := adventureSettlementForPlayer(data, 1)
					if err != nil {
						t.Fatal(err)
					}
					prepared, err := server.prepareAdventureRoomSettlement(admin, settlement)
					if err != nil {
						t.Fatal(err)
					}
					// Isolate the staff bonus at the normal (100%) adventure time tier.
					prepared.settlement.Reward.WholeElapsedMS = 90_000
					before := admin.Profile.GameInfo.ExtPoint
					competitiveBefore := admin.Profile.GameInfo.Point
					ordinarySettlement, err := adventureSettlementForPlayer(data, 2)
					if err != nil {
						t.Fatal(err)
					}
					ordinaryPrepared, err := server.prepareAdventureRoomSettlement(ordinary, ordinarySettlement)
					if err != nil {
						t.Fatal(err)
					}
					ordinaryPrepared.settlement.Reward.WholeElapsedMS = 90_000
					if err := server.persistAdventureRoomSettlements([]preparedAdventureRoomSettlement{prepared, ordinaryPrepared}); err != nil {
						t.Fatal(err)
					}
					stored, err := store.Load(t.Context(), admin.UIN)
					// The journey consumed no prepared prop, so the whole-party
					// snapshot scales the ordinary doubled credit exactly once.
					wantCredit := server.adventureItemUseSnapshotForGame(88).apply(want * 2)
					if err != nil || stored.GameInfo.ExtPoint-before != int64(wantCredit) {
						t.Fatalf("stored courage=%d err=%v, want increase %d matching the display", stored.GameInfo.ExtPoint, err, wantCredit)
					}
					if stored.GameInfo.Point != competitiveBefore {
						t.Fatal("staff adventure reward changed competitive points")
					}
				})
			}
		})
	}
}

func TestNetAdminOrdinaryPigStillAwardsZeroCourage(t *testing.T) {
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	admin := newChatSession(1_000_001, 1, 1, 1, nil, nil)
	admin.Profile.Identity = uint32(game.IdentityNetAdmin | game.IdentityPurpleDiamond)
	if err := store.Save(t.Context(), admin.UIN, admin.Profile); err != nil {
		t.Fatal(err)
	}
	pet, err := store.GrantPet(t.Context(), admin.UIN, 25106, "普通的小猪")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetPetActive(t.Context(), admin.UIN, pet.PetID, true); err != nil {
		t.Fatal(err)
	}
	admin.Profile.GameInfo.PetID = pet.PetID
	admin.SelectedRoleID = 7
	admin.Profile.Inventory = []game.ItemInfo{{ItemID: 3939, NumOfItem: 1, ItemStatus: game.ItemStatusActive,
		ItemRoleID: 7, AvailPeriod: game.LocalPermanentAvailablePeriod}}
	server := &Server{playerStore: store, logWriter: io.Discard,
		petCardItemByType: map[uint32]uint16{25106: 28007},
		itemEffectCatalog: itemeffect.NewCatalog(itemeffect.Discover([]itemcatalog.Entry{
			{ID: 28007, Name: "普通的小猪", Kind: "pet-card", Description: "具有天赋：勇气之光-100%。"},
			{ID: 3939, RegistryCategory: "npack", Description: "所获勇气增加5%"},
		})),
	}
	data := game.GameOverData{GameMode: game.SettlementGameModeAdventure, Results: []game.GameResultData{
		{PlayerID: 1, Result: game.GameResultWin, Fields: (game.AdventureResultStatistics{KillScore: 100}).GameResultFields()},
	}}
	server.applyAdventurePetCourageBonus(&data, []*connectionSession{admin})
	if got := data.Results[0].TotalFieldScore(); got != 0 {
		t.Fatalf("ordinary pig gained %d courage with administrator bonuses", got)
	}
}

func TestStaffChatIdleRewardIncludesTomeAndMatchesNotification(t *testing.T) {
	for _, test := range []struct {
		name     string
		identity game.PlayerIdentity
		tome     uint16
		want     uint32
	}{
		{"ordinary", game.IdentityOrdinary, 0, 18},
		{"purple", game.IdentityPurpleDiamond, 0, 22},
		{"patrol", game.IdentityPatrol | game.IdentityPurpleDiamond, 0, 26},
		{"streamer", game.IdentityStreamer | game.IdentityPurpleDiamond, 0, 26},
		{"combined", game.IdentityStreamer | game.IdentityPatrol | game.IdentityPurpleDiamond, 0, 28},
		{"captain", game.IdentityAntiCheatCaptain | game.IdentityPatrol | game.IdentityPurpleDiamond, 0, 32},
		{"patrol-five-times-tome", game.IdentityPatrol | game.IdentityPurpleDiamond, 4058, 134},
		{"combined-staff-titles", game.IdentityNetAdmin | game.IdentityPatrol, 0, 40},
		{"netadmin", game.IdentityNetAdmin | game.IdentityPurpleDiamond, 0, 40},
		{"ordinary-five-times-tome", game.IdentityOrdinary, 4058, 90},
		{"netadmin-five-times-tome", game.IdentityNetAdmin | game.IdentityPurpleDiamond, 4058, 206},
	} {
		t.Run(test.name, func(t *testing.T) {
			store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = store.Close() })
			serverSide, clientSide := net.Pipe()
			t.Cleanup(func() { _ = serverSide.Close(); _ = clientSide.Close() })
			if err := clientSide.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
				t.Fatal(err)
			}
			const uin uint32 = 1_000_001
			member := newChatSession(uin, 1, 1, 0, serverSide, taskPacketForTest(t, game.TaskActionCommand, uin, 2, 2))
			member.Profile.Identity = uint32(test.identity)
			member.Profile.Inventory = nil
			if test.tome != 0 {
				member.Profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(test.tome, 1)}
			}
			if err := store.Save(t.Context(), uin, member.Profile); err != nil {
				t.Fatal(err)
			}
			now := persistence.ChatTomeDayStart(time.Now()).Add(9 * time.Hour)
			if test.tome != 0 {
				if _, _, err := store.ActivateTimedEffect(t.Context(), uin, persistence.TimedEffectChatTome, test.tome, now, time.Hour); err != nil {
					t.Fatal(err)
				}
			}
			server := newChatTestServer(t, map[net.Conn]*connectionSession{serverSide: member})
			server.playerStore = store
			if _, err := server.players(); err != nil {
				t.Fatal(err)
			}
			if err := server.createSessionRoom(member, 1, byte(roomstate.GameTypeChat)); err != nil {
				t.Fatal(err)
			}
			before := member.Profile.GameInfo
			packet := readChatPacket(clientSide)
			server.grantChatIdleTick(now)
			notice := <-packet
			if notice.err != nil {
				t.Fatal(notice.err)
			}
			inspection, err := game.InspectLocalPacket(notice.packet)
			content := fmt.Sprintf("您刻苦的思考，使您获得了 %d 点经验值和 %d 点勇气值", test.want, test.want)
			if err != nil || inspection.Command != game.RoomChatNotifyCommand || !bytes.Contains(inspection.Payload, gbkChatBytes(t, content)) {
				t.Fatalf("reward notification did not match the actual %d-point award: command=%x err=%v", test.want, inspection.Command, err)
			}
			stored, err := store.Load(t.Context(), uin)
			if err != nil || stored.GameInfo.Point-before.Point != test.want || stored.GameInfo.ExtPoint-before.ExtPoint != int64(test.want) {
				t.Fatalf("stored chat rewards: points=%d courage=%d err=%v, want increase %d each", stored.GameInfo.Point, stored.GameInfo.ExtPoint, err, test.want)
			}
			if stored.GameInfo.Money != before.Money || stored.GameInfo.WinNum != before.WinNum || stored.GameInfo.LossNum != before.LossNum || stored.GameInfo.EqualNum != before.EqualNum || stored.GameInfo.ExtWinNum != before.ExtWinNum || stored.GameInfo.ExtLossNum != before.ExtLossNum || stored.GameInfo.ExtEqualNum != before.ExtEqualNum {
				t.Fatal("chat reward changed money or match counters")
			}
		})
	}
}
