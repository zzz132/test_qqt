package probe

import (
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	"qqtang/internal/game/itemcatalog"
	"qqtang/internal/game/itemeffect"
	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/application"
	"qqtang/internal/server/gm"
	"qqtang/internal/server/persistence"
)

func workbookTestTime(day int) time.Time {
	return time.Date(2026, time.October, day, 12, 0, 0, 0, workbookExperienceLocation)
}

func TestWorkbookXPOutcomeAndCurrencySeparation(t *testing.T) {
	for _, tc := range []struct {
		result    game.GameResultCode
		xp, money uint32
	}{{game.GameResultWin, 50, 50}, {game.GameResultLoss, 30, 25}, {game.GameResultDraw, 35, 30}} {
		if got := workbookOutcomeBasePoints(tc.result); got != tc.xp {
			t.Fatalf("XP %d want %d", got, tc.xp)
		}
		if got := competitiveOutcomeMoney(tc.result); got != tc.money {
			t.Fatalf("currency %d want %d", got, tc.money)
		}
	}
}

func TestWorkbookXPFormulaPopulationAndSingleRounding(t *testing.T) {
	for _, tc := range []struct {
		name                                          string
		day                                           int
		featured                                      bool
		extra                                         int64
		humans, base, scene, identity, marriage, want uint32
		vip                                           bool
		outcome                                       string
	}{
		{name: "no_authenticated_human_zero", day: 8, humans: 0, base: 50, scene: 100, want: 0},
		{name: "solo_80pct", day: 8, humans: 1, base: 50, want: 80},
		{name: "solo_80pct_and_scene", day: 8, humans: 1, base: 50, scene: 100, want: 180},
		{name: "solo_featured_80pct", day: 8, featured: true, humans: 1, base: 50, want: 80},
		{name: "solo_weekend_80pct", day: 10, humans: 1, base: 50, want: 60},
		{name: "two_100pct", day: 8, humans: 2, base: 50, want: 100},
		{name: "three_no_population_bonus", day: 8, humans: 3, base: 50, want: 100},
		{name: "four_no_population_bonus", day: 8, humans: 4, base: 50, want: 100},
		{name: "eight_no_population_bonus", day: 8, humans: 8, base: 50, want: 100},
		{name: "Friday_no_weekend", day: 9, humans: 3, base: 50, want: 100},
		{name: "Saturday_replaces_daily_with_1_5x", day: 10, humans: 3, base: 50, want: 75},
		{name: "Sunday_replaces_daily_with_1_5x", day: 11, humans: 3, base: 50, want: 75},
		{name: "Monday_2x", day: 12, humans: 3, base: 50, want: 100},
		{name: "featured_weekday", day: 8, featured: true, humans: 3, base: 50, want: 100},
		{name: "featured_weekend_fixed2", day: 10, featured: true, humans: 3, base: 50, want: 100},
		{name: "GM_extra_weekend_adds_to_1_5", day: 10, extra: 100, humans: 3, base: 50, want: 125},
		{name: "legacy_reduction", day: 10, extra: -90, humans: 3, base: 50, want: 30},
		{name: "two_draw_floor", day: 10, humans: 2, base: 30, outcome: "draw", want: 52},
		{name: "two_draw_vip_one_round", day: 10, humans: 2, base: 30, outcome: "draw", vip: true, want: 87},
		{name: "two_draw_purple", day: 10, humans: 2, base: 30, outcome: "draw", identity: uint32(game.IdentityPurpleDiamond), want: 68},
		{name: "retired_marriage_bonus_ignored", day: 10, humans: 2, base: 30, outcome: "draw", marriage: 8, want: 52},
		{name: "scene_no_personal_bonus", day: 8, humans: 3, base: 50, scene: 100, vip: true, want: 250},
		{name: "admin_no_scene_double", day: 8, humans: 3, base: 50, scene: 100, identity: uint32(game.IdentityNetAdmin), want: 300},
		{name: "patrol_no_scene_bonus", day: 8, humans: 3, base: 50, scene: 100, identity: uint32(game.IdentityPatrol), want: 220},
		{name: "admin_patrol_no_stack", day: 8, humans: 3, base: 50, scene: 100, identity: uint32(game.IdentityNetAdmin | game.IdentityPatrol), want: 300},
		{name: "patrol_draw_one_floor", day: 10, humans: 2, base: 30, outcome: "draw", identity: uint32(game.IdentityPatrol), want: 63},
		{name: "patrol_purple_draw_one_floor", day: 10, humans: 2, base: 30, outcome: "draw", identity: uint32(game.IdentityPatrol | game.IdentityPurpleDiamond), want: 78},
		{name: "streamer_purple_additive", day: 8, humans: 3, base: 100, identity: uint32(game.IdentityStreamer | game.IdentityPurpleDiamond), want: 290},
		{name: "combined_purple_additive", day: 8, humans: 3, base: 100, identity: uint32(game.IdentityStreamer | game.IdentityPatrol | game.IdentityPurpleDiamond), want: 330},
		{name: "captain_single_1_8_multiplier", day: 8, humans: 3, base: 100, identity: game.IdentityWithStaffPerks(uint32(game.IdentityAntiCheatCaptain)), want: 360},
	} {
		t.Run(tc.name, func(t *testing.T) {
			at := workbookTestTime(tc.day)
			profile := game.DefaultPlayerProfile()
			profile.Identity = tc.identity
			profile.Inventory = nil
			if tc.vip {
				profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(vipCardItemID, 1)}
			}
			server := &Server{logWriter: io.Discard}
			session := &connectionSession{UIN: 1, Profile: profile, CurrentGameID: 77}
			policy := &workbookExperiencePolicy{GlobalNumerator: workbookGlobalNumerator(at, tc.featured, tc.extra), Humans: tc.humans}
			result := game.GameResultWin
			if tc.outcome == "draw" {
				result = game.GameResultDraw
			}
			if tc.outcome == "loss" {
				result = game.GameResultLoss
			}
			settlement := competitiveSettlementCommit{CodexAt: at, Result: result, Points: tc.base, SceneExperience: tc.scene, PointCap: 300, WorkbookExperience: policy}
			effects, _, err := server.competitiveSettlementRewardEffectsAtElapsed(session, settlement, 60000, true)
			if err != nil {
				t.Fatal(err)
			}
			if got := finishWorkbookExperience(effects, tc.marriage); got != tc.want {
				t.Fatalf("got %d want %d", got, tc.want)
			}
		})
	}
}

