package probe

import (
	"fmt"
	"testing"
	"time"

	"qqtang/internal/clientdata/sceneelement"
	"qqtang/internal/game/activities"
	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
)

func exitRewardFixture(t *testing.T, boss bool, humans uint32, frozen bool, featured ...bool) (*Server, *connectionSession, *match.CompetitiveBattle) {
	t.Helper()
	server, actor := qqt1ExperienceFixture(t)
	server.config.DailyPointRules.MinimumRoundSeconds = 30
	server.config.DailyPointRules.ShortRoundPoints = 2
	settings := server.config.GMSettings.Snapshot()
	// Saving the initial 2M XP also records a daily increase. Leave room for
	// the tested rewards; the separate capped test explicitly narrows it.
	settings.CompetitiveDailyExperienceBase = 3_000_000
	if len(featured) > 0 && featured[0] {
		settings.CompetitiveDailyMode = 1
	}
	if err := server.config.GMSettings.Update(settings); err != nil {
		t.Fatal(err)
	}
	actor.Profile.GameInfo.Point = 2_000_000
	actor.Profile.GameInfo.Money = 625
	actor.Profile.GameInfo, _ = game.ApplyCompetitiveExperience(actor.Profile.GameInfo, 0)
	if err := server.playerStore.Save(t.Context(), actor.UIN, actor.Profile); err != nil {
		t.Fatal(err)
	}
	prototype := qqt1ExperienceStart(t, server, actor, 9902701, humans, workbookTestTime(8), boss)
	rules := match.CompetitiveRuleConfig{
		InitialSceneItems: map[uint32]uint32{uint32(sceneelement.Experience20): 1, uint32(sceneelement.SugarCoin100): 1},
	}
	if boss {
		rules.ConclusionPolicy = match.CompetitiveConclusionClientRule
		rules.Objective = match.CompetitiveObjectiveBoss
		rules.TeamTopology = match.CompetitiveTeamsCooperative
		rules.BossID = prototype.BossID()
		rules.BossEntityIDs = []uint16{900}
		rules.BossSceneItems = map[uint16]map[uint32]uint32{900: {451: 1, 28047: 1}}
	}
	battle, err := match.NewCompetitiveBattleWithRuleConfig(actor.CurrentGameID, prototype.MapID(), 1, prototype.Participants(), rules)
	if err != nil {
		t.Fatal(err)
	}
	if frozen {
		policy, _ := prototype.ExperiencePolicy()
		// Keep the chosen reward coefficients, but record these diagnostic
		// transactions on the database's current ranking-history day.
		policy.At = time.Now()
		policy.BeijingDay = policy.At.In(workbookExperienceLocation).Format("2006-01-02")
		battle.PinExperiencePolicy(policy.At, func(time.Time, uint32, []match.CompetitiveParticipant) match.CompetitiveExperiencePolicySnapshot {
			return policy
		})
	}
	server.competitiveBattles[actor.CurrentGameID] = battle
	if err := server.ensureRoomSettlementGate(actor.CurrentGameID); err != nil {
		t.Fatal(err)
	}
	for i, item := range []uint32{uint32(sceneelement.Experience20), uint32(sceneelement.SugarCoin100)} {
		if ok, err := battle.RecordNativeSceneReward(1, uint32(10+i), item, 40, 40); err != nil || !ok {
			t.Fatalf("scene pickup %d: %v/%v", item, ok, err)
		}
	}
	if boss {
		for i, item := range []uint32{451, 28047} {
			if ok, err := battle.RecordBossPermanentItemPickup(1, uint32(20+i), item, 40, 40); err != nil || !ok {
				t.Fatalf("inventory pickup %d: %v/%v", item, ok, err)
			}
		}
	}
	return server, actor, battle
}

func exitInventoryQuantity(profile game.PlayerProfile, id uint32) uint32 {
	var quantity uint32
	for _, item := range profile.Inventory {
		if uint32(item.ItemID) == id {
			quantity += uint32(item.NumOfItem)
		}
	}
	return quantity
}

