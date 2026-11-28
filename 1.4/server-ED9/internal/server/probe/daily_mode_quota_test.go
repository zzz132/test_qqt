package probe

import (
	"testing"

	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestDailyModeDoubleQuotaPreviewCommitAndGMChanges(t *testing.T) {
	server, actor := qqt1ExperienceFixture(t)
	profile := actor.Profile
	profile.GameInfo.Point = 2_000_000
	profile.GameInfo.Money = 0
	profile.GameInfo, _ = game.ApplyCompetitiveExperience(profile.GameInfo, 0)
	actor.replaceProfile(profile)
	if err := server.playerStore.Save(t.Context(), actor.UIN, profile); err != nil {
		t.Fatal(err)
	}
	settings := server.config.GMSettings.Snapshot()
	settings.CompetitiveDailyExperienceBase = 100
	if err := server.config.GMSettings.Update(settings); err != nil {
		t.Fatal(err)
	}
	qqt4ReserveCompetitiveDay(t, server, workbookTestTime(8), 8)
	var ordinaryMap, featuredMap uint32
	for _, id := range server.mapCatalog.CompetitiveIDs() {
		entry, _ := server.mapCatalog.CompetitiveMap(id)
		if entry.NativeRule == 1 && ordinaryMap == 0 {
			ordinaryMap = id
		}
		if entry.NativeRule == 8 && featuredMap == 0 {
			featuredMap = id
		}
	}
	if ordinaryMap == 0 || featuredMap == 0 {
		t.Fatal("verified ordinary and daily-mode maps are required")
	}
	participants := []match.CompetitiveParticipant{{PlayerID: 1, UIN: 1, RoleID: 1, TeamID: 1}, {PlayerID: 2, UIN: 2, RoleID: 1, TeamID: 2}, {PlayerID: 3, UIN: 3, RoleID: 1, TeamID: 2}}
	gameID := uint32(62000)
	play := func(featured bool, limit, want uint32) {
		t.Helper()
		gameID++
		mapID := ordinaryMap
		if featured {
			mapID = featuredMap
		}
		battle, err := match.NewCompetitiveBattle(gameID, mapID, 1, participants)
		if err != nil {
			t.Fatal(err)
		}
		// This arithmetic/SQLite fixture represents a completed full round.
		setCompetitiveElapsedForTest(t, battle, 60_000)
		policy := battle.PinExperiencePolicy(workbookTestTime(8), server.buildWorkbookExperiencePolicy)
		if policy.Featured != featured || policy.Uncapped || policy.DailyLimit != limit {
			t.Fatalf("GM budget was expanded by XP multipliers: %+v, want %d", policy, limit)
		}
		server.competitiveBattles[gameID] = battle
		actor.CurrentGameID = gameID
		data := game.GameOverData{GameMode: game.SettlementGameModeCompetitive, Results: []game.GameResultData{{PlayerID: 1, Result: game.GameResultWin, Point: 1_000_000,
			Fields: []game.GameResultField{{}, {}, {Score: 1_000_000}}}}}
		for range 2 {
			shown := server.competitiveDisplay(data, battle, actor.RoomID)
			if shown.Results[0].Point != want || shown.Results[0].TotalFieldScore() != want {
				t.Fatalf("preview=%+v want %d", shown, want)
			}
			encoded, err := shown.MarshalNetworkBinary()
			if err != nil {
				t.Fatal(err)
			}
			decoded, err := game.ParseGameOverData(encoded)
			if err != nil || decoded.Results[0].Point != want {
				t.Fatalf("wire quota: %+v %v", decoded, err)
			}
		}
		before := actor.Profile.GameInfo
		settlement, err := competitiveSettlementForPlayer(data, 1)
		if err != nil {
			t.Fatal(err)
		}
		server.applyCompetitiveEconomyRules(&settlement, battle)
		item, err := server.prepareCompetitiveRoomSettlement(actor, settlement, 0)
		if err != nil {
			t.Fatal(err)
		}
		batch := []preparedCompetitiveRoomSettlement{item}
		if err := server.persistCompetitiveRoomSettlements(batch); err != nil {
			t.Fatal(err)
		}
		wantMoney := uint32(50)
		if featured {
			wantMoney += 3 * 100
		} // Fixed daily win reward, independent of the XP budget.
		if batch[0].progression.AppliedPoints != want || batch[0].profile.GameInfo.Point != before.Point+want || batch[0].profile.GameInfo.Money != before.Money+wantMoney {
			t.Fatalf("quota commit swallowed XP or other rewards: %+v %+v", batch[0].profile.GameInfo, batch[0].progression)
		}
		actor.replaceProfile(batch[0].profile)
		if err := server.persistCompetitiveRoomSettlements(batch); err != nil || batch[0].progression.AppliedPoints != 0 {
			t.Fatalf("duplicate quota debit: %+v %v", batch[0].progression, err)
		}
	}
	play(false, 100, 100)
	play(true, 200, 200)
	play(false, 100, 0)
	play(true, 200, 0)
	settings = server.config.GMSettings.Snapshot()
	settings.CompetitiveDailyExperienceBase = 200
	extra := 5.0
	settings.CompetitiveExperienceExtra = &extra
	settings.ExperienceMultiplier = 3
	if err := server.config.GMSettings.Update(settings); err != nil {
		t.Fatal(err)
	}
	play(false, 200, 100)
	play(true, 400, 200)
	settings.CompetitiveDailyExperienceBase = 50
	if err := server.config.GMSettings.Update(settings); err != nil {
		t.Fatal(err)
	}
	play(false, 50, 0)
	play(true, 100, 0)
}

func TestDailyModeBossSharesFeaturedBudgetWithoutLegacyBaseDebit(t *testing.T) {
	server, actor := qqt1ExperienceFixture(t)
	profile := actor.Profile
	profile.GameInfo.Point = 2_000_000
	profile.GameInfo, _ = game.ApplyCompetitiveExperience(profile.GameInfo, 0)
	actor.replaceProfile(profile)
	if err := server.playerStore.Save(t.Context(), actor.UIN, profile); err != nil {
		t.Fatal(err)
	}
	settings := server.config.GMSettings.Snapshot()
	settings.CompetitiveDailyMode = 1
	settings.CompetitiveDailyExperienceBase = 100
	settings.CompetitiveBossSmallPointCap, settings.CompetitiveBossLargePointCap = 1000, 1000
	if err := server.config.GMSettings.Update(settings); err != nil {
		t.Fatal(err)
	}
	for i, boss := range []bool{false, true, false} {
		battle := qqt1ExperienceStart(t, server, actor, uint32(63000+i), 3, workbookTestTime(8), boss)
		points := uint32(25)
		if boss {
			points = 1000
		}
		settlement := competitiveSettlementCommit{CodexAt: workbookTestTime(8), Result: game.GameResultWin, Points: points}
		server.applyCompetitiveEconomyRules(&settlement, battle)
		award := workbookExperienceAward(settlement)
		if award == nil || award.Bucket != persistence.CompetitiveExperienceBucketFeatured || award.Uncapped || award.Limit != 200 || award.BossBaseLimit != 0 {
			t.Fatalf("daily-mode Boss escaped its shared quota: %+v", award)
		}
		item, err := server.prepareCompetitiveRoomSettlement(actor, settlement, 0)
		if err != nil {
			t.Fatal(err)
		}
		batch := []preparedCompetitiveRoomSettlement{item}
		if err := server.persistCompetitiveRoomSettlements(batch); err != nil {
			t.Fatal(err)
		}
		// No population XP: 25*(400/200)=50; Boss gets the remaining 150, then 0.
		want := []uint32{50, 150, 0}[i]
		if batch[0].progression.AppliedPoints != want {
			t.Fatalf("daily-mode ordinary/Boss did not share the 200 budget: %+v", batch[0].progression)
		}
		actor.replaceProfile(batch[0].profile)
	}
	if used, err := server.playerStore.DailyPointsEarned(t.Context(), 1, "2026-10-08"); err != nil || used != 0 {
		t.Fatalf("daily-mode Boss consumed ordinary Boss base allowance: %d %v", used, err)
	}
}