func TestWorkbookXPShortRoundZeroForSoloAndAllBonuses(t *testing.T) {
	server := &Server{config: Config{DailyPointRules: DailyPointRules{MinimumRoundSeconds: 30, ShortRoundPoints: 2}}, logWriter: io.Discard}
	profile := game.DefaultPlayerProfile()
	profile.Identity = 0
	profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(vipCardItemID, 1)}
	for _, tc := range []struct{ humans, want uint32 }{{0, 0}, {1, 0}, {2, 0}, {3, 0}} {
		settlement := competitiveSettlementCommit{Result: game.GameResultWin, Points: 300, SceneExperience: 999, CodexAt: workbookTestTime(8), WorkbookExperience: &workbookExperiencePolicy{GlobalNumerator: 400, Humans: tc.humans, MinimumRoundSeconds: 30, ShortRoundPoints: 2}}
		effects, _, err := server.competitiveSettlementRewardEffectsAtElapsed(&connectionSession{UIN: 1, Profile: profile}, settlement, 29999, true)
		if err != nil {
			t.Fatal(err)
		}
		if got := finishWorkbookExperience(effects, 100); got != tc.want {
			t.Fatalf("humans %d got %d", tc.humans, got)
		}
	}
}

func TestWorkbookXPBeijingBoundariesAndQuota(t *testing.T) {
	friday := time.Date(2026, 10, 9, 15, 59, 59, 999999999, time.UTC)
	saturday := friday.Add(time.Nanosecond)
	sundayEnd := time.Date(2026, 10, 11, 15, 59, 59, 999999999, time.UTC)
	monday := sundayEnd.Add(time.Nanosecond)
	for _, tc := range []struct {
		at                 time.Time
		ordinary, featured uint32
	}{{friday, 400, 400}, {saturday, 300, 400}, {sundayEnd, 300, 400}, {monday, 400, 400}} {
		for _, at := range []time.Time{tc.at, tc.at.In(time.FixedZone("elsewhere", -7*3600))} {
			if got := workbookGlobalNumerator(at, false, 0); got != tc.ordinary {
				t.Fatalf("ordinary %v %d", at, got)
			}
			if got := workbookGlobalNumerator(at, true, 0); got != tc.featured {
				t.Fatalf("featured %v %d", at, got)
			}
		}
	}
	if game.DoubledDailyExperienceLimit(workbookGlobalNumerator(saturday, false, 113)*500) != 526000 {
		t.Fatal("fractional GM cap")
	}
}

func TestWorkbookXPOutcomeNormalizationCannotRestoreUnobservableRewards(t *testing.T) {
	server, session, _, _ := spectatorRewardFixture(t)
	for _, result := range []game.GameResultCode{game.GameResultWin, game.GameResultDraw, game.GameResultLoss} {
		for _, elapsed := range []uint32{20_000, 60_000} {
			for _, humans := range []uint32{0, 1, 3} {
				settlement := competitiveSettlementCommit{
					Result: result, Points: competitiveOutcomeBasePoints(result) + 100,
					CodexAt:            workbookTestTime(8),
					WorkbookExperience: &workbookExperiencePolicy{GlobalNumerator: 400, Humans: humans, MinimumRoundSeconds: 30, ShortRoundPoints: 2},
				}
				effects, _, err := server.competitiveSettlementRewardEffectsAtElapsed(session, settlement, elapsed, false)
				if err != nil {
					t.Fatal(err)
				}
				if got := finishWorkbookExperience(effects, 100); got != 0 {
					t.Fatalf("humans=%d result=%d elapsed=%d ineligible normalization minted %d", humans, result, elapsed, got)
				}
			}
		}
	}
}

