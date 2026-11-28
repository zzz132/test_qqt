package probe

import (
	"fmt"
	"io"
	"reflect"
	"testing"
	"time"
	"unsafe"

	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

// Arithmetic/display fixtures model an explicitly timed battle without a 30s
// sleep. Use only before publishing the fixture to concurrent handlers. Runtime
// clock freezing is tested in match/competitive_elapsed_boundary_test.go.
func setCompetitiveElapsedForTest(t *testing.T, b *match.CompetitiveBattle, elapsed uint32) {
	t.Helper()
	v := reflect.ValueOf(b).Elem()
	start, end := v.FieldByName("startedAt"), v.FieldByName("concludedAt")
	if !start.IsValid() || !end.IsValid() {
		t.Fatal("battle clock fields missing")
	}
	endTime := *(*time.Time)(unsafe.Pointer(end.UnsafeAddr()))
	if endTime.IsZero() {
		endTime = time.Now()
	}
	*(*time.Time)(unsafe.Pointer(start.UnsafeAddr())) = endTime.Add(-time.Duration(elapsed) * time.Millisecond)
}

func minimumTimeSettlement(kind string, featured bool, outcome game.GameResultCode) competitiveSettlementCommit {
	at := time.Now()
	s := competitiveSettlementCommit{Result: outcome, Points: 150, SceneExperience: 700, MoneyReward: 17, CodexAt: at, DailyMode: featured}
	award := persistence.CompetitiveExperienceAward{At: at, Bucket: persistence.CompetitiveExperienceBucketOrdinary, Limit: 400000}
	if featured {
		award.Bucket = persistence.CompetitiveExperienceBucketFeatured
	}
	switch kind {
	case "workbook":
		s.WorkbookExperience = &workbookExperiencePolicy{GlobalNumerator: 400, Humans: 3, MinimumRoundSeconds: 120, ShortRoundPoints: 999, Award: award}
	case "boss":
		if !featured {
			award.Bucket = persistence.CompetitiveExperienceBucketBoss
		}
		s.BossRound = true
		s.BossVictory = outcome == game.GameResultWin
		s.BossExperience = &bossExperiencePolicy{Award: award, Snapshot: match.CompetitiveExperiencePolicySnapshot{At: at, BeijingDay: moneyDay(at), InitialHumans: 3, Featured: featured, BossMultiplierHundredths: 100, MinimumRoundSeconds: 120, ShortRoundPoints: 999}}
	}
	return s
}

func moneyDay(at time.Time) string { return at.In(workbookExperienceLocation).Format("2006-01-02") }

// Exercise every production Boss policy plus the ordinary/today and legacy
// policy routes. Award amounts and money are checked independently.
func TestCompetitiveMinimumTimeAllModesOutcomesAndBoundary(t *testing.T) {
	server := &Server{config: Config{DailyPointRules: DailyPointRules{MinimumRoundSeconds: 120, ShortRoundPoints: 999}}, logWriter: io.Discard}
	profile := game.DefaultPlayerProfile()
	profile.Identity = uint32(game.IdentityNetAdmin | game.IdentityPurpleDiamond)
	profile.Inventory = nil
	session := &connectionSession{UIN: 1, Profile: profile}
	modes := []struct{ kind, name string }{{"legacy", "legacy"}, {"workbook", "ordinary"}}
	for _, boss := range mapdata.CompetitiveBossCatalog() {
		modes = append(modes, struct{ kind, name string }{"boss", boss.ID})
	}
	for _, mode := range modes {
		for _, featured := range []bool{false, true} {
			for _, outcome := range []game.GameResultCode{game.GameResultWin, game.GameResultLoss, game.GameResultDraw} {
				t.Run(fmt.Sprintf("%s/featured_%t/outcome_%d", mode.name, featured, outcome), func(t *testing.T) {
					settlement := minimumTimeSettlement(mode.kind, featured, outcome)
					if mode.kind == "boss" {
						players := []match.CompetitiveParticipant{{UIN: 1, PlayerID: 1, RoleID: 1, TeamID: 1}, {UIN: 2, PlayerID: 2, RoleID: 1, TeamID: 1}, {UIN: 3, PlayerID: 3, RoleID: 1, TeamID: 1}}
						b, err := match.NewCompetitiveBattleWithRuleConfig(1, 101, 1, players, match.CompetitiveRuleConfig{Objective: match.CompetitiveObjectiveBoss, ConclusionPolicy: match.CompetitiveConclusionClientRule, TeamTopology: match.CompetitiveTeamsCooperative, BossID: mode.name, BossEntityIDs: []uint16{30001}})
						if err != nil {
							t.Fatal(err)
						}
						b.PinExperiencePolicy(settlement.CodexAt, func(time.Time, uint32, []match.CompetitiveParticipant) match.CompetitiveExperiencePolicySnapshot {
							return match.CompetitiveExperiencePolicySnapshot{At: settlement.CodexAt, BeijingDay: moneyDay(settlement.CodexAt), InitialHumans: 3, Featured: featured, DailyLimit: 400000, BossDailyExperienceLimit: 400000, BossMultiplierHundredths: 100, BossSmallPointCap: 900, BossLargePointCap: 1800, MinimumRoundSeconds: 120, ShortRoundPoints: 999}
						})
						if _, err = b.RecordBossDeath(30001); err != nil {
							t.Fatal(err)
						}
						server.applyCompetitiveEconomyRules(&settlement, b)
						if settlement.BossExperience == nil || settlement.BossVictory != (outcome == game.GameResultWin) {
							t.Fatal("Boss production dispatch", mode.name, settlement)
						}
					}
					for _, elapsed := range []uint32{0, 1, 29999, 30000, 30001, 60000} {
						effects, money, err := server.competitiveSettlementRewardEffectsAtElapsed(session, settlement, elapsed, true)
						if err != nil {
							t.Fatal(err)
						}
						points := finishWorkbookExperience(effects, 100) + effects.ScenePoints
						if elapsed < 30000 {
							if points != 0 || effects.BaseAllowance != 0 || effects.DailyPointsCapped {
								t.Fatalf("%dms XP leaked: %+v", elapsed, effects)
							}
						} else if points == 0 {
							t.Fatalf("%dms normal award suppressed", elapsed)
						}
						if money.FinalValue != 17 {
							t.Fatalf("%dms currency changed: %+v", elapsed, money)
						}
						if got := server.competitiveSettlementSceneExperience(settlement, elapsed); (got == 0) != (elapsed < 30000) {
							t.Fatal("scene gate", elapsed, got)
						}
						// The Boss allowance rebuild path calls this function directly.
						if mode.kind == "boss" && elapsed < 30000 {
							direct, _, e := server.bossExperienceRewardEffects(session, settlement, elapsed)
							if e != nil || direct.FinalPoints+direct.ScenePoints != 0 || direct.BossExperienceAward.BossBasePoints != 0 {
								t.Fatal("Boss retry bypass", direct, e)
							}
						}
					}
				})
			}
		}
	}
}

func TestCompetitiveMinimumTimeDurableZeroQuotaReplayAndMoney(t *testing.T) {
	for _, kind := range []string{"legacy", "workbook", "boss"} {
		for _, featured := range []bool{false, true} {
			for _, elapsed := range []uint32{29999, 30000, 30001} {
				t.Run(fmt.Sprintf("%s/today_%t/%d", kind, featured, elapsed), func(t *testing.T) {
					f := newActivityProbeFixture(t, "")
					cleanupTestTCPSenders(t, f.server)
					actor := f.owner
					f.server.config.DailyPointRules = DailyPointRules{MinimumRoundSeconds: 120, ShortRoundPoints: 999, DailyCap: 400000, FullRatePoints: 99999999, AboveRatePercent: 100}
					actor.departureRewardContext = &departureRewardContext{competitive: f.round.battle, elapsedMS: elapsed}
					settlement := minimumTimeSettlement(kind, featured, game.GameResultWin)
					before := actor.Profile.GameInfo
					prepared, err := f.server.prepareCompetitiveRoomSettlement(actor, settlement, 100)
					if err != nil {
						t.Fatal(err)
					}
					if elapsed < 30000 && (prepared.pointEffects.FinalPoints != 0 || prepared.pointEffects.ScenePoints != 0 || prepared.rankingBasePoints != 0) {
						t.Fatal("prepared short XP")
					}
					for i := 0; i < 2; i++ {
						if err = f.server.persistCompetitiveRoomSettlements([]preparedCompetitiveRoomSettlement{prepared}); err != nil {
							t.Fatal(err)
						}
					}
					p, err := f.server.playerStore.Load(t.Context(), actor.UIN)
					if err != nil {
						t.Fatal(err)
					}
					if elapsed < 30000 {
						if p.GameInfo.Point != before.Point {
							t.Fatal("short round credited", p.GameInfo.Point, before.Point)
						}
					} else if p.GameInfo.Point <= before.Point {
						t.Fatal("eligible round not credited")
					}
					if p.GameInfo.Money-before.Money != 17 {
						t.Fatal("currency lost or replayed", p.GameInfo.Money-before.Money)
					}
					if elapsed < 30000 {
						base, err := f.server.playerStore.DailyPointsEarned(t.Context(), actor.UIN, time.Now().Format("2006-01-02"))
						if err != nil || base != 0 {
							t.Fatal("short round consumed base quota", base, err)
						}
						if award := workbookExperienceAward(prepared.settlement); award != nil {
							allowed, e := f.server.playerStore.PreviewCompetitiveExperienceAward(t.Context(), actor.UIN, award.Limit, *award)
							if e != nil || allowed != award.Limit {
								t.Fatal("short round consumed final quota", allowed, e)
							}
						}
					}
				})
			}
		}
	}
}

func TestCompetitiveMinimumTimeDisplayDoesNotRequireLiveMember(t *testing.T) {
	b, err := match.NewCompetitiveBattle(1, 101, 1, []match.CompetitiveParticipant{{UIN: 1, PlayerID: 1, RoleID: 1, TeamID: 1}, {UIN: 2, PlayerID: 2, RoleID: 1, TeamID: 2}})
	if err != nil {
		t.Fatal(err)
	}
	raw := game.GameOverData{GameMode: game.SettlementGameModeCompetitive, Results: []game.GameResultData{{PlayerID: 1, Result: game.GameResultWin, Point: 999, Fields: []game.GameResultField{{Count: 3, Score: 999}}}}}
	shown := (&Server{}).competitiveDisplay(raw, b, 0)
	if shown.Results[0].Point != 0 || shown.Results[0].TotalFieldScore() != 0 || shown.Results[0].Fields[0].Count != 3 {
		t.Fatal("short display leaked XP or lost statistics", shown)
	}
	if raw.Results[0].Point != 999 || raw.Results[0].TotalFieldScore() != 999 {
		t.Fatal("display mutated raw result")
	}
	template := testLocalRoutedPacketWithPayload(t, game.StartGameCommand, 3, 0xffff, 1, 1_000_001, nil)
	packet, err := game.BuildLocalGameOverPushForRecipient(template, 1, 77, shown)
	if err != nil {
		t.Fatal(err)
	}
	inspected, err := game.InspectLocalPacket(packet)
	if err != nil {
		t.Fatal(err)
	}
	notice, err := game.ParseNotifyGameEventPayload(inspected.Payload)
	if err != nil {
		t.Fatal(err)
	}
	wire, err := game.ParseGameOverData(notice.Body)
	if err != nil || wire.Results[0].Point != 0 || wire.Results[0].TotalFieldScore() != 0 || wire.Results[0].Fields[0].Count != 3 {
		t.Fatal("short terminal wire", wire, err)
	}
}
