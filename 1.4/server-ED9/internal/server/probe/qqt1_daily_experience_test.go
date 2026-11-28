package probe

import (
	"io"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/application"
	"qqtang/internal/server/gm"
	"qqtang/internal/server/persistence"
)

var qqt1CatalogOnce sync.Once
var qqt1Catalog *mapdata.Catalog
var qqt1CatalogErr error

func qqt1ExperienceCatalog(t *testing.T) *mapdata.Catalog {
	t.Helper()
	root := os.Getenv("QQT_TEST_CLIENT_ROOT")
	if root == "" {
		t.Fatal("QQT_TEST_CLIENT_ROOT must identify the verified static client; do not skip this integration gate")
	}
	qqt1CatalogOnce.Do(func() { qqt1Catalog, qqt1CatalogErr = mapdata.LoadCatalog(root) })
	if qqt1CatalogErr != nil {
		t.Fatal(qqt1CatalogErr)
	}
	return qqt1Catalog
}

func qqt1ExperienceFixture(t *testing.T) (*Server, *connectionSession) {
	t.Helper()
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	service, err := application.NewPlayerService(store, nil)
	if err != nil {
		t.Fatal(err)
	}
	profile := game.DefaultPlayerProfile()
	profile.Identity, profile.Inventory, profile.GameInfo.PetID = 0, nil, 0
	profile.GameInfo.Point, profile.GameInfo.Degree = 0, 1
	profile.PlayerID = 1
	if err := store.Save(t.Context(), 1, profile); err != nil {
		t.Fatal(err)
	}
	session := &connectionSession{UIN: 1, Profile: profile, RoomID: 1}
	session.liveUIN.Store(1)
	session.livePlayerID.Store(1)
	session.liveRoomID.Store(1)
	server := &Server{config: Config{GMSettings: gm.NewSettingsStore(""), DailyPointRules: DailyPointRules{FullRatePoints: 99999999, AboveRatePercent: 100}},
		mapCatalog: qqt1ExperienceCatalog(t), playerStore: store, playerService: service, logWriter: io.Discard,
		competitiveBattles: make(map[uint32]*match.CompetitiveBattle), liveSessions: map[net.Conn]*connectionSession{nil: session}}
	return server, session
}

func qqt1ExperienceStart(t *testing.T, server *Server, session *connectionSession, id, humans uint32, at time.Time, boss bool) *match.CompetitiveBattle {
	t.Helper()
	mapID := uint32(0)
	for _, id := range server.mapCatalog.CompetitiveIDs() {
		entry, ok := server.mapCatalog.CompetitiveMap(id)
		if ok && entry.NativeRule == 1 && (!boss || len(entry.BossCandidates) != 0) {
			mapID = id
			break
		}
	}
	if mapID == 0 {
		t.Fatal("ordinary/Boss map required by integration fixture is missing")
	}
	var participants []match.CompetitiveParticipant
	for i := uint32(1); i <= humans; i++ {
		team := byte(2)
		if i == 1 || boss {
			team = 1
		}
		participants = append(participants, match.CompetitiveParticipant{PlayerID: uint16(i), UIN: i, RoleID: 1, TeamID: team})
	}
	rules := match.CompetitiveRuleConfig{}
	if boss {
		entry, _ := server.mapCatalog.CompetitiveMap(mapID)
		rules = match.CompetitiveRuleConfig{ConclusionPolicy: match.CompetitiveConclusionClientRule, TeamTopology: match.CompetitiveTeamsCooperative,
			Objective: match.CompetitiveObjectiveBoss, BossID: entry.BossCandidates[0].ID, BossEntityIDs: []uint16{900}}
	}
	battle, err := match.NewCompetitiveBattleWithRuleConfig(id, mapID, 1, participants, rules)
	if err != nil {
		t.Fatal(err)
	}
	// Reward arithmetic fixtures reserve a known day through the real scheduler.
	setCompetitiveElapsedForTest(t, battle, 60_000)
	// CompetitiveDailyMode here is legacy fixture input, not a live GM override.
	selected := server.config.GMSettings.Snapshot().CompetitiveDailyMode
	if selected == 0 {
		selected = 8
	}
	qqt4ReserveCompetitiveDay(t, server, at, selected)
	battle.PinExperiencePolicy(at, server.buildWorkbookExperiencePolicy)
	server.battleMu.Lock()
	server.competitiveBattles[id] = battle
	server.battleMu.Unlock()
	session.CurrentGameID = id
	return battle
}

