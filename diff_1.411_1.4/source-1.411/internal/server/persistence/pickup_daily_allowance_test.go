package persistence

import (
	"path/filepath"
	"qqtang/internal/protocol/game"
	"testing"
	"time"
)

func TestPickupDailyAllowanceDoesNotConfuseLifetimeCapOrReserveCoins(t *testing.T) {
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "quota.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	profile := game.DefaultPlayerProfile()
	profile.GameInfo.Point = game.MaxPlayerExperience
	if err = store.Save(t.Context(), 123, profile); err != nil {
		t.Fatal(err)
	}
	award := CompetitiveExperienceAward{At: time.Date(2026, 10, 22, 12, 0, 0, 0, rankingLocation), Bucket: CompetitiveExperienceBucketOrdinary, Limit: 100}
	if okay, err := store.HasCompetitiveExperienceAllowance(t.Context(), 123, award); err != nil || !okay {
		t.Fatalf("lifetime cap became a daily cap: %v %v", okay, err)
	}
	award.Limit = 0
	if okay, err := store.HasCompetitiveExperienceAllowance(t.Context(), 123, award); err != nil || okay {
		t.Fatalf("explicit zero daily budget: %v %v", okay, err)
	}
	award.Bucket = CompetitiveExperienceBucketFeatured
	award.Uncapped = true
	if okay, err := store.HasCompetitiveExperienceAllowance(t.Context(), 123, award); err != nil || !okay {
		t.Fatalf("explicit uncapped budget: %v %v", okay, err)
	}
	for i := 0; i < 3; i++ {
		if got, err := store.DailyMoneyEarned(t.Context(), 123, "2026-10-22"); err != nil || got != 0 {
			t.Fatalf("read reserved coins: %d %v", got, err)
		}
	}
	if got, err := store.ReserveDailyMoney(t.Context(), 123, "2026-10-22", 101, 100); err != nil || got != 100 {
		t.Fatal(got, err)
	}
	if got, err := store.DailyMoneyEarned(t.Context(), 123, "2026-10-22"); err != nil || got != 100 {
		t.Fatal(got, err)
	}
}