func TestWorkbookXPInitialUniqueHumansSurviveDeparture(t *testing.T) {
	participants := []match.CompetitiveParticipant{{PlayerID: 1, RoleID: 1, UIN: 100, TeamID: 1}, {PlayerID: 2, RoleID: 1, UIN: 200, TeamID: 2}, {PlayerID: 3, RoleID: 1, UIN: 100, TeamID: 2}, {PlayerID: 4, RoleID: 1, UIN: 300, TeamID: 2, Source: match.CompetitiveParticipantVirtualAI}, {PlayerID: 5, RoleID: 1, TeamID: 2}}
	battle, err := match.NewCompetitiveBattle(91, 101, 1, participants)
	if err != nil {
		t.Fatal(err)
	}
	if got := workbookInitialHumans(battle.Participants()); got != 2 {
		t.Fatal(got)
	}
	if _, err := battle.RecordDeparture(2); err != nil {
		t.Fatal(err)
	}
	if got := workbookInitialHumans(battle.Participants()); got != 2 {
		t.Fatalf("departure changed population %d", got)
	}
}

func TestWorkbookXPStampKeepsCurrencyAndFreezesDate(t *testing.T) {
	battle, err := match.NewCompetitiveBattle(91, 101, 1, []match.CompetitiveParticipant{{PlayerID: 1, RoleID: 1, UIN: 100, TeamID: 1}, {PlayerID: 2, RoleID: 1, UIN: 200, TeamID: 2}})
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 10, 9, 15, 59, 59, 0, time.UTC)
	server := &Server{config: Config{GMSettings: gm.NewSettingsStore("")}, logWriter: io.Discard}
	battle.PinExperiencePolicy(at, server.buildWorkbookExperiencePolicy)
	codexAt := at.Add(time.Minute)
	settlement := competitiveSettlementCommit{CodexAt: codexAt, Result: game.GameResultLoss, Points: 25, MoneyReward: 10}
	server.applyCompetitiveEconomyRules(&settlement, battle)
	if settlement.Points != 25 || settlement.OutcomeBasePoints != 30 || settlement.MoneyReward != 35 || settlement.WorkbookExperience == nil {
		t.Fatalf("bad stamp %+v", settlement)
	}
	if !settlement.CodexAt.Equal(codexAt) || !settlement.WorkbookExperience.Award.At.Equal(at) || settlement.WorkbookExperience.Award.Limit != 200000 {
		t.Fatalf("changed day %+v", settlement.WorkbookExperience)
	}
	if settlement.WorkbookExperience.Humans != 2 {
		t.Fatal("wrong humans")
	}
}

func TestWorkbookXPSaturationAndFractionalBonuses(t *testing.T) {
	effects := competitivePointEffects{WorkbookReward: &workbookExperienceReward{points: big.NewRat(35*10003, 10000), outcomeNumerator: 10, policy: workbookExperiencePolicy{GlobalNumerator: 600, Humans: 2}}}
	if got := finishWorkbookExperience(effects, 8); got != 105 {
		t.Fatal(got)
	}
	effects.WorkbookReward.points = new(big.Rat).SetInt(new(big.Int).Lsh(big.NewInt(1), 100))
	if got := finishWorkbookExperience(effects, 100); got != ^uint32(0) {
		t.Fatal(got)
	}
}

func TestWorkbookXPBossAndAdventureOldPolicyRemain(t *testing.T) {
	battle, err := match.NewCompetitiveBattleWithRuleConfig(93, 101, 1, []match.CompetitiveParticipant{{PlayerID: 1, RoleID: 1, UIN: 100, TeamID: 1}}, match.CompetitiveRuleConfig{
		ConclusionPolicy: match.CompetitiveConclusionClientRule, TeamTopology: match.CompetitiveTeamsCooperative, Objective: match.CompetitiveObjectiveBoss,
		BossID: "test-boss-xp-only", BossEntityIDs: []uint16{900},
	})
	if err != nil {
		t.Fatal(err)
	}
	server := &Server{config: Config{GMSettings: gm.NewSettingsStore("")}, logWriter: io.Discard}
	settlement := competitiveSettlementCommit{Result: game.GameResultLoss, Points: 25, MoneyReward: 7}
	server.applyCompetitiveEconomyRules(&settlement, battle)
	if !settlement.BossRound || settlement.WorkbookExperience != nil || settlement.Points != 25 || settlement.MoneyReward != 7 {
		t.Fatalf("Boss entered new path %+v", settlement)
	}
	profile := game.DefaultPlayerProfile()
	profile.Identity = 0
	profile.Inventory = nil
	numerator, denominator := accountCalendarRewardMultiplier(profile, workbookTestTime(9))
	if numerator != 2 || denominator != 1 {
		t.Fatal("changed legacy Friday courage/Boss calendar")
	}
	if n, d := adventureOutcomeMultiplier(game.GameResultWin); n != 3 || d != 2 {
		t.Fatal("changed adventure outcome")
	}
}

func TestWorkbookXPStampRepeatedDoesNotAddOutcomeTwice(t *testing.T) {
	battle, err := match.NewCompetitiveBattle(91, 101, 1, []match.CompetitiveParticipant{{PlayerID: 1, RoleID: 1, UIN: 100, TeamID: 1}, {PlayerID: 2, RoleID: 1, UIN: 200, TeamID: 2}})
	if err != nil {
		t.Fatal(err)
	}
	settlement := competitiveSettlementCommit{Result: game.GameResultDraw, Points: 30}
	server := &Server{}
	battle.PinExperiencePolicy(workbookTestTime(8), server.buildWorkbookExperiencePolicy)
	server.stampWorkbookExperience(&settlement, battle)
	first := *settlement.WorkbookExperience
	for i := 0; i < 5; i++ {
		server.stampWorkbookExperience(&settlement, battle)
	}
	if settlement.Points != 30 || *settlement.WorkbookExperience != first {
		t.Fatalf("repeated stamp %+v", settlement)
	}
}

