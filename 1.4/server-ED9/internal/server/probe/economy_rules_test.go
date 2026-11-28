package probe

import (
	"context"
	"io"
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/clientdata/sceneelement"
	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestCompetitiveOutcomeAndActionEconomyRules(t *testing.T) {
	for result, want := range map[game.GameResultCode]uint32{
		game.GameResultWin: 50, game.GameResultDraw: 30, game.GameResultLoss: 25,
	} {
		if got := competitiveOutcomeBasePoints(result); got != want {
			t.Fatalf("outcome %d points = %d, want %d", result, got, want)
		}
		if got := competitiveOutcomeMoney(result); got != want {
			t.Fatalf("outcome %d money = %d, want %d", result, got, want)
		}
	}
	if got := competitiveActionScore(12, competitiveKillPoints); got != 100 {
		t.Fatalf("12 kills score = %d, want capped 100", got)
	}
	if got := competitiveActionScore(12, competitiveRescuePoints); got != 50 {
		t.Fatalf("12 rescues score = %d, want capped 50", got)
	}
}

func TestModeRankAwardsOnlyCompletedWinsInNamedModes(t *testing.T) {
	for _, mode := range []game.PatternGameMode{
		game.PatternGameModeBun, game.PatternGameModeMatch, game.PatternGameModeSculpture,
	} {
		for _, result := range []game.GameResultCode{game.GameResultWin, game.GameResultDraw, game.GameResultLoss} {
			award := patternAwardFor(competitiveSettlementCommit{Result: result, PatternMode: mode, PatternEnabled: true})
			want := uint32(0)
			if result == game.GameResultWin {
				want = 1
			}
			if award != want {
				t.Fatalf("mode %d result %d awarded %d, want %d", mode, result, award, want)
			}
		}
	}
	if award := patternAwardFor(competitiveSettlementCommit{Result: game.GameResultWin}); award != 0 {
		t.Fatalf("non-mode competitive win awarded %d mode points", award)
	}
	if award := patternAwardFor(competitiveSettlementCommit{Result: game.GameResultWin, PatternEnabled: true}); award != 0 {
		t.Fatalf("invalid mode competitive win awarded %d mode points", award)
	}
}

func TestBossPointAndMarriageIntimacyRules(t *testing.T) {
	server := &Server{}
	if got := server.competitiveBossPointCap("sailor"); got != 900 {
		t.Fatalf("small Boss cap = %d, want 900", got)
	}
	if got := server.competitiveBossPointCap("first_mate"); got != 1_800 {
		t.Fatalf("large Boss cap = %d, want 1800", got)
	}
	if got := server.competitiveBossPointCap("missing"); got != 0 {
		t.Fatalf("unknown Boss cap = %d, want 0", got)
	}
	for result, want := range map[game.GameResultCode]uint32{
		game.GameResultWin: 3, game.GameResultDraw: 2, game.GameResultLoss: 1,
	} {
		if got := marriageOutcomeBaseIntimacy(result); got != want {
			t.Fatalf("marriage outcome %d = %d, want %d", result, got, want)
		}
	}
	if got := marriageSharedBaseIntimacy(game.GameResultWin, game.GameResultLoss); got != 2 {
		t.Fatalf("opposing spouses shared intimacy = %d, want 2", got)
	}
	if got := marriageSharedBaseIntimacy(game.GameResultWin, game.GameResultWin); got != 3 {
		t.Fatalf("winning spouses shared intimacy = %d, want 3", got)
	}
}

func TestEitherSpouseLoveCardDoublesBothAwards(t *testing.T) {
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	const first, second uint32 = 1_000_001, 1_000_002
	for _, uin := range []uint32{first, second} {
		profile := game.DefaultPlayerProfile()
		if uin == first {
			profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(4061, 1)}
		}
		if err := store.Save(context.Background(), uin, profile); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Date(2026, 9, 23, 10, 0, 0, 0, time.Local)
	if _, _, err := store.ActivateTimedEffect(context.Background(), first, persistence.TimedEffectLoveCard, 4061, now, 24*time.Hour); err != nil {
		t.Fatal(err)
	}
	for _, pair := range [][2]uint32{{first, second}, {second, first}} {
		if multiplier, err := coupleLoveCardMultiplier(store, pair[0], pair[1], now.Add(time.Hour)); err != nil || multiplier != 2 {
			t.Fatalf("couple %v multiplier=%d err=%v, want 2", pair, multiplier, err)
		}
		if multiplier, err := coupleLoveCardMultiplier(store, pair[0], pair[1], now.Add(24*time.Hour)); err != nil || multiplier != 1 {
			t.Fatalf("expired couple %v multiplier=%d err=%v, want 1", pair, multiplier, err)
		}
	}
}

func TestCompetitiveDisplayIncludesSceneExperienceWithoutMutatingSettlement(t *testing.T) {
	battle, err := match.NewCompetitiveBattleWithRuleConfig(1, 11, 1, []match.CompetitiveParticipant{
		{PlayerID: 1, RoleID: 1, TeamID: 1},
		{PlayerID: 2, RoleID: 2, TeamID: 2},
	}, match.CompetitiveRuleConfig{InitialSceneItems: map[uint32]uint32{
		uint32(sceneelement.Experience20): 1,
	}})
	if err != nil {
		t.Fatal(err)
	}
	setCompetitiveElapsedForTest(t, battle, 60_000)
	setCompetitiveElapsedForTest(t, battle, 60_000)
	if recorded, recordErr := battle.RecordNativeSceneReward(1, 100, uint32(sceneelement.Experience20), 20, 40); recordErr != nil || !recorded {
		t.Fatalf("record scene experience = %t, %v", recorded, recordErr)
	}
	base := game.GameOverData{GameMode: game.SettlementGameModeCompetitive, Results: []game.GameResultData{
		{PlayerID: 1, Result: game.GameResultWin, Point: 50, Fields: []game.GameResultField{{}, {}, {Score: 50}}},
		{PlayerID: 2, Result: game.GameResultLoss, Point: 25, Fields: []game.GameResultField{{}, {}, {Score: 25}}},
	}}
	projected := competitiveGameOverDisplayProjection(base, battle)
	if got := projected.Results[0].Point; got != 70 {
		t.Fatalf("displayed winner points = %d, want 70", got)
	}
	if got := projected.Results[0].Fields[game.GameResultRewardFieldIndex].Score; got != 70 {
		t.Fatalf("displayed reward row = %d, want 70", got)
	}
	if got := projected.Results[1].Point; got != 25 {
		t.Fatalf("non-collector displayed points = %d, want 25", got)
	}
	if base.Results[0].Point != 50 || base.Results[0].Fields[game.GameResultRewardFieldIndex].Score != 50 {
		t.Fatalf("authoritative settlement was mutated: %+v", base.Results[0])
	}
}

func TestDelayedBossGameOverRefreshesPickupScoreBeforeSending(t *testing.T) {
	battle, err := match.NewCompetitiveBattleWithRuleConfig(1, 11, 1, []match.CompetitiveParticipant{
		{PlayerID: 1, RoleID: 1, TeamID: 1},
		{PlayerID: 2, RoleID: 2, TeamID: 2},
	}, match.CompetitiveRuleConfig{InitialSceneItems: map[uint32]uint32{
		uint32(sceneelement.Experience50): 1,
	}})
	if err != nil {
		t.Fatal(err)
	}
	setCompetitiveElapsedForTest(t, battle, 60_000)
	base := game.GameOverData{GameMode: game.SettlementGameModeCompetitive, Results: []game.GameResultData{{
		PlayerID: 1, Result: game.GameResultWin, Point: 50, Fields: []game.GameResultField{{}, {}, {Score: 50}},
	}}}
	template := testLocalRoutedPacketWithPayload(t, game.StartGameCommand, 3, 0xffff, 1, 1_000_001, nil)
	early, err := game.BuildLocalGameOverPushForRecipient(template, 1, 77, competitiveGameOverDisplayProjection(base, battle))
	if err != nil {
		t.Fatal(err)
	}
	if recorded, err := battle.RecordNativeSceneReward(1, 100, uint32(sceneelement.Experience50), 20, 40); err != nil || !recorded {
		t.Fatalf("late Boss pickup = %t, %v", recorded, err)
	}
	server := &Server{logWriter: io.Discard}
	refreshed := server.refreshDelayedBossGameOver(tcpSequenceDelivery{
		startFollowUp: early, startFollowUpDelay: competitiveBossVictoryConclusionDelay,
		competitiveRoomSettlement: &competitiveRoomSettlementCommit{GameOver: base, Battle: battle, BossVictory: true},
	})
	packet, err := game.InspectLocalPacket(refreshed)
	if err != nil {
		t.Fatal(err)
	}
	notification, err := game.ParseNotifyGameEventPayload(packet.Payload)
	if err != nil {
		t.Fatal(err)
	}
	settlement, err := game.ParseGameOverData(notification.Body)
	if err != nil {
		t.Fatal(err)
	}
	if notification.GameDataSequence != 77 || settlement.Results[0].Point != 100 ||
		settlement.Results[0].Fields[game.GameResultRewardFieldIndex].Score != 100 {
		t.Fatalf("refreshed Boss GAME_OVER = %+v / %+v", notification, settlement)
	}
	if base.Results[0].Point != 50 {
		t.Fatalf("refresh mutated authoritative settlement: %+v", base)
	}
}