func TestActiveDepartureForfeitsEconomyButKeepsLoot(t *testing.T) {
	for _, boss := range []bool{false, true} {
		for _, humans := range []uint32{1, 2} {
			if !boss && humans == 1 {
				continue
			} // Ordinary competitive requires at least two players.
			for _, elapsed := range []uint32{0, 20_000, 30_000, 60_000, 120_000} {
				t.Run(fmt.Sprintf("boss=%v/humans=%d/elapsed=%d", boss, humans, elapsed), func(t *testing.T) {
					server, actor, battle := exitRewardFixture(t, boss, humans, true)
					transition := server.handleCompetitiveDeparture(actor, "exit-policy")
					if transition.DepartingSettlement == nil || !transition.DepartingSettlement.ForfeitRewards {
						t.Fatalf("exit not classified: %+v", transition)
					}
					settlement := *transition.DepartingSettlement
					actor.departureRewardContext = &departureRewardContext{competitive: battle, elapsedMS: elapsed}
					before := actor.Profile.GameInfo
					if err := server.commitCompetitiveSettlement(actor, settlement, "exit-policy"); err != nil {
						t.Fatal(err)
					}
					if err := server.commitCompetitiveSettlement(actor, settlement, "exit-policy-replay"); err != nil {
						t.Fatal(err)
					}
					stored, err := server.playerStore.Load(t.Context(), actor.UIN)
					if err != nil {
						t.Fatal(err)
					}
					if stored.GameInfo.Point != before.Point || stored.GameInfo.Money != before.Money {
						t.Fatalf("exit rewarded XP/money: before=%d/%d after=%d/%d", before.Point, before.Money, stored.GameInfo.Point, stored.GameInfo.Money)
					}
					if boss && (exitInventoryQuantity(stored, 451) != 1 || exitInventoryQuantity(stored, 28047) != 1) {
						t.Fatalf("lost or duplicated equipment/card: %+v", stored.Inventory)
					}
					if server.competitiveBaseRankingPoints(actor, settlement) != 0 || workbookExperienceAward(settlement) != nil {
						t.Fatal("forfeited reward still has ranking or daily award")
					}
					if got, err := server.playerStore.DailyPointsEarned(t.Context(), actor.UIN, time.Now().In(workbookExperienceLocation).Format("2006-01-02")); err != nil || got != 0 {
						t.Fatalf("exit consumed daily allowance %d/%v", got, err)
					}
					// A missing start policy cannot suppress inventory preservation or allow
					// the zero/unknown-clock branch to restore money or experience.
					settlement.WorkbookExperienceUnavailable = true
					effects, money, err := server.competitiveSettlementRewardEffectsAtElapsed(actor, settlement, 0, true)
					if err != nil || effects.FinalPoints != 0 || effects.ScenePoints != 0 || money.FinalValue != 0 {
						t.Fatalf("missing-policy forfeit: %+v/%+v/%v", effects, money, err)
					}
				})
			}
		}
	}
}