func qqt1ExperienceCommit(t *testing.T, server *Server, session *connectionSession, battle *match.CompetitiveBattle, points uint32) []preparedCompetitiveRoomSettlement {
	t.Helper()
	settlement := competitiveSettlementCommit{CodexAt: workbookTestTime(8), Result: game.GameResultWin, Points: points}
	server.applyCompetitiveEconomyRules(&settlement, battle)
	settlement.MoneyReward = 0 // Currency remains the independent held scope.
	prepared, err := server.prepareCompetitiveRoomSettlement(session, settlement, 0)
	if err != nil {
		t.Fatal(err)
	}
	return []preparedCompetitiveRoomSettlement{prepared}
}

func TestQQT1ScheduledDailyModeUsesWeekdayAndWeekendRewards(t *testing.T) {
	for _, day := range []int{8, 10, 11, 12} {
		server, session := qqt1ExperienceFixture(t)
		qqt4ReserveCompetitiveDay(t, server, workbookTestTime(day), 1)
		battle := qqt1ExperienceStart(t, server, session, uint32(100+day), 3, workbookTestTime(day), false)
		policy, _ := battle.ExperiencePolicy()
		want := uint32(400) // Today's fixed two-times base does not vary with the calendar.
		if !policy.Featured || policy.Uncapped || policy.PointCap != 0 || policy.DailyLimit != 400000 || policy.GlobalNumerator != want {
			t.Fatalf("GM daily policy %d: %+v", day, policy)
		}
	}
}

func TestQQT1DailyVIPAddsOneAndSceneNeverMultiplies(t *testing.T) {
	for _, test := range []struct {
		name  string
		day   int
		daily bool
		vip   bool
		want  uint32
	}{
		// Extra starters no longer multiply XP; scene 10 stays outside.
		{"ordinary_2", 8, false, false, 210}, {"ordinary_2_plus_VIP_1", 8, false, true, 310},
		{"daily_2", 8, true, false, 210}, {"daily_2_plus_VIP_1", 8, true, true, 310},
		{"weekend_1_5", 10, false, false, 160}, {"weekend_1_5_plus_VIP_1", 10, false, true, 260},
		{"weekend_daily_fixed2", 10, true, false, 210}, {"weekend_daily_fixed2_plus_VIP_1", 10, true, true, 310},
	} {
		t.Run(test.name, func(t *testing.T) {
			profile := game.DefaultPlayerProfile()
			profile.Identity = 0
			profile.Inventory = nil
			if test.vip {
				profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(vipCardItemID, 1)}
			}
			server := &Server{logWriter: io.Discard}
			settlement := competitiveSettlementCommit{CodexAt: workbookTestTime(test.day), Result: game.GameResultWin, Points: 100, SceneExperience: 10,
				WorkbookExperience: &workbookExperiencePolicy{GlobalNumerator: workbookGlobalNumerator(workbookTestTime(test.day), test.daily, 0), Humans: 3}}
			effects, _, err := server.competitiveSettlementRewardEffectsAtElapsed(&connectionSession{UIN: 1, Profile: profile}, settlement, 60000, false)
			if err != nil || finishWorkbookExperience(effects, 0) != test.want {
				t.Fatalf("XP got %d want %d err %v", finishWorkbookExperience(effects, 0), test.want, err)
			}
		})
	}
	profile := game.DefaultPlayerProfile()
	profile.Identity = 0
	profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(vipCardItemID, 1)}
	if n, d := accountCalendarRewardMultiplier(profile, workbookTestTime(8)); n != 2 || d != 1 {
		t.Fatal("competitive VIP change altered adventure courage")
	}
}

