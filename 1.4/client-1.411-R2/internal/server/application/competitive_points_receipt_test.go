package application

import (
	"path/filepath"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
	"testing"
	"time"
)

func TestCompetitivePointsReceiptDailyCapReplayAndLifetime(t *testing.T) {
	for _, bucket := range []string{persistence.CompetitiveExperienceBucketOrdinary, persistence.CompetitiveExperienceBucketFeatured, persistence.CompetitiveExperienceBucketBoss, "legacy"} {
		t.Run(bucket, func(t *testing.T) {
			store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { store.Close() })
			store.SetCompetitiveDailyExperienceLimit(func() uint32 { return 150 })
			for _, uin := range []uint32{1, 2} {
				p := game.DefaultPlayerProfile()
				if uin == 2 {
					p.GameInfo.Point = game.MaxPlayerExperience - 5
				}
				if err := store.Save(t.Context(), uin, p); err != nil {
					t.Fatal(err)
				}
			}
			service, err := NewPlayerService(store, nil)
			if err != nil {
				t.Fatal(err)
			}
			var award *persistence.CompetitiveExperienceAward
			if bucket != "legacy" {
				award = &persistence.CompetitiveExperienceAward{At: time.Now(), Bucket: bucket, Limit: 150}
			}
			run := func(uin, id, points uint32) SettlementResult {
				t.Helper()
				results, err := service.ApplyCompetitiveSettlements(t.Context(), []CompetitiveSettlementRequest{{UIN: uin, Settlement: CompetitiveSettlement{Result: game.GameResultWin, Points: points, ExperienceAward: award, PetRound: PetRoundSettlement{GameID: id}}}})
				if err != nil {
					t.Fatal(err)
				}
				return results[uin]
			}
			for i, want := range []uint32{100, 50, 0} {
				r := run(1, uint32(i+1), 50)
				if r.Progression.AppliedPoints != want || r.DailyPointsCapped != (i > 0) || r.Replayed {
					t.Fatalf("round %d: %+v", i, r)
				}
				replay := run(1, uint32(i+1), 50)
				if !replay.Replayed || replay.DailyPointsCapped || replay.Progression.AppliedPoints != 0 {
					t.Fatalf("replay: %+v", replay)
				}
			}
			zero := run(1, 4, 0)
			if zero.DailyPointsCapped || zero.Replayed {
				t.Fatal("ordinary zero mislabeled")
			}
			lifetime := run(2, 5, 100)
			if lifetime.Progression.AppliedPoints != 5 || lifetime.DailyPointsCapped {
				t.Fatalf("lifetime mislabeled: %+v", lifetime)
			}
		})
	}
}