func TestBossVictoryMinimumTimeAndCountdownDeparture(t *testing.T) {
	for _, frozen := range []bool{false, true} {
		for _, humans := range []uint32{1, 2} {
			for _, leave := range []bool{false, true} {
				t.Run(fmt.Sprintf("frozen=%v/humans=%d/leave=%v", frozen, humans, leave), func(t *testing.T) {
					server, actor, battle := exitRewardFixture(t, true, humans, frozen)
					resolution, err := battle.RecordBossDeath(900)
					if err != nil || !resolution.NewlyConcluded {
						t.Fatalf("Boss clear: %+v/%v", resolution, err)
					}
					data := competitiveGameOverData(battle.ElapsedMilliseconds(), resolution)
					settlement, err := competitiveSettlementForPlayer(data, 1)
					if err != nil {
						t.Fatal(err)
					}
					settlement.SceneExperience, settlement.MoneyReward = 20, 100
					settlement.CollectedItems = battle.CollectedBossItemsForSettlement()[1]
					server.applyCompetitiveEconomyRules(&settlement, battle)
					if leave {
						transition := server.handleCompetitiveDeparture(actor, "countdown-exit")
						if transition.DepartingSettlement == nil {
							t.Fatal("no countdown settlement")
						}
						settlement = *transition.DepartingSettlement
					}
					if !settlement.BossVictory || settlement.ForfeitRewards || settlement.Result != game.GameResultWin {
						t.Fatalf("victory misclassified: %+v", settlement)
					}
					actor.departureRewardContext = &departureRewardContext{competitive: battle, elapsedMS: 120_000}
					long, err := server.prepareCompetitiveRoomSettlement(actor, settlement, 0)
					if err != nil {
						t.Fatal(err)
					}
					for _, elapsed := range []uint32{1, 20_000, 30_000} {
						actor.departureRewardContext.elapsedMS = elapsed
						short, err := server.prepareCompetitiveRoomSettlement(actor, settlement, 0)
						if err != nil {
							t.Fatal(err)
						}
						if elapsed < 30_000 {
							if short.pointEffects.FinalPoints != 0 || short.rankingBasePoints != 0 || short.pointEffects.ScenePoints != 0 || short.settlement.MoneyReward != long.settlement.MoneyReward {
								t.Fatalf("short Boss XP or money drift: %+v", short)
							}
							continue
						}
						if short.pointEffects.FinalPoints != long.pointEffects.FinalPoints || short.settlement.MoneyReward != long.settlement.MoneyReward || short.rankingBasePoints != long.rankingBasePoints || short.pointEffects.ScenePoints != 20 {
							t.Fatalf("fast win reduced at %d: short=%+v long=%+v", elapsed, short.pointEffects, long.pointEffects)
						}
					}
					setCompetitiveElapsedForTest(t, battle, 30_000)
					display := server.competitiveDisplay(data, battle, actor.RoomID)
					if display.Results[0].Point != long.pointEffects.FinalPoints {
						t.Fatalf("display %d, expected %d", display.Results[0].Point, long.pointEffects.FinalPoints)
					}
					before := actor.Profile.GameInfo
					if leave {
						for range 2 {
							if err := server.commitCompetitiveSettlement(actor, settlement, "countdown-exit"); err != nil {
								t.Fatal(err)
							}
						}
					} else {
						short, err := server.prepareCompetitiveRoomSettlement(actor, settlement, 0)
						if err != nil {
							t.Fatal(err)
						}
						for range 2 {
							if err := server.persistCompetitiveRoomSettlements([]preparedCompetitiveRoomSettlement{short}); err != nil {
								t.Fatal(err)
							}
						}
					}
					stored, err := server.playerStore.Load(t.Context(), actor.UIN)
					if err != nil {
						t.Fatal(err)
					}
					if stored.GameInfo.Point-before.Point != long.pointEffects.FinalPoints || stored.GameInfo.Money-before.Money != long.settlement.MoneyReward {
						t.Fatalf("durable reward mismatch: XP=%d money=%d, expected %d/%d", stored.GameInfo.Point-before.Point, stored.GameInfo.Money-before.Money, long.pointEffects.FinalPoints, long.settlement.MoneyReward)
					}
					if exitInventoryQuantity(stored, 451) != 1 || exitInventoryQuantity(stored, 28047) != 1 {
						t.Fatalf("victory loot lost/duplicated: %+v", stored.Inventory)
					}
					if frozen && long.pointEffects.BossExperienceAward.BossBaseLimit != 0 {
						day := settlement.BossExperience.Snapshot.BeijingDay
						used, err := server.playerStore.DailyPointsEarned(t.Context(), actor.UIN, day)
						if err != nil || used != long.pointEffects.BaseAllowance {
							t.Fatalf("Boss daily base used=%d, want %d: %v", used, long.pointEffects.BaseAllowance, err)
						}
					}
					rankings, err := server.playerStore.PlayerRankings(t.Context(), time.Now().Add(time.Second), 100)
					if err != nil {
						t.Fatal(err)
					}
					var ranked int64
					for _, hour := range rankings.Hourly {
						for _, row := range hour.Points {
							if row.UIN == actor.UIN {
								ranked += row.Change
							}
						}
					}
					if ranked-int64(before.Point) != int64(long.rankingBasePoints) {
						t.Fatalf("durable ranking increase=%d, want %d", ranked-int64(before.Point), long.rankingBasePoints)
					}
				})
			}
		}
	}
}