func TestQQT1DailyModeFrozenQuotaPersistentAndNextGameReadsGM(t *testing.T) {
	server, session := qqt1ExperienceFixture(t)
	settings := server.config.GMSettings.Snapshot()
	settings.CompetitiveDailyMode = 1
	settings.CompetitiveDailyExperienceBase = 10
	if err := server.config.GMSettings.Update(settings); err != nil {
		t.Fatal(err)
	}
	battle := qqt1ExperienceStart(t, server, session, 801, 3, workbookTestTime(8), false)
	first, _ := battle.ExperiencePolicy()
	settings = server.config.GMSettings.Snapshot()
	settings.CompetitiveDailyMode = 0
	settings.CompetitiveDailyExperienceBase = 17
	settings.CompetitiveOrdinaryPointCap = 1
	extra := 1.0
	settings.CompetitiveExperienceExtra = &extra
	if err := server.config.GMSettings.Update(settings); err != nil {
		t.Fatal(err)
	}
	batch := qqt1ExperienceCommit(t, server, session, battle, 1000000)
	if got := batch[0].pointEffects.FinalPoints; got != 2000000 { // 1,000,000 * 2; no population XP.
		t.Fatalf("daily cap or mid-round GM change: %d", got)
	}
	if batch[0].settlement.WorkbookExperience.Award.Uncapped || batch[0].settlement.WorkbookExperience.Award.Limit != 20 {
		t.Fatal("daily quota must be twice the frozen base")
	}
	if err := server.persistCompetitiveRoomSettlements(batch); err != nil {
		t.Fatal(err)
	}
	if batch[0].progression.AppliedPoints != 20 || !batch[0].dailyPointsCapped || batch[0].pointsReplayed {
		t.Fatalf("durable daily quota was not enforced %+v", batch[0].progression)
	}
	if err := server.persistCompetitiveRoomSettlements(batch); err != nil {
		t.Fatal(err)
	}
	if batch[0].progression.AppliedPoints != 0 || !batch[0].pointsReplayed || batch[0].dailyPointsCapped {
		t.Fatal("daily mode settled twice")
	}
	current, _ := battle.ExperiencePolicy()
	// Money is defensively copied; compare the frozen values, not pointer identity.
	if !reflect.DeepEqual(current, first) {
		t.Fatal("running battle policy mutated")
	}
	sameDay := qqt1ExperienceStart(t, server, session, 803, 3, workbookTestTime(8), false)
	sameDayPolicy, _ := sameDay.ExperiencePolicy()
	if !sameDayPolicy.Featured || sameDayPolicy.Uncapped || sameDayPolicy.DailyLimit != 34 || sameDayPolicy.FeaturedModeID != first.FeaturedModeID || sameDayPolicy.ExtraHundredths != 100 {
		t.Fatalf("same-day selection rerolled or next game missed live XP settings: %+v", sameDayPolicy)
	}
	// Tomorrow's choice can differ; a same-day GM write cannot reroll today.
	next := qqt1ExperienceStart(t, server, session, 802, 3, workbookTestTime(9), false)
	nextPolicy, _ := next.ExperiencePolicy()
	if nextPolicy.Featured || nextPolicy.Uncapped || nextPolicy.PointCap != 1 || nextPolicy.DailyLimit != 17 {
		t.Fatalf("new game missed GM base17 independently of gain multipliers: %+v", nextPolicy)
	}
}

func TestQQT1BossDailyCapVIPAndGMInputsFrozen(t *testing.T) {
	server, session := qqt1ExperienceFixture(t)
	settings := server.config.GMSettings.Snapshot()
	settings.CompetitiveDailyMode = 1
	settings.CompetitiveBossSmallPointCap = 25
	settings.CompetitiveBossLargePointCap = 25
	settings.CompetitiveDailyExperienceBase = 10
	if err := server.config.GMSettings.Update(settings); err != nil {
		t.Fatal(err)
	}
	battle := qqt1ExperienceStart(t, server, session, 901, 3, workbookTestTime(8), true)
	settings = server.config.GMSettings.Snapshot()
	settings.CompetitiveDailyMode = 0
	settings.CompetitiveBossSmallPointCap = 1
	settings.CompetitiveBossLargePointCap = 1
	settings.ExperienceMultiplier = 2
	settings.CompetitiveDailyExperienceBase = 100
	if err := server.config.GMSettings.Update(settings); err != nil {
		t.Fatal(err)
	}
	batch := qqt1ExperienceCommit(t, server, session, battle, 1000000)
	if batch[0].pointEffects.FinalPoints != 50 || batch[0].settlement.PointCap != 25 || batch[0].settlement.BossExperience.Award.Limit != 20 || batch[0].settlement.BossExperience.Award.Uncapped {
		t.Fatalf("Boss snapshot/cap/daily policy drifted: %+v %+v", batch[0].pointEffects, batch[0].settlement)
	}
	if used, err := server.playerStore.DailyPointsEarned(t.Context(), 1, "2026-10-08"); err != nil || used != 0 {
		t.Fatalf("projection consumed allowance: %d %v", used, err)
	}
	if err := server.persistCompetitiveRoomSettlements(batch); err != nil {
		t.Fatal(err)
	}
	if batch[0].progression.AppliedPoints != 20 {
		t.Fatalf("Boss daily mode escaped its independent final cap: %+v", batch[0].progression)
	}
	if err := server.persistCompetitiveRoomSettlements(batch); err != nil {
		t.Fatal(err)
	}
	if batch[0].progression.AppliedPoints != 0 {
		t.Fatal("Boss repeated XP")
	}
	if used, err := server.playerStore.DailyPointsEarned(t.Context(), 1, "2026-10-08"); err != nil || used != 0 {
		t.Fatalf("daily-mode Boss charged legacy base allowance: %d %v", used, err)
	}
	profile := session.Profile
	profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(vipCardItemID, 1)}
	if got := competitiveAccountExperience(profile, 25, true, 1, workbookTestTime(8)); got != 75 {
		t.Fatalf("Boss daily2 + VIP1 should be3, got %d", got)
	}
}