func TestWorkbookXPDisplayCommitAndReplayUseSameIndependentQuota(t *testing.T) {
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	store.SetCompetitiveDailyExperienceLimit(func() uint32 { return 1 })
	profile := game.DefaultPlayerProfile()
	profile.Identity = 0
	profile.Inventory = nil
	if err := store.Save(t.Context(), 1, profile); err != nil {
		t.Fatal(err)
	}
	service, err := application.NewPlayerService(store, nil)
	if err != nil {
		t.Fatal(err)
	}
	at := workbookTestTime(8)
	award := persistence.CompetitiveExperienceAward{At: at, Bucket: persistence.CompetitiveExperienceBucketOrdinary, Limit: 200000}
	seeded, err := service.ApplyCompetitiveSettlements(t.Context(), []application.CompetitiveSettlementRequest{{UIN: 1, Settlement: application.CompetitiveSettlement{Result: game.GameResultWin, Points: 99990, ExperienceAward: &award, PetRound: application.PetRoundSettlement{GameID: 70}}}})
	if err != nil {
		t.Fatal(err)
	}
	profile = seeded[1].Profile
	profile.PlayerID = 1
	session := &connectionSession{UIN: 1, Profile: profile, RoomID: 1, CurrentGameID: 71}
	session.liveUIN.Store(1)
	session.liveRoomID.Store(1)
	session.livePlayerID.Store(1)
	battle, err := match.NewCompetitiveBattle(71, 101, 1, []match.CompetitiveParticipant{{PlayerID: 1, UIN: 1, RoleID: 1, TeamID: 1}, {PlayerID: 2, UIN: 2, RoleID: 1, TeamID: 2}})
	if err != nil {
		t.Fatal(err)
	}
	battle.PetCodexSettlementTime(at)
	setCompetitiveElapsedForTest(t, battle, 60_000)
	server := &Server{config: Config{GMSettings: gm.NewSettingsStore("")}, playerStore: store, playerService: service, logWriter: io.Discard,
		competitiveBattles: map[uint32]*match.CompetitiveBattle{71: battle}, liveSessions: map[net.Conn]*connectionSession{nil: session}}
	battle.PinExperiencePolicy(at, server.buildWorkbookExperiencePolicy)
	original := game.GameOverData{GameMode: game.SettlementGameModeCompetitive, Results: []game.GameResultData{{PlayerID: 1, Result: game.GameResultWin, Point: 50, Fields: []game.GameResultField{{}, {}, {Score: 50}}}}}
	for i := 0; i < 2; i++ {
		shown := server.competitiveDisplay(original, battle, 1)
		if shown.Results[0].Point != 20 || shown.Results[0].TotalFieldScore() != 20 || original.Results[0].Point != 50 {
			t.Fatalf("preview %+v original %+v", shown, original)
		}
	}
	settlement, err := competitiveSettlementForPlayer(original, 1)
	if err != nil {
		t.Fatal(err)
	}
	server.applyCompetitiveEconomyRules(&settlement, battle)
	// This integration case exercises XP only; currency synchronization is a separate held scope.
	settlement.MoneyReward = 0
	prepared, err := server.prepareCompetitiveRoomSettlement(session, settlement, 0)
	if err != nil {
		t.Fatal(err)
	}
	batch := []preparedCompetitiveRoomSettlement{prepared}
	if err := server.persistCompetitiveRoomSettlements(batch); err != nil {
		t.Fatal(err)
	}
	if batch[0].profile.GameInfo.Point != 200000 || batch[0].progression.AppliedPoints != 20 {
		t.Fatalf("committed %+v", batch[0].progression)
	}
	if err := server.persistCompetitiveRoomSettlements(batch); err != nil {
		t.Fatal(err)
	}
	if batch[0].profile.GameInfo.Point != 200000 || batch[0].progression.AppliedPoints != 0 {
		t.Fatalf("replayed %+v", batch[0].progression)
	}
	featured := award
	featured.Bucket = persistence.CompetitiveExperienceBucketFeatured
	featured.Limit = 400000
	if allowed, err := store.PreviewCompetitiveExperienceAward(t.Context(), 1, 400000, featured); err != nil || allowed != 400000 {
		t.Fatalf("ordinary consumed featured %d %v", allowed, err)
	}
}

