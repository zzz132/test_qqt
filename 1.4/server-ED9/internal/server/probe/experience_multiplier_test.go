package probe

import (
	"net"
	"testing"
	"time"

	"qqtang/internal/clientdata/sceneelement"
	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/gm"
)

// Match the production publication order with an explicit clock: construct,
// freeze through the real policy builder, then publish. replaceCompetitiveBattle
// uses time.Now directly, so it cannot select a deterministic calendar fixture.
func startWorkbookXPFixtureBattle(t *testing.T, server *Server, at time.Time, gameID, mapID uint32, arbitratorID uint16, participants []match.CompetitiveParticipant, config match.CompetitiveRuleConfig) *match.CompetitiveBattle {
	t.Helper()
	battle, err := match.NewCompetitiveBattleWithRuleConfig(gameID, mapID, arbitratorID, participants, config)
	if err != nil {
		t.Fatal(err)
	}
	setCompetitiveElapsedForTest(t, battle, 60_000)
	if battle.Objective() != match.CompetitiveObjectiveBoss {
		battle.PinExperiencePolicy(at, server.buildWorkbookExperiencePolicy)
	}
	server.battleMu.Lock()
	if server.competitiveBattles == nil {
		server.competitiveBattles = make(map[uint32]*match.CompetitiveBattle)
	}
	server.competitiveBattles[gameID] = battle
	server.battleMu.Unlock()
	return battle
}

func TestLegacyExperienceMultiplierReadsLiveGMSetting(t *testing.T) {
	settings := gm.NewSettingsStore("")
	server := &Server{config: Config{GMSettings: settings}}
	if got := server.applyExperienceMultiplier(101); got != 101 {
		t.Fatalf("default award = %d, want 101", got)
	}
	current := settings.Snapshot()
	current.ExperienceMultiplier = 2.5
	if err := settings.Update(current); err != nil {
		t.Fatal(err)
	}
	if got := server.applyExperienceMultiplier(101); got != 252 {
		t.Fatalf("live award = %d, want 252", got)
	}
	current.ExperienceMultiplier = 0.5
	if err := settings.Update(current); err != nil {
		t.Fatal(err)
	}
	if got := server.applyExperienceMultiplier(101); got != 50 {
		t.Fatalf("updated award = %d, want 50", got)
	}
}