func TestQQT1BossSoloAndDailyShortRoundGates(t *testing.T) {
	for _, humans := range []uint32{1, 2, 3} {
		server, session := qqt1ExperienceFixture(t)
		settings := server.config.GMSettings.Snapshot()
		settings.CompetitiveDailyMode = 1
		if err := server.config.GMSettings.Update(settings); err != nil {
			t.Fatal(err)
		}
		server.config.DailyPointRules.MinimumRoundSeconds = 30
		server.config.DailyPointRules.ShortRoundPoints = 2
		battle := qqt1ExperienceStart(t, server, session, 1000+humans, humans, workbookTestTime(8), true)
		settlement := competitiveSettlementCommit{CodexAt: workbookTestTime(8), Result: game.GameResultWin, Points: 1000, SceneExperience: 999}
		server.applyCompetitiveEconomyRules(&settlement, battle)
		effects, _, err := server.competitiveSettlementRewardEffectsAtElapsed(session, settlement, 29999, false)
		want := uint32(0)
		if err != nil || effects.FinalPoints != want || effects.ScenePoints != 0 {
			t.Fatalf("humans %d short gate %+v %v", humans, effects, err)
		}
	}
}

func TestQQT1ProductionBossStartHasFrozenCappedPolicy(t *testing.T) {
	server, session := qqt1ExperienceFixture(t)
	settings := server.config.GMSettings.Snapshot()
	settings.CompetitiveDailyMode = 1
	if err := server.config.GMSettings.Update(settings); err != nil {
		t.Fatal(err)
	}
	prototype := qqt1ExperienceStart(t, server, session, 1200, 3, workbookTestTime(8), true)
	qqt4ReserveCompetitiveDay(t, server, time.Now(), 1)
	rules := match.CompetitiveRuleConfig{ConclusionPolicy: match.CompetitiveConclusionClientRule, TeamTopology: match.CompetitiveTeamsCooperative,
		Objective: match.CompetitiveObjectiveBoss, BossID: prototype.BossID(), BossEntityIDs: []uint16{900}}
	if err := server.replaceCompetitiveBattle(1201, prototype.MapID(), 1, prototype.Participants(), rules); err != nil {
		t.Fatal(err)
	}
	battle, err := server.competitiveBattle(1201)
	if err != nil {
		t.Fatal(err)
	}
	policy, ok := battle.ExperiencePolicy()
	if !ok || !policy.Featured || policy.Uncapped || policy.DailyLimit != 400000 || policy.PointCap == 0 {
		t.Fatalf("production Boss policy %+v, exists %t", policy, ok)
	}
	settings = server.config.GMSettings.Snapshot()
	settings.CompetitiveDailyMode = 0
	settings.CompetitiveBossSmallPointCap, settings.CompetitiveBossLargePointCap = 1, 1
	if err := server.config.GMSettings.Update(settings); err != nil {
		t.Fatal(err)
	}
	after, _ := battle.ExperiencePolicy()
	if !reflect.DeepEqual(after, policy) {
		t.Fatal("GM write mutated production Boss start policy")
	}
}

