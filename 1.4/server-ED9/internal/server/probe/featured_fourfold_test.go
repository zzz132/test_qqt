package probe

import (
	"fmt"
	"reflect"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
)

func TestFeaturedTwofoldReplacesCalendarBaseAndPreservesExplicitExtras(t *testing.T) {
	for _, tc := range []struct {
		day                int
		extra              int64
		ordinary, featured uint32
	}{{8, 0, 400, 400}, {9, 0, 400, 400}, {10, 0, 300, 400}, {11, 0, 300, 400}, {12, 0, 400, 400},
		{8, 125, 650, 650}, {10, 125, 550, 650}, {10, -90, 120, 220}} {
		t.Run(fmt.Sprintf("day%d_extra%d", tc.day, tc.extra), func(t *testing.T) {
			at := workbookTestTime(tc.day)
			if got := workbookGlobalNumerator(at, false, tc.extra); got != tc.ordinary {
				t.Fatalf("ordinary numerator%d want%d", got, tc.ordinary)
			}
			if got := workbookGlobalNumerator(at, true, tc.extra); got != tc.featured {
				t.Fatalf("featured numerator%d want%d (denominator200)", got, tc.featured)
			}
		})
	}
	profile := game.DefaultPlayerProfile()
	profile.Identity = 0
	profile.Inventory = nil
	for _, day := range []int{8, 9, 10, 11, 12} {
		if got := competitiveAccountExperience(profile, 100, true, 1, workbookTestTime(day)); got != 200 {
			t.Fatalf("Boss day%d got%d want200", day, got)
		}
	}
	profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(vipCardItemID, 1)}
	if got := competitiveAccountExperience(profile, 100, true, 1, workbookTestTime(10)); got != 300 {
		t.Fatalf("Boss fixed2 + VIP1 got%d", got)
	}
	// Boss's explicit GM base is already in value; keep that independent base
	// and the existing +1 raw-base VIP contribution, without calendar stacking.
	if got := competitiveAccountExperience(profile, 200, true, 2, workbookTestTime(10)); got != 500 {
		t.Fatalf("Boss GM2 x daily2 plus VIP1 got%d want500", got)
	}
	profile.Inventory = nil
	for _, tc := range []struct {
		day                     int
		ordinaryBoss, adventure uint32
	}{{8, 100, 100}, {9, 200, 100}, {10, 200, 200}, {11, 200, 200}, {12, 100, 100}} {
		if got := competitiveAccountExperience(profile, 100, false, 1, workbookTestTime(tc.day)); got != tc.ordinaryBoss {
			t.Fatalf("nonfeatured Boss day%d changed to%d", tc.day, got)
		}
		if got := (&Server{}).applyAdventureAccountRewardMultipliers(profile, 100, workbookTestTime(tc.day)); got != tc.adventure {
			t.Fatalf("adventure calendar day%d changed to%d", tc.day, got)
		}
	}
}

func featuredTwofoldProfile(t *testing.T, server *Server, actor *connectionSession) {
	t.Helper()
	profile := actor.Profile
	profile.GameInfo.Point, profile.GameInfo.Money = 2000000, 0
	profile.GameInfo, _ = game.ApplyCompetitiveExperience(profile.GameInfo, 0)
	actor.replaceProfile(profile)
	if err := server.playerStore.Save(t.Context(), actor.UIN, profile); err != nil {
		t.Fatal(err)
	}
}

func TestFeaturedTwofoldRealDisplaySQLiteAndCurrencyAcrossWeek(t *testing.T) {
	for _, day := range []int{8, 9, 10, 11, 12} {
		for _, boss := range []bool{false, true} {
			t.Run(fmt.Sprintf("day%d_boss%t", day, boss), func(t *testing.T) {
				server, actor := qqt1ExperienceFixture(t)
				featuredTwofoldProfile(t, server, actor)
				settings := server.config.GMSettings.Snapshot()
				settings.CompetitiveDailyMode = 1
				if err := server.config.GMSettings.Update(settings); err != nil {
					t.Fatal(err)
				}
				battle := qqt1ExperienceStart(t, server, actor, uint32(50000+day), 3, workbookTestTime(day), boss)
				policy, _ := battle.ExperiencePolicy()
				if !policy.Featured || policy.DailyLimit != 400000 || policy.GlobalNumerator != 400 {
					t.Fatalf("frozen featured policy%+v", policy)
				}
				data := game.GameOverData{GameMode: game.SettlementGameModeCompetitive, Results: []game.GameResultData{{PlayerID: actor.Profile.PlayerID, Result: game.GameResultWin, Point: 50, Fields: []game.GameResultField{{}, {}, {Score: 50}}}}}
				shown := server.competitiveDisplay(data, battle, actor.RoomID)
				wantXP := uint32(100)    // 50 x fixed2; no additional population XP.
				wantMoney := uint32(350) // Existing ordinary50 + daily three-human300.
				if boss {
					wantXP, wantMoney = 100, 300
				} // Boss retains its distinct population/base rules.
				if shown.Results[0].Point != wantXP || shown.Results[0].TotalFieldScore() != wantXP {
					t.Fatalf("display%+v wantXP%d", shown.Results[0], wantXP)
				}
				settlement, err := competitiveSettlementForPlayer(data, actor.Profile.PlayerID)
				if err != nil {
					t.Fatal(err)
				}
				server.applyCompetitiveEconomyRules(&settlement, battle)
				item, err := server.prepareCompetitiveRoomSettlement(actor, settlement, 0)
				if err != nil {
					t.Fatal(err)
				}
				if item.pointEffects.FinalPoints != wantXP || item.settlement.MoneyReward != wantMoney {
					t.Fatalf("preparedXP%d money%d want%d/%d", item.pointEffects.FinalPoints, item.settlement.MoneyReward, wantXP, wantMoney)
				}
				batch := []preparedCompetitiveRoomSettlement{item}
				for attempt := 0; attempt < 2; attempt++ {
					if err = server.persistCompetitiveRoomSettlements(batch); err != nil {
						t.Fatal(err)
					}
					stored, err := server.playerStore.Load(t.Context(), actor.UIN)
					if err != nil || stored.GameInfo.Point != 2000000+wantXP || stored.GameInfo.Money != wantMoney {
						t.Fatalf("attempt%d durable%+v %v", attempt, stored.GameInfo, err)
					}
				}
			})
		}
	}
}