func TestWorkbookXPWholeOutcomeRatioIncludesPerformanceAndLeavesSceneAtFaceValue(t *testing.T) {
	server := &Server{logWriter: io.Discard}
	profile := game.DefaultPlayerProfile()
	profile.Identity = 0
	profile.Inventory = nil
	session := &connectionSession{UIN: 1, Profile: profile}
	for _, scene := range []uint32{0, 50} {
		for _, tc := range []struct {
			result    game.GameResultCode
			raw, want uint32
		}{
			{game.GameResultWin, 150, 300 + scene},
			{game.GameResultLoss, 125, 180 + scene},
			{game.GameResultDraw, 130, 210 + scene},
		} {
			// Same native performance=100 for all results; legacy participation
			// score is 50/25/30. XP uses winner-equivalent 150 throughout.
			settlement := competitiveSettlementCommit{CodexAt: workbookTestTime(8), Result: tc.result, Points: tc.raw, SceneExperience: scene, PointCap: 300,
				WorkbookExperience: &workbookExperiencePolicy{GlobalNumerator: 400, Humans: 3}}
			effects, _, err := server.competitiveSettlementRewardEffectsAtElapsed(session, settlement, 60000, false)
			if err != nil {
				t.Fatal(err)
			}
			if got := finishWorkbookExperience(effects, 0); got != tc.want {
				t.Fatalf("result %d scene %d got %d want %d", tc.result, scene, got, tc.want)
			}
			if settlement.Points != tc.raw {
				t.Fatal("XP changed original ranking/native score")
			}
		}
	}
	// Reward factors round once; the collected point remains one point.
	settlement := competitiveSettlementCommit{CodexAt: workbookTestTime(10), Result: game.GameResultDraw, Points: 130, SceneExperience: 1,
		WorkbookExperience: &workbookExperiencePolicy{GlobalNumerator: 300, Humans: 2}}
	effects, _, err := server.competitiveSettlementRewardEffectsAtElapsed(session, settlement, 60000, false)
	if err != nil {
		t.Fatal(err)
	}
	if got := finishWorkbookExperience(effects, 0); got != 158 {
		t.Fatalf("150*0.7*1.5*1+1 must floor once to 158, got %d", got)
	}
}

func TestWorkbookXPProductionStartFreezesPolicyBeforeDisplayAndDeparture(t *testing.T) {
	settings := gm.NewSettingsStore("")
	server := &Server{config: Config{GMSettings: settings}, logWriter: io.Discard}
	participants := []match.CompetitiveParticipant{{PlayerID: 1, UIN: 1, RoleID: 1, TeamID: 1}, {PlayerID: 2, UIN: 2, RoleID: 1, TeamID: 2}, {PlayerID: 3, UIN: 3, RoleID: 1, TeamID: 2}}
	// This is the production seam used by prepareCompetitiveRoomMatchStart,
	// not a manually stamped settlement. No reward projection has run yet.
	if err := server.replaceCompetitiveBattle(101, 101, 1, participants, match.CompetitiveRuleConfig{}); err != nil {
		t.Fatal(err)
	}
	battle, err := server.competitiveBattle(101)
	if err != nil {
		t.Fatal(err)
	}
	first, ok := battle.ExperiencePolicy()
	setCompetitiveElapsedForTest(t, battle, 60_000)
	if !ok || first.ExtraHundredths != 0 || first.PointCap != 300 || first.InitialHumans != 3 {
		t.Fatalf("not frozen at start %+v %t", first, ok)
	}
	updated := settings.Snapshot()
	extra := 9.0
	updated.CompetitiveExperienceExtra = &extra
	updated.CompetitiveOrdinaryPointCap = 1
	if err := settings.Update(updated); err != nil {
		t.Fatal(err)
	}
	profile := game.DefaultPlayerProfile()
	profile.Identity = 0
	profile.Inventory = nil
	profile.PlayerID = 1
	session := &connectionSession{UIN: 1, Profile: profile, RoomID: 1, CurrentGameID: 101}
	session.liveUIN.Store(1)
	session.liveRoomID.Store(1)
	session.livePlayerID.Store(1)
	server.liveSessions = map[net.Conn]*connectionSession{nil: session}
	data := game.GameOverData{GameMode: game.SettlementGameModeCompetitive, Results: []game.GameResultData{{PlayerID: 1, Result: game.GameResultWin, Point: 150, Fields: []game.GameResultField{{}, {}, {Score: 150}}}}}
	shown := server.competitiveDisplay(data, battle, 1)
	expected := uint32(uint64(150) * uint64(first.GlobalNumerator) / 200)
	if shown.Results[0].Point != expected*2 {
		t.Fatalf("display reread live GM: got %d want %d", shown.Results[0].Point, expected*2)
	}
	final, err := competitiveSettlementForPlayer(data, 1)
	if err != nil {
		t.Fatal(err)
	}
	server.applyCompetitiveEconomyRules(&final, battle)
	final.MoneyReward = 0
	prepared, err := server.prepareCompetitiveRoomSettlement(session, final, 0)
	if err != nil {
		t.Fatal(err)
	}
	if prepared.pointEffects.FinalPoints != expected || final.PointCap != first.PointCap || final.WorkbookExperience.Award.Limit != first.DailyLimit || final.WorkbookExperience.ExtraHundredths != 0 {
		t.Fatalf("rebuilt final lost snapshot %+v", prepared)
	}
	// An actual departure constructs yet another settlement from the battle.
	transition := server.handleCompetitiveDeparture(session, "workbook-xp-test")
	if transition.DepartingSettlement == nil || transition.DepartingSettlement.WorkbookExperience == nil {
		t.Fatal("departure has no start policy")
	}
	departure := transition.DepartingSettlement.WorkbookExperience
	if departure.Award.At != first.At || departure.Award.Limit != first.DailyLimit || departure.ExtraHundredths != 0 || departure.Humans != 3 {
		t.Fatalf("departure drifted %+v", departure)
	}
	// A subsequent game is allowed to observe the new GM settings.
	if err := server.replaceCompetitiveBattle(102, 101, 1, participants, match.CompetitiveRuleConfig{}); err != nil {
		t.Fatal(err)
	}
	next, _ := server.competitiveBattle(102)
	nextPolicy, ok := next.ExperiencePolicy()
	if !ok || nextPolicy.ExtraHundredths != 900 || nextPolicy.PointCap != 1 {
		t.Fatalf("new game did not use new GM %+v", nextPolicy)
	}
}

