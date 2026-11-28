package probe

import (
	"io"
	"net"
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/clientdata/sceneelement"
	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/gm"
	"qqtang/internal/server/persistence"
)

func TestCompetitiveSceneExperienceCannotBypassShortRoundBoundary(t *testing.T) {
	for _, test := range []struct {
		name    string
		minimum uint32
		elapsed uint32
		want    uint32
	}{
		{"early_suicide", 30, 1000, 0},
		{"exactly_30_seconds", 30, 30000, 700},
		{"longer_than_30_seconds", 30, 30001, 700},
		{"normal_victory", 30, 120000, 700},
		{"unknown_clock", 30, 0, 0},
		{"disabled_rule", 0, 30000, 700},
		{"zero_config_cannot_disable_minimum", 0, 29999, 0},
		{"custom_threshold_cannot_block_exactly_30", 120, 30000, 700},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := &Server{config: Config{DailyPointRules: DailyPointRules{MinimumRoundSeconds: test.minimum, ShortRoundPoints: 2}}}
			if got := server.competitiveSceneExperience(700, test.elapsed); got != test.want {
				t.Fatalf("scene experience = %d, want %d", got, test.want)
			}
		})
	}
}

func TestWaterBossShortLossDisplayPersistenceAndHourlyRankingMatch(t *testing.T) {
	for _, test := range []struct {
		name       string
		outcome    game.GameResultCode
		flames     uint32
		identity   uint32
		multiplier float64
		want       uint32
	}{
		{"suicide_with_700_flame_points", game.GameResultLoss, 35, 0, 1, 0},
		{"purple_suicide", game.GameResultLoss, 35, uint32(game.IdentityPurpleDiamond), 1, 0},
		{"admin_final_double", game.GameResultLoss, 35, uint32(game.IdentityNetAdmin), 1, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = store.Close() })
			settings := gm.NewSettingsStore("")
			current := settings.Snapshot()
			current.ExperienceMultiplier = test.multiplier
			if err := settings.Update(current); err != nil {
				t.Fatal(err)
			}
			battle, err := match.NewCompetitiveBattleWithRuleConfig(11, 11, 1, []match.CompetitiveParticipant{{PlayerID: 1, RoleID: 1, TeamID: 1}}, match.CompetitiveRuleConfig{
				ConclusionPolicy: match.CompetitiveConclusionClientRule, TeamTopology: match.CompetitiveTeamsCooperative,
				Objective: match.CompetitiveObjectiveBoss, BossID: "sailor", BossEntityIDs: []uint16{30001},
				InitialSceneItems: map[uint32]uint32{uint32(sceneelement.Experience20): test.flames},
			})
			if err != nil {
				t.Fatal(err)
			}
			for index := uint32(0); index < test.flames; index++ {
				if recorded, err := battle.RecordNativeSceneReward(1, 100+index, uint32(sceneelement.Experience20), uint16(index+1), 40); err != nil || !recorded {
					t.Fatalf("flame %d = %t, %v", index, recorded, err)
				}
			}
			var resolution match.CompetitiveResolution
			if test.outcome == game.GameResultWin {
				resolution, err = battle.RecordBossDeath(30001)
			} else {
				resolution, err = battle.RecordDeath(1)
			}
			if err != nil || !resolution.NewlyConcluded {
				t.Fatalf("freeze water Boss outcome: %+v, %v", resolution, err)
			}
			session := newChatSession(1_000_001, 1, 1, 1, nil, nil)
			session.Profile.Identity = test.identity
			session.Profile.Inventory = nil
			session.CurrentGameID = 11
			if err := store.Save(t.Context(), session.UIN, session.Profile); err != nil {
				t.Fatal(err)
			}
			server := &Server{
				config:      Config{GMSettings: settings, DailyPointRules: DailyPointRules{MinimumRoundSeconds: 30, ShortRoundPoints: 2, FullRatePoints: 40_000, AboveRatePercent: 100}},
				playerStore: store, logWriter: io.Discard, competitiveBattles: map[uint32]*match.CompetitiveBattle{11: battle},
				liveSessions: map[net.Conn]*connectionSession{nil: session},
			}
			if !server.isShortCompetitiveRound(battle.ElapsedMilliseconds()) {
				t.Fatal("fixture is not a short round")
			}
			base := competitiveOutcomeBasePoints(test.outcome)
			data := game.GameOverData{GameMode: game.SettlementGameModeCompetitive, Results: []game.GameResultData{{
				PlayerID: 1, Result: test.outcome, Point: base,
				Fields: []game.GameResultField{{}, {}, {Score: base}},
			}}}
			display := server.competitiveDisplay(data, battle, 1)
			settlement := competitiveSettlementCommit{Result: test.outcome, Points: base, SceneExperience: test.flames * 20, PointCap: 900, BossRound: true}
			prepared, err := server.prepareCompetitiveRoomSettlement(session, settlement, 0)
			if err != nil {
				t.Fatal(err)
			}
			// Prepared XP precedes the separate low-balance progression x2.
			wantCredited := test.want * 2
			if prepared.pointEffects.FinalPoints != test.want || display.Results[0].Point != wantCredited || display.Results[0].TotalFieldScore() != wantCredited {
				t.Fatalf("prepared=%d display=%d rows=%d, want prepared %d and credited %d", prepared.pointEffects.FinalPoints, display.Results[0].Point, display.Results[0].TotalFieldScore(), test.want, wantCredited)
			}
			if prepared.rankingBasePoints != 0 || server.competitiveBaseRankingPoints(session, settlement) != 0 {
				t.Fatalf("short-round hourly base ranking includes flame/bonus points: %d", prepared.rankingBasePoints)
			}
			if battle.SceneRewards()[1].Experience != test.flames*20 || data.Results[0].Point != base {
				t.Fatal("award projection mutated raw scene facts or native result")
			}
			before := session.Profile.GameInfo.Point
			for range 2 {
				if err := server.persistCompetitiveRoomSettlements([]preparedCompetitiveRoomSettlement{prepared}); err != nil {
					t.Fatal(err)
				}
			}
			stored, err := store.Load(t.Context(), session.UIN)
			if err != nil || stored.GameInfo.Point-before != wantCredited {
				t.Fatalf("stored increase=%d, want %d: %v", stored.GameInfo.Point-before, wantCredited, err)
			}
			rankings, err := store.PlayerRankings(t.Context(), time.Now().Add(time.Second), 100)
			if err != nil {
				t.Fatal(err)
			}
			var basePoints int64
			for _, hour := range rankings.Hourly {
				for _, row := range hour.Points {
					if row.UIN == session.UIN {
						basePoints += row.Change
					}
				}
			}
			if basePoints != 0 {
				t.Fatalf("persisted hourly points=%d, want 0", basePoints)
			}
			// A standalone normal loss must enforce the same short-round gate.
			ordinary := newChatSession(1_000_002, 2, 1, 1, nil, nil)
			ordinary.Profile.Inventory = nil
			ordinary.CurrentGameID = 11
			standalone := &Server{config: server.config, logWriter: io.Discard, competitiveBattles: server.competitiveBattles}
			before = ordinary.Profile.GameInfo.Point
			if err := standalone.commitCompetitiveSettlement(ordinary, settlement, "short-boss-single"); err != nil {
				t.Fatal(err)
			}
			wantSingle := uint32(0) // No bonus or progression can resurrect short-round XP.
			if ordinary.Profile.GameInfo.Point-before != wantSingle {
				t.Fatalf("single-player short award=%d, want %d", ordinary.Profile.GameInfo.Point-before, wantSingle)
			}
		})
	}
}
