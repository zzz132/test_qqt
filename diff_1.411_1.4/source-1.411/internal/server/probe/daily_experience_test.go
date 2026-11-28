package probe

import (
	"io"
	"net"
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/application"
	"qqtang/internal/server/gm"
	"qqtang/internal/server/persistence"
)

func TestFinalDailyExperienceLegacyBindingAndIndependentWorkbookQuota(t *testing.T) {
	settings := gm.NewSettingsStore("")
	server, err := New(Config{DatabasePath: filepath.Join(t.TempDir(), "players.sqlite"), GMSettings: settings,
		DailyPointRules: DailyPointRules{FullRatePoints: 9_999_999, AboveRatePercent: 100}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { server.Close() })
	server.logWriter = io.Discard
	// This test isolates final daily quotas. New installs default to the
	// 30-second anti-farm gate, whose boundary is covered separately.
	server.config.DailyPointRules.MinimumRoundSeconds = 0
	profile := game.DefaultPlayerProfile()
	if err := server.playerStore.Save(t.Context(), 1, profile); err != nil {
		t.Fatal(err)
	}
	if err := server.playerStore.ApplyChatIdleReward(t.Context(), 1, 500_000, 3); err != nil {
		t.Fatal(err)
	}
	profile, err = server.playerStore.Load(t.Context(), 1)
	if err != nil || profile.GameInfo.Point != 400_000 || profile.GameInfo.ExtPoint != 3 {
		t.Fatalf("constructor did not bind final cap %+v %v", profile.GameInfo, err)
	}
	current := settings.Snapshot()
	current.ExperienceMultiplier = 2
	if err := settings.Update(current); err != nil {
		t.Fatal(err)
	}
	if err := server.playerStore.ApplyChatIdleReward(t.Context(), 1, 399_990, 3); err != nil {
		t.Fatal(err)
	}
	profile, err = server.playerStore.Load(t.Context(), 1)
	if err != nil || profile.GameInfo.Point != 799_990 || profile.GameInfo.ExtPoint != 6 {
		t.Fatalf("live multiplier did not increase quota %+v %v", profile.GameInfo, err)
	}
	// Nil snapshots retain the historical shared cap, including live GM changes.
	_, legacyReceipt, err := server.playerService.ApplyCompetitiveSettlement(t.Context(), 1, profile, application.CompetitiveSettlement{
		Result: game.GameResultWin, Points: 5000, PetRound: application.PetRoundSettlement{GameID: 6},
	})
	if err != nil || legacyReceipt.AppliedPoints != 10 || legacyReceipt.CurrentPoints != 800_000 {
		t.Fatalf("legacy final commit differs from remaining quota %+v %v", legacyReceipt, err)
	}
	at := time.Date(2026, 10, 8, 12, 0, 0, 0, workbookExperienceLocation)
	award := persistence.CompetitiveExperienceAward{At: at, Bucket: persistence.CompetitiveExperienceBucketOrdinary, Limit: 200_000}
	server.playerStore.SetCompetitiveDailyExperienceLimit(func() uint32 {
		t.Error("snapshotted ordinary XP read the legacy live quota provider")
		return 1
	})
	// New ordinary usage is independent of the already exhausted legacy cap.
	seeded, err := server.playerService.ApplyCompetitiveSettlements(t.Context(), []application.CompetitiveSettlementRequest{{UIN: 1, Settlement: application.CompetitiveSettlement{
		Result: game.GameResultWin, Points: 99_995, ExperienceAward: &award, PetRound: application.PetRoundSettlement{GameID: 70},
	}}})
	if err != nil || seeded[1].Progression.AppliedPoints != 199_990 {
		t.Fatalf("new bucket inherited the post-cutover legacy usage %+v %v", seeded, err)
	}
	profile = seeded[1].Profile
	profile.PlayerID = 1
	profile.Identity = uint32(game.IdentityNetAdmin | game.IdentityPurpleDiamond)
	member := &connectionSession{UIN: 1, Profile: profile, RoomID: 1, CurrentGameID: 7}
	member.liveUIN.Store(1)
	member.liveRoomID.Store(1)
	member.livePlayerID.Store(1)
	server.liveSessions = map[net.Conn]*connectionSession{nil: member}
	server.mapCatalog = nil // This fixture selects ordinary policy, never a daily featured mode.
	battle := startWorkbookXPFixtureBattle(t, server, at, 7, 11, 1, []match.CompetitiveParticipant{
		{UIN: 1, PlayerID: 1, RoleID: 1, TeamID: 1}, {UIN: 2, PlayerID: 2, RoleID: 2, TeamID: 2},
	}, match.CompetitiveRuleConfig{})
	if policy, ok := battle.ExperiencePolicy(); !ok || policy.InitialHumans != 2 || policy.DailyLimit != award.Limit || policy.Featured {
		t.Fatalf("unexpected ordinary start policy %+v, %t", policy, ok)
	}
	data := game.GameOverData{GameMode: game.SettlementGameModeCompetitive, Results: []game.GameResultData{
		{PlayerID: 1, Result: game.GameResultWin, Point: 300, Fields: []game.GameResultField{{}, {}, {Score: 300}}},
	}}
	shown := server.competitiveDisplay(data, battle, 1)
	if shown.Results[0].Point != 10 || shown.Results[0].TotalFieldScore() != 10 || data.Results[0].Point != 300 {
		t.Fatalf("final display quota / original body %+v %+v", shown, data)
	}
	if allowed, err := server.playerStore.PreviewCompetitiveExperienceAward(t.Context(), 1, 50_000, award); err != nil || allowed != 10 {
		t.Fatalf("preview reserved the new bucket quota %d %v", allowed, err)
	}
	settlement, err := competitiveSettlementForPlayer(data, 1)
	if err != nil {
		t.Fatal(err)
	}
	server.applyCompetitiveEconomyRules(&settlement, battle)
	prepared, err := server.prepareCompetitiveRoomSettlement(member, settlement, 0)
	if err != nil {
		t.Fatal(err)
	}
	batch := []preparedCompetitiveRoomSettlement{prepared}
	if err := server.persistCompetitiveRoomSettlements(batch); err != nil {
		t.Fatal(err)
	}
	if receipt := batch[0].progression; receipt.AppliedPoints != 10 || receipt.CurrentPoints != 1_000_000 {
		t.Fatalf("new bucket final commit differs from display %+v", receipt)
	}
}