func TestWorkbookXPStartDateIndependentOfCodexAndMidnightRebuild(t *testing.T) {
	server := &Server{config: Config{GMSettings: gm.NewSettingsStore("")}, logWriter: io.Discard}
	battle, err := match.NewCompetitiveBattle(201, 101, 1, []match.CompetitiveParticipant{{PlayerID: 1, UIN: 1, RoleID: 1, TeamID: 1}, {PlayerID: 2, UIN: 2, RoleID: 1, TeamID: 2}})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 10, 9, 15, 59, 59, 0, time.UTC)
	afterMidnight := start.Add(2 * time.Second)
	pinned := battle.PinExperiencePolicy(start, server.buildWorkbookExperiencePolicy)
	// The original codex date is first requested at settlement, after midnight.
	if got := battle.PetCodexSettlementTime(afterMidnight); got != afterMidnight {
		t.Fatalf("XP start altered codex time %v", got)
	}
	updated := server.config.GMSettings.Snapshot()
	extra := 4.0
	updated.CompetitiveExperienceExtra = &extra
	if err := server.config.GMSettings.Update(updated); err != nil {
		t.Fatal(err)
	}
	for _, result := range []game.GameResultCode{game.GameResultWin, game.GameResultLoss, game.GameResultDraw} {
		fresh := competitiveSettlementCommit{CodexAt: afterMidnight, Result: result, Points: competitiveOutcomeBasePoints(result)}
		server.applyCompetitiveEconomyRules(&fresh, battle)
		if fresh.WorkbookExperience.Award.At != start || fresh.WorkbookExperience.BeijingDay != "2026-10-09" || fresh.WorkbookExperience.GlobalNumerator != 400 || fresh.WorkbookExperience.Award.Limit != 200000 || fresh.CodexAt != afterMidnight {
			t.Fatalf("cross-midnight rebuild %+v", fresh)
		}
	}
	if got := battle.PinExperiencePolicy(afterMidnight, server.buildWorkbookExperiencePolicy); !reflect.DeepEqual(got, pinned) {
		t.Fatalf("re-pin changed policy %+v", got)
	}
}

func TestWorkbookXPMissingStartPolicyFailsInsteadOfLateGMRead(t *testing.T) {
	server := &Server{logWriter: io.Discard}
	battle, err := match.NewCompetitiveBattle(301, 101, 1, []match.CompetitiveParticipant{{PlayerID: 1, UIN: 1, RoleID: 1, TeamID: 1}, {PlayerID: 2, UIN: 2, RoleID: 1, TeamID: 2}})
	if err != nil {
		t.Fatal(err)
	}
	settlement := competitiveSettlementCommit{Result: game.GameResultWin, Points: 50}
	server.applyCompetitiveEconomyRules(&settlement, battle)
	if !settlement.WorkbookExperienceUnavailable || settlement.WorkbookExperience != nil {
		t.Fatalf("invented late policy %+v", settlement)
	}
	if _, _, err := server.competitiveSettlementRewardEffectsAtElapsed(&connectionSession{Profile: game.DefaultPlayerProfile()}, settlement, 60000, false); err == nil {
		t.Fatal("missing start policy silently awarded")
	}
}

func TestWorkbookXPConcurrentRebuiltPoliciesKeepStartSnapshot(t *testing.T) {
	settings := gm.NewSettingsStore("")
	server := &Server{config: Config{GMSettings: settings}, logWriter: io.Discard}
	if err := server.replaceCompetitiveBattle(401, 101, 1, []match.CompetitiveParticipant{{PlayerID: 1, UIN: 1, RoleID: 1, TeamID: 1}, {PlayerID: 2, UIN: 2, RoleID: 1, TeamID: 2}}, match.CompetitiveRuleConfig{}); err != nil {
		t.Fatal(err)
	}
	battle, _ := server.competitiveBattle(401)
	initial, _ := battle.ExperiencePolicy()
	var group sync.WaitGroup
	for i := 0; i < 16; i++ {
		group.Add(1)
		go func(i int) {
			defer group.Done()
			for j := 0; j < 20; j++ {
				next := settings.Snapshot()
				extra := float64(i)
				next.CompetitiveExperienceExtra = &extra
				next.CompetitiveOrdinaryPointCap = uint32(i + 1)
				if err := settings.Update(next); err != nil {
					t.Error(err)
					return
				}
				fresh := competitiveSettlementCommit{Result: game.GameResultWin, Points: 50}
				server.stampWorkbookExperience(&fresh, battle)
				if fresh.WorkbookExperience == nil || fresh.WorkbookExperience.ExtraHundredths != initial.ExtraHundredths || fresh.WorkbookExperience.Award.Limit != initial.DailyLimit || fresh.PointCap != initial.PointCap {
					t.Errorf("policy changed %+v", fresh)
					return
				}
			}
		}(i)
	}
	group.Wait()
	copy, _ := battle.ExperiencePolicy()
	copy.ExtraHundredths = 999
	if copy.Money != nil {
		copy.Money.Win ^= 1
	}
	still, _ := battle.ExperiencePolicy()
	if !reflect.DeepEqual(still, initial) {
		t.Fatal("caller mutated stored snapshot")
	}
}

