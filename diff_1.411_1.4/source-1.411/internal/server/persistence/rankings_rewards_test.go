package persistence_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
	"qqtang/internal/server/application"
	"qqtang/internal/server/persistence"
)

// Follow actual application rewards: yesterday's board counts credited gains,
// while the hourly board counts base rewards without the progression bonus.
func TestPlayerRankingsIncludesActualIdleCompetitiveAndAdventureRewards(t *testing.T) {
	for _, tc := range []struct {
		name                             string
		points                           uint32
		courage                          int64
		competitiveAward, adventureAward uint32
	}{
		{"below_progression_thresholds", 10, 20, 200, 400},
		{"at_progression_thresholds", 1_000_000, 1_000_000_000, 100, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			service, err := application.NewPlayerService(store, nil)
			if err != nil {
				t.Fatal(err)
			}
			const uin = 1000001
			const idleAward = 24
			seed := game.DefaultPlayerProfile()
			seed.GameInfo.Point, seed.GameInfo.ExtPoint = tc.points, tc.courage
			if _, err = service.LoadOrCreate(ctx, uin, seed); err != nil {
				t.Fatal(err)
			}
			idle, err := service.GrantChatIdleReward(ctx, uin, idleAward, idleAward)
			if err != nil || idle.GameInfo.Point != tc.points+idleAward || idle.GameInfo.ExtPoint != tc.courage+idleAward {
				t.Fatalf("idle reward must stay undoubled: %+v err=%v", idle.GameInfo, err)
			}
			competitive := application.CompetitiveSettlement{
				Result: game.GameResultWin, Points: 100,
				PetRound: application.PetRoundSettlement{GameID: 101},
			}
			firstCompetitive, change, err := service.ApplyCompetitiveSettlement(ctx, uin, seed, competitive)
			if err != nil || change.AppliedPoints != tc.competitiveAward ||
				firstCompetitive.GameInfo.Point != tc.points+idleAward+tc.competitiveAward ||
				firstCompetitive.GameInfo.ExtPoint != idle.GameInfo.ExtPoint {
				t.Fatalf("first competitive award: %+v change=%+v err=%v", firstCompetitive.GameInfo, change, err)
			}
			replayed, change, err := service.ApplyCompetitiveSettlement(ctx, uin, seed, competitive)
			if err != nil || replayed.GameInfo != firstCompetitive.GameInfo || change != (game.ProgressionChange{}) {
				t.Fatalf("competitive replay changed balance/progression: %+v change=%+v err=%v", replayed.GameInfo, change, err)
			}
			adventure := application.AdventureSettlement{
				Result: game.GameResultWin, AdventurePoints: 200,
				PetRound: application.PetRoundSettlement{GameID: 102},
			}
			firstAdventure, change, err := service.ApplyAdventureSettlement(ctx, uin, seed, adventure)
			if err != nil || change.AppliedPoints != tc.adventureAward ||
				firstAdventure.GameInfo.ExtPoint != tc.courage+idleAward+int64(tc.adventureAward) ||
				firstAdventure.GameInfo.Point != firstCompetitive.GameInfo.Point {
				t.Fatalf("first adventure award: %+v change=%+v err=%v", firstAdventure.GameInfo, change, err)
			}
			replayed, change, err = service.ApplyAdventureSettlement(ctx, uin, seed, adventure)
			if err != nil || replayed.GameInfo != firstAdventure.GameInfo || change != (game.ProgressionChange{}) {
				t.Fatalf("adventure replay changed balance/progression: %+v change=%+v err=%v", replayed.GameInfo, change, err)
			}
			now := time.Now()
			result, err := store.PlayerRankings(ctx, now.AddDate(0, 0, 1), 100)
			if err != nil || len(result.YesterdayPoints) != 1 || len(result.YesterdayCourage) != 1 {
				t.Fatalf("daily reward board sizes: points=%d courage=%d err=%v", len(result.YesterdayPoints), len(result.YesterdayCourage), err)
			}
			points, courage := result.YesterdayPoints[0], result.YesterdayCourage[0]
			if points.UIN != uin || courage.UIN != uin ||
				points.Increase != uint64(idleAward+tc.competitiveAward) || courage.Increase != uint64(idleAward+tc.adventureAward) ||
				points.Points != firstAdventure.GameInfo.Point || courage.AdventurePoints != firstAdventure.GameInfo.ExtPoint {
				t.Fatalf("daily actual gains must include bonuses, exclude initial balances and replays: points=%+v courage=%+v", points, courage)
			}
			// Complete the current second's bucket, keeping all of this test's events
			// in the current 24-hour window rather than tomorrow's sliding window.
			recent, err := store.PlayerRankings(ctx, now.Add(time.Second), 100)
			if err != nil {
				t.Fatal(err)
			}
			var basePoints, baseCourage int64
			for _, hour := range recent.Hourly {
				for _, entry := range hour.Points {
					if entry.UIN == uin {
						basePoints += entry.Change
					}
				}
				for _, entry := range hour.Courage {
					if entry.UIN == uin {
						baseCourage += entry.Change
					}
				}
			}
			if recent.RecentRankingBasis != "base" || basePoints != 124 || baseCourage != 224 {
				t.Fatalf("hourly base rewards changed: points=%d courage=%d basis=%s", basePoints, baseCourage, recent.RecentRankingBasis)
			}
		})
	}
}