func TestFeaturedTwofoldFreezeAcrossMidnightGMAndDailyLimit(t *testing.T) {
	server, actor := qqt1ExperienceFixture(t)
	featuredTwofoldProfile(t, server, actor)
	settings := server.config.GMSettings.Snapshot()
	extra := 1.25
	settings.CompetitiveExperienceExtra = &extra
	settings.CompetitiveDailyMode = 1
	settings.CompetitiveDailyExperienceBase = 10
	if err := server.config.GMSettings.Update(settings); err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 10, 9, 23, 59, 59, 0, workbookExperienceLocation)
	battle := qqt1ExperienceStart(t, server, actor, 51000, 3, start, false)
	frozen, _ := battle.ExperiencePolicy()
	if frozen.GlobalNumerator != 650 || frozen.DailyLimit != 20 {
		t.Fatalf("start%+v", frozen)
	}
	settings = server.config.GMSettings.Snapshot()
	nextExtra := 5.0
	settings.CompetitiveExperienceExtra = &nextExtra
	if err := server.config.GMSettings.Update(settings); err != nil {
		t.Fatal(err)
	}
	settlement := competitiveSettlementCommit{CodexAt: start.Add(2 * time.Second), Result: game.GameResultWin, Points: 50}
	server.applyCompetitiveEconomyRules(&settlement, battle)
	item, err := server.prepareCompetitiveRoomSettlement(actor, settlement, 0)
	if err != nil {
		t.Fatal(err)
	}
	if item.pointEffects.FinalPoints != 162 || item.settlement.WorkbookExperience.Award.At != start || item.settlement.WorkbookExperience.Award.Limit != 20 {
		t.Fatalf("running policy drift: XP%d policy%+v", item.pointEffects.FinalPoints, item.settlement.WorkbookExperience)
	}
	batch := []preparedCompetitiveRoomSettlement{item}
	if err = server.persistCompetitiveRoomSettlements(batch); err != nil {
		t.Fatal(err)
	}
	if batch[0].progression.AppliedPoints != 20 {
		t.Fatalf("daily limit was multiplied: %+v", batch[0].progression)
	}
	if err = server.persistCompetitiveRoomSettlements(batch); err != nil {
		t.Fatal(err)
	}
	if batch[0].progression.AppliedPoints != 0 {
		t.Fatal("retry spent the daily quota twice")
	}
	if after, _ := battle.ExperiencePolicy(); !reflect.DeepEqual(after, frozen) {
		t.Fatal("midnight/GM write mutated the running match")
	}
	next := qqt1ExperienceStart(t, server, actor, 51001, 3, start.Add(2*time.Second), false)
	if policy, _ := next.ExperiencePolicy(); policy.GlobalNumerator != 1400 || policy.At != start.Add(2*time.Second) || policy.DailyLimit != 20 {
		t.Fatalf("next match did not capture current explicit GM extra: %+v", policy)
	}
}

func TestFeaturedTwofoldRetainsShortRoundPunishmentAndSceneExemption(t *testing.T) {
	for _, boss := range []bool{false, true} {
		server, actor := qqt1ExperienceFixture(t)
		featuredTwofoldProfile(t, server, actor)
		server.config.DailyPointRules.MinimumRoundSeconds = 30
		server.config.DailyPointRules.ShortRoundPoints = 2
		settings := server.config.GMSettings.Snapshot()
		settings.CompetitiveDailyMode = 1
		if err := server.config.GMSettings.Update(settings); err != nil {
			t.Fatal(err)
		}
		battle := qqt1ExperienceStart(t, server, actor, 52000, 3, workbookTestTime(10), boss)
		settlement := competitiveSettlementCommit{Result: game.GameResultWin, Points: 50, SceneExperience: 999, CodexAt: workbookTestTime(10)}
		server.applyCompetitiveEconomyRules(&settlement, battle)
		short, _, err := server.competitiveSettlementRewardEffectsAtElapsed(actor, settlement, 29999, false)
		if err != nil {
			t.Fatal(err)
		}
		wantShort := uint32(0)
		if short.FinalPoints != wantShort || short.ScenePoints != 0 || server.dailyVictoryMoney(actor, settlement, 30000) != 0 {
			t.Fatalf("boss%t short policy%+v want%d", boss, short, wantShort)
		}
		full, _, err := server.competitiveSettlementRewardEffectsAtElapsed(actor, settlement, 30001, false)
		if err != nil {
			t.Fatal(err)
		}
		wantFull := uint32(1099) // Both keep scene999 outside base50 x featured2.
		if full.FinalPoints+full.ScenePoints != wantFull || server.dailyVictoryMoney(actor, settlement, 30001) != 300 {
			t.Fatalf("boss%t ordinary policyXP%d scene%d want%d", boss, full.FinalPoints, full.ScenePoints, wantFull)
		}
	}
}