// Fix the selected native mode in this source-only fixture; daily mode
// selection has separate coverage above. Everything after the start snapshot
// uses the production stamp and reward-effects entry points, without a client.
func workbookPersonalBonusSettlement(t *testing.T, server *Server, gameID uint32, featured bool) (*match.CompetitiveBattle, competitiveSettlementCommit) {
	t.Helper()
	at := workbookTestTime(8) // Thursday, Beijing: no weekend multiplier.
	participants := []match.CompetitiveParticipant{
		{PlayerID: 1, UIN: 1000001, RoleID: 7, TeamID: 1, Source: match.CompetitiveParticipantHuman},
		{PlayerID: 2, UIN: 1000002, RoleID: 7, TeamID: 2, Source: match.CompetitiveParticipantHuman},
		{PlayerID: 3, UIN: 1000003, RoleID: 7, TeamID: 2, Source: match.CompetitiveParticipantHuman},
	}
	battle, err := match.NewCompetitiveBattle(gameID, 101, 1, participants)
	if err != nil {
		t.Fatal(err)
	}
	battle.PinExperiencePolicy(at, func(start time.Time, mapID uint32, initial []match.CompetitiveParticipant) match.CompetitiveExperiencePolicySnapshot {
		snapshot := server.buildWorkbookExperiencePolicy(start, mapID, initial)
		snapshot.ModeID, snapshot.FeaturedModeID = 1, 2
		snapshot.Featured = featured
		snapshot.Uncapped = false
		if featured {
			snapshot.FeaturedModeID = snapshot.ModeID
		}
		snapshot.GlobalNumerator = workbookGlobalNumerator(start, featured, snapshot.ExtraHundredths)
		snapshot.DailyLimit = 200000
		if featured {
			snapshot.DailyLimit, snapshot.PointCap = 400000, 0
		}
		return snapshot
	})
	settlement := competitiveSettlementCommit{CodexAt: at, Result: game.GameResultWin, Points: 51, SceneExperience: 1}
	server.stampWorkbookExperience(&settlement, battle)
	if settlement.WorkbookExperience == nil || settlement.WorkbookExperience.Humans != 3 || workbookShortRound(*settlement.WorkbookExperience, 60000) {
		t.Fatalf("personal-bonus fixture needs a frozen, three-human normal round: %+v", settlement)
	}
	return battle, settlement
}

func workbookAssertPersonalBonusLimit(t *testing.T, battle *match.CompetitiveBattle, settlement competitiveSettlementCommit, effects competitivePointEffects, featured bool) {
	t.Helper()
	wantLimit, wantBucket := uint32(200000), persistence.CompetitiveExperienceBucketOrdinary
	if featured {
		wantLimit, wantBucket = 400000, persistence.CompetitiveExperienceBucketFeatured
	}
	snapshot, exists := battle.ExperiencePolicy()
	if !exists || effects.WorkbookReward == nil || settlement.WorkbookExperience == nil {
		t.Fatal("personal bonus bypassed the frozen workbook XP path")
	}
	policy := effects.WorkbookReward.policy
	if snapshot.DailyLimit != wantLimit || settlement.WorkbookExperience.Award.Limit != wantLimit || policy.Award.Limit != wantLimit || policy.Award.Bucket != wantBucket {
		t.Fatalf("personal bonus expanded or changed %s quota: snapshot=%+v reward=%+v", wantBucket, snapshot, policy)
	}
	if policy != *settlement.WorkbookExperience || policy.Award.At != workbookTestTime(8) || policy.Humans != 3 {
		t.Fatalf("reward lost the frozen start policy: %+v", policy)
	}
}