func TestActiveDeparturePreservesImmediateActivityPickups(t *testing.T) {
	for _, tc := range []struct {
		boss, source string
		item         uint16
	}{
		{"", activities.SourceCompetitive, activities.CandyID},
		{"sailor", activities.SourceBoss5, activities.CandyID},
		{"ghost_griffin", activities.SourceBossHigh, activities.GiftBoxID},
	} {
		t.Run(tc.source, func(t *testing.T) {
			f := newActivityProbeFixture(t, tc.boss)
			items := f.drop(t, tc.source)
			if len(items) == 0 {
				t.Fatal("no activity drop")
			}
			if err := f.pickup(t, f.owner, items[0], "exit-activity"); err != nil {
				t.Fatal(err)
			}
			before := f.state(t, f.owner)
			if before.Inventory[tc.item] != 1 || before.DailyCounts["drop:"+tc.source] != 1 {
				t.Fatalf("pickup not committed: %+v", before)
			}
			transition := f.server.handleCompetitiveDeparture(f.owner, "activity-exit")
			if transition.DepartingSettlement == nil || !transition.DepartingSettlement.ForfeitRewards {
				t.Fatal("active exit unclassified")
			}
			if err := f.server.commitCompetitiveSettlement(f.owner, *transition.DepartingSettlement, "activity-exit"); err != nil {
				t.Fatal(err)
			}
			after := f.state(t, f.owner)
			if after.Inventory[tc.item] != before.Inventory[tc.item] || after.DailyCounts["drop:"+tc.source] != before.DailyCounts["drop:"+tc.source] {
				t.Fatalf("exit changed immediate pickup: before=%+v after=%+v", before, after)
			}
		})
	}
}

func TestQuickFeaturedBossVictoryZeroXPKeepsMoneyAndQuota(t *testing.T) {
	for _, leave := range []bool{false, true} {
		t.Run(fmt.Sprint(leave), func(t *testing.T) {
			server, actor, battle := exitRewardFixture(t, true, 2, true, true)
			policy, _ := battle.ExperiencePolicy()
			if !policy.Featured {
				t.Fatal("fixture did not select today's Boss mode")
			}
			resolution, err := battle.RecordBossDeath(900)
			if err != nil || !resolution.NewlyConcluded {
				t.Fatalf("clear: %+v/%v", resolution, err)
			}
			settlement, err := competitiveSettlementForPlayer(competitiveGameOverData(battle.ElapsedMilliseconds(), resolution), 1)
			if err != nil {
				t.Fatal(err)
			}
			settlement.SceneExperience, settlement.MoneyReward = 20, 100
			server.applyCompetitiveEconomyRules(&settlement, battle)
			if leave {
				settlement = *server.handleCompetitiveDeparture(actor, "featured-countdown").DepartingSettlement
			}
			for _, elapsed := range []uint32{1, 20_000, 30_000, 120_000} {
				if got := server.dailyVictoryMoney(actor, settlement, elapsed); got != 200 {
					t.Fatalf("featured victory %d ms bonus=%d, want 200", elapsed, got)
				}
			}
			// A fast victory must leave this one remaining XP point untouched.
			settlement.BossExperience.Award.Limit = 1
			actor.departureRewardContext = &departureRewardContext{competitive: battle, elapsedMS: 20_000}
			before := actor.Profile.GameInfo
			if err := server.commitCompetitiveSettlement(actor, settlement, "featured-quick-win"); err != nil {
				t.Fatal(err)
			}
			stored, err := server.playerStore.Load(t.Context(), actor.UIN)
			if err != nil {
				t.Fatal(err)
			}
			if stored.GameInfo.Point-before.Point != 0 || stored.GameInfo.Money-before.Money != 300 {
				t.Fatalf("featured capped award=%d/%d, want 0/300", stored.GameInfo.Point-before.Point, stored.GameInfo.Money-before.Money)
			}
			remaining, err := server.playerStore.PreviewCompetitiveExperienceAward(t.Context(), actor.UIN, 1, settlement.BossExperience.Award)
			if err != nil || remaining != 1 {
				t.Fatal("fast Boss win consumed its last daily XP point", remaining, err)
			}
		})
	}
}