func TestCompetitiveDisplayMatchesCappedAwardPlusSceneExperience(t *testing.T) {
	settings := gm.NewSettingsStore("")
	current := settings.Snapshot()
	current.ExperienceMultiplier = 9 // Legacy multiplier must not enter non-Boss XP.
	extra := 1.0
	current.CompetitiveExperienceExtra = &extra
	current.CompetitiveOrdinaryPointCap = 40
	if err := settings.Update(current); err != nil {
		t.Fatal(err)
	}
	client, peer := net.Pipe()
	defer client.Close()
	defer peer.Close()
	profile := game.DefaultPlayerProfile()
	profile.PlayerID = 1
	profile.Identity, profile.Inventory = 0, nil
	member := &connectionSession{UIN: 1, Profile: profile, RoomID: 1, CurrentGameID: 1}
	member.liveRoomID.Store(1)
	member.liveUIN.Store(1)
	member.livePlayerID.Store(1)
	server := &Server{config: Config{GMSettings: settings}, liveSessions: map[net.Conn]*connectionSession{client: member}}
	at := time.Date(2026, 10, 8, 12, 0, 0, 0, workbookExperienceLocation)
	participants := []match.CompetitiveParticipant{
		{UIN: 1, PlayerID: 1, RoleID: 1, TeamID: 1}, {UIN: 2, PlayerID: 2, RoleID: 2, TeamID: 2},
	}
	battle := startWorkbookXPFixtureBattle(t, server, at, 1, 11, 1, participants,
		match.CompetitiveRuleConfig{InitialSceneItems: map[uint32]uint32{uint32(sceneelement.Experience20): 1}})
	if recorded, err := battle.RecordNativeSceneReward(1, 100, uint32(sceneelement.Experience20), 20, 40); err != nil || !recorded {
		t.Fatalf("scene pickup = %t, %v", recorded, err)
	}
	cap := competitiveSettlementCommit{}
	server.applyCompetitiveEconomyRules(&cap, battle)
	if cap.PointCap != 40 || cap.WorkbookExperience == nil || cap.WorkbookExperience.Humans != 2 {
		t.Fatalf("start-frozen policy = %+v, want cap 40 and two authenticated humans", cap)
	}
	data := game.GameOverData{GameMode: game.SettlementGameModeCompetitive, Results: []game.GameResultData{{
		PlayerID: 1, Result: game.GameResultWin, Point: 50,
		Fields: []game.GameResultField{{}, {}, {Score: 50}},
	}}}
	display := server.competitiveDisplay(data, battle, 1)
	settlement := competitiveSettlementCommit{Result: game.GameResultWin, Points: 50, SceneExperience: 20}
	server.applyCompetitiveEconomyRules(&settlement, battle)
	prepared, err := server.prepareCompetitiveRoomSettlement(member, settlement, 0)
	if err != nil {
		t.Fatal(err)
	}
	// Thursday ordinary x(2+1), two humans x1. Scene escapes the base
	// cap and every reward factor: 40*3*1+20 = 140.
	const want uint32 = 140
	if prepared.pointEffects.BaseAllowance != 40 || prepared.pointEffects.FinalPoints != want {
		t.Fatalf("award = %+v, want capped base 40 and final 140", prepared.pointEffects)
	}
	if display.Results[0].Point != 260 || display.Results[0].TotalFieldScore() != 260 {
		t.Fatalf("display point/rows = %d/%d, settlement = %d", display.Results[0].Point, display.Results[0].TotalFieldScore(), want)
	}
	batch := []preparedCompetitiveRoomSettlement{prepared}
	if err := server.persistCompetitiveRoomSettlements(batch); err != nil || batch[0].progression.AppliedPoints != 260 {
		t.Fatal("below-million credit must double 120 but keep pickup 20", batch, err)
	}
	if data.Results[0].Point != 50 {
		t.Fatal("display changed authoritative base points")
	}
	current.CompetitiveOrdinaryPointCap = 25
	updatedExtra := 9.0
	current.CompetitiveExperienceExtra = &updatedExtra
	if err := settings.Update(current); err != nil {
		t.Fatal(err)
	}
	rebuilt := competitiveSettlementCommit{Result: game.GameResultWin, Points: 50, SceneExperience: 20}
	server.applyCompetitiveEconomyRules(&rebuilt, battle)
	again, err := server.prepareCompetitiveRoomSettlement(member, rebuilt, 0)
	if err != nil || rebuilt.PointCap != 40 || rebuilt.WorkbookExperience == nil || rebuilt.WorkbookExperience.ExtraHundredths != 100 || again.pointEffects.FinalPoints != want {
		t.Fatalf("in-flight GM edit changed frozen award %+v, %+v, %v", rebuilt, again.pointEffects, err)
	}
	next := startWorkbookXPFixtureBattle(t, server, at.Add(time.Minute), 2, 11, 1, participants, match.CompetitiveRuleConfig{})
	member.CurrentGameID = 2
	nextSettlement := competitiveSettlementCommit{Result: game.GameResultWin, Points: 50, SceneExperience: 20}
	server.applyCompetitiveEconomyRules(&nextSettlement, next)
	nextPrepared, err := server.prepareCompetitiveRoomSettlement(member, nextSettlement, 0)
	// The next match reads the new cap/extra: floor(25*11*1+20)=295.
	if err != nil || nextSettlement.PointCap != 25 || nextSettlement.WorkbookExperience == nil || nextSettlement.WorkbookExperience.ExtraHundredths != 900 || nextPrepared.pointEffects.FinalPoints != 295 {
		t.Fatalf("new match did not use new GM policy %+v, %+v, %v", nextSettlement, nextPrepared.pointEffects, err)
	}
}

func TestLegacyCompetitiveShortRoundCannotBeResurrectedByMultiplier(t *testing.T) {
	settings := gm.NewSettingsStore("")
	current := settings.Snapshot()
	current.ExperienceMultiplier = 3
	if err := settings.Update(current); err != nil {
		t.Fatal(err)
	}
	server := &Server{config: Config{GMSettings: settings, DailyPointRules: DailyPointRules{MinimumRoundSeconds: 30, ShortRoundPoints: 2}}}
	if got := server.applyDailyPointRules(nil, 50, 1000); got != 0 {
		t.Fatalf("short round award = %d, want 0", got)
	}
}

func TestBossLegacyCapExcludesSceneExperience(t *testing.T) {
	settings := gm.NewSettingsStore("")
	current := settings.Snapshot()
	current.ExperienceMultiplier = 3
	if err := settings.Update(current); err != nil {
		t.Fatal(err)
	}
	server := &Server{config: Config{GMSettings: settings}}
	profile := game.DefaultPlayerProfile()
	profile.PlayerID = 1
	session := &connectionSession{Profile: profile, CurrentGameID: 1, departureRewardContext: &departureRewardContext{elapsedMS: 60_000}}
	prepared, err := server.prepareCompetitiveRoomSettlement(session, competitiveSettlementCommit{
		Result: game.GameResultWin, Points: 1000, SceneExperience: 300, PointCap: 900, BossRound: true,
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	want := uint32(900)*legacyAccountCalendarBonus() + 300
	if prepared.pointEffects.BaseAllowance != 900 || prepared.pointEffects.FinalPoints != want {
		t.Fatalf("Boss award = %d / allowed base %d, want base 900 then calendar bonus plus scene 300 = %d", prepared.pointEffects.FinalPoints, prepared.pointEffects.BaseAllowance, want)
	}
	current.ExperienceMultiplier = 1
	if err := settings.Update(current); err != nil {
		t.Fatal(err)
	}
	server.config.DailyPointRules.PointDivisor = 2
	if got := server.applyCompetitivePointRules(nil, 1000, 60_000, 900); got != 500 {
		t.Fatalf("legacy base rule = %d, want existing 500-point order", got)
	}
}