func TestWorkbookXPCupidLightAndShineReachExactRewardsWithoutExpandingBuckets(t *testing.T) {
	for _, featured := range []bool{false, true} {
		for _, doubled := range []bool{false, true} {
			t.Run(fmt.Sprintf("featured_%t_shine_%t", featured, doubled), func(t *testing.T) {
				store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { store.Close() })
				const uin uint32 = 1000001
				profile := game.DefaultPlayerProfile()
				profile.Identity, profile.Inventory, profile.GameInfo.PetID = 0, nil, 0
				if err := store.Save(t.Context(), uin, profile); err != nil {
					t.Fatal(err)
				}
				pet, err := store.GrantPet(t.Context(), uin, 25023, "丘比特")
				if err != nil {
					t.Fatal(err)
				}
				server := &Server{
					config:      Config{GMSettings: gm.NewSettingsStore(""), DailyPointRules: DailyPointRules{MinimumRoundSeconds: 30, ShortRoundPoints: 2}},
					playerStore: store, logWriter: io.Discard,
					// Old card text must not override the corrected species plan.
					itemEffectCatalog: itemeffect.NewCatalog(itemeffect.Discover([]itemcatalog.Entry{
						{ID: 28034, Name: "丘比特", Kind: "pet-card", Description: "具有天赋：亲密闪耀7%、积分闪耀7%、亲密闪耀7%。"},
					})),
					petCardItemByType: map[uint32]uint16{25023: 28034},
				}
				players, err := server.players()
				if err != nil {
					t.Fatal(err)
				}
				if _, err := players.SetPetActive(t.Context(), uin, pet.PetID, true); err != nil {
					t.Fatal(err)
				}
				profile, err = players.Load(t.Context(), uin)
				if err != nil {
					t.Fatal(err)
				}
				profile.PlayerID = 1
				session := &connectionSession{UIN: uin, Profile: profile, SelectedRoleID: 7}
				for session.CurrentGameID = 1; session.CurrentGameID <= 10000; session.CurrentGameID++ {
					if petRewardChanceRoll(session.CurrentGameID, uin, pet.PetID, 51, 7, "积分", 0) == doubled {
						break
					}
				}
				if session.CurrentGameID > 10000 {
					t.Fatal("no representative Cupid shine outcome")
				}
				battle, settlement := workbookPersonalBonusSettlement(t, server, session.CurrentGameID, featured)
				effects, _, err := server.competitiveSettlementRewardEffectsAtElapsed(session, settlement, 60000, false)
				if err != nil {
					t.Fatal(err)
				}
				// floor(51 * 1.07 * (shine?2:1) * global + scene1).
				want := uint32(110)
				if doubled {
					want = 219
				}
				// Daily2 equals ordinary Thursday2 here; their quota buckets remain distinct.
				if effects.PetPercent != 7 || effects.PetDoubleChance != 7 || effects.PetDoubleApplied != doubled || effects.EquipmentPercent != 0 || effects.CodexBasisPoints != 0 || effects.FinalPoints != want {
					t.Fatalf("Cupid did not reach exact workbook reward: %+v, want %d", effects, want)
				}
				workbookAssertPersonalBonusLimit(t, battle, settlement, effects, featured)
			})
		}
	}
}

func TestWorkbookXPAll32BubblesLoseBonusesWithoutExpandingBuckets(t *testing.T) {
	// Read the reviewed, versioned plan instead of requiring a retail client.
	// Installed-client agreement and courage are covered by main's bubble tests.
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "scripts", "bubble-dual-bonus-plan.json"))
	if err != nil {
		t.Fatal(err)
	}
	var plan struct {
		Items []struct {
			ID          uint16 `json:"item_id"`
			Name        string `json:"name"`
			Description string `json:"description"`
			Percent     uint32 `json:"percent"`
		} `json:"items"`
	}
	if err := json.Unmarshal(data, &plan); err != nil {
		t.Fatal(err)
	}
	entries := make([]itemcatalog.Entry, 0, len(plan.Items))
	seen := make(map[uint16]bool)
	for _, row := range plan.Items {
		if row.ID == 0 || seen[row.ID] || row.Percent == 0 {
			t.Fatalf("invalid reviewed bubble row: %+v", row)
		}
		seen[row.ID] = true
		entries = append(entries, itemcatalog.Entry{ID: uint32(row.ID), Name: row.Name, RegistryCategory: "bomb", Description: row.Description})
	}
	if len(entries) != 32 {
		t.Fatalf("expected all 32 reviewed bubbles, got %d", len(entries))
	}
	server := &Server{
		config:            Config{GMSettings: gm.NewSettingsStore(""), DailyPointRules: DailyPointRules{MinimumRoundSeconds: 30, ShortRoundPoints: 2}},
		itemEffectCatalog: itemeffect.NewCatalog(itemeffect.Discover(entries)), logWriter: io.Discard,
	}
	for _, row := range plan.Items {
		for _, featured := range []bool{false, true} {
			t.Run(fmt.Sprintf("bubble_%d_featured_%t", row.ID, featured), func(t *testing.T) {
				profile := game.DefaultPlayerProfile()
				profile.Identity, profile.GameInfo.PetID, profile.PlayerID = 0, 0, 1
				item := game.NewPermanentItemInfo(row.ID, 1)
				item.ItemStatus, item.ItemRoleID = game.ItemStatusActive, 7
				profile.Inventory = []game.ItemInfo{item}
				session := &connectionSession{UIN: 1000001, Profile: profile, SelectedRoleID: 7, CurrentGameID: 500}
				battle, settlement := workbookPersonalBonusSettlement(t, server, session.CurrentGameID, featured)
				effects, _, err := server.competitiveSettlementRewardEffectsAtElapsed(session, settlement, 60000, false)
				if err != nil {
					t.Fatal(err)
				}
				global := uint64(2) // Daily2 and ordinary Thursday2; separate quotas remain checked.
				// Cosmetic bubbles retain the base reward and its quota.
				// Scene pickups retain their original value.
				want := uint32(51*global + 1)
				if effects.EquipmentPercent != 0 || effects.PetPercent != 0 || effects.FinalPoints != want {
					t.Fatalf("bubble %d did not reach exact workbook reward: %+v, want %d", row.ID, effects, want)
				}
				workbookAssertPersonalBonusLimit(t, battle, settlement, effects, featured)
				session.Profile.Inventory[0].ItemStatus = game.ItemStatusAvailable
				unworn, _, err := server.competitiveSettlementRewardEffectsAtElapsed(session, settlement, 60000, false)
				if err != nil || unworn.EquipmentPercent != 0 || unworn.FinalPoints != uint32(51*global+1) {
					t.Fatalf("unworn bubble %d retained workbook bonus: %+v, err=%v", row.ID, unworn, err)
				}
				workbookAssertPersonalBonusLimit(t, battle, settlement, unworn, featured)
			})
		}
	}
}