func TestQQT1OrdinaryCustomDailyBaseMatchesDisplayAndDurableCommit(t *testing.T) {
	server, session := qqt1ExperienceFixture(t)
	settings := server.config.GMSettings.Snapshot()
	settings.CompetitiveDailyExperienceBase = 17
	if err := server.config.GMSettings.Update(settings); err != nil {
		t.Fatal(err)
	}
	server.playerStore.SetCompetitiveDailyExperienceLimit(func() uint32 { t.Error("ordinary award read legacy live quota"); return 1 })
	battle := qqt1ExperienceStart(t, server, session, 1300, 3, workbookTestTime(8), false)
	data := game.GameOverData{GameMode: game.SettlementGameModeCompetitive, Results: []game.GameResultData{{PlayerID: 1, Result: game.GameResultWin, Point: 1000, Fields: []game.GameResultField{{}, {}, {Score: 1000}}}}}
	for i := 0; i < 2; i++ {
		shown := server.competitiveDisplay(data, battle, 1)
		if shown.Results[0].Point != 17 || shown.Results[0].TotalFieldScore() != 17 {
			t.Fatalf("ordinary daily base17 must show17 independently of multipliers: %+v", shown)
		}
	}
	settings = server.config.GMSettings.Snapshot()
	settings.CompetitiveDailyExperienceBase = 1000
	if err := server.config.GMSettings.Update(settings); err != nil {
		t.Fatal(err)
	}
	batch := qqt1ExperienceCommit(t, server, session, battle, 1000)
	if err := server.persistCompetitiveRoomSettlements(batch); err != nil {
		t.Fatal(err)
	}
	if batch[0].progression.AppliedPoints != 17 {
		t.Fatalf("running game reread new daily base: %+v", batch[0].progression)
	}
	next := qqt1ExperienceStart(t, server, session, 1301, 3, workbookTestTime(8), false)
	policy, _ := next.ExperiencePolicy()
	if policy.DailyLimit != 1000 || policy.Uncapped {
		t.Fatalf("next game daily base not live: %+v", policy)
	}
}

func TestQQT1BossOverlappingPreparedAwardsRefreshXPOnly(t *testing.T) {
	server, firstSession := qqt1ExperienceFixture(t)
	settings := server.config.GMSettings.Snapshot()
	settings.CompetitiveDailyMode = 8 // Non-featured Boss retains the base-allowance retry.
	settings.CompetitiveBossSmallPointCap, settings.CompetitiveBossLargePointCap = 25, 25
	if err := server.config.GMSettings.Update(settings); err != nil {
		t.Fatal(err)
	}
	firstBattle := qqt1ExperienceStart(t, server, firstSession, 1400, 3, workbookTestTime(8), true)
	first := qqt1ExperienceCommit(t, server, firstSession, firstBattle, 1000)
	secondSession := &connectionSession{UIN: 1, Profile: firstSession.Profile, RoomID: 2}
	secondBattle := qqt1ExperienceStart(t, server, secondSession, 1401, 3, workbookTestTime(8), true)
	settlement := competitiveSettlementCommit{CodexAt: workbookTestTime(8), Result: game.GameResultWin, Points: 1000}
	server.applyCompetitiveEconomyRules(&settlement, secondBattle)
	settlement.MoneyReward = 0
	prepared, err := server.prepareCompetitiveRoomSettlement(secondSession, settlement, 8)
	if err != nil {
		t.Fatal(err)
	}
	second := []preparedCompetitiveRoomSettlement{prepared}
	if second[0].pointEffects.FinalPoints != 25 {
		t.Fatalf("removed marriage bonus re-entered fixture %d", second[0].pointEffects.FinalPoints)
	}
	if err := server.persistCompetitiveRoomSettlements(first); err != nil {
		t.Fatal(err)
	}
	if err := server.persistCompetitiveRoomSettlements(second); err != nil {
		t.Fatalf("stale base allowance was not safely reprojected: %v", err)
	}
	if second[0].profile.GameInfo.Point != 100 || second[0].profile.GameInfo.WinNum != 2 || second[0].progression.AppliedPoints != 50 {
		t.Fatalf("XP-only retry lost effects or duplicated outcome: %+v", second[0].profile.GameInfo)
	}
	if used, err := server.playerStore.DailyPointsEarned(t.Context(), 1, "2026-10-08"); err != nil || used != 50 {
		t.Fatalf("base allowances not once per event: %d %v", used, err)
	}
	if err := server.persistCompetitiveRoomSettlements(second); err != nil {
		t.Fatal(err)
	}
	if second[0].progression.AppliedPoints != 0 {
		t.Fatal("reprojected settlement replayed XP")
	}
}
