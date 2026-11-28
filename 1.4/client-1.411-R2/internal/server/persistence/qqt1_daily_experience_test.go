package persistence

import (
	"errors"
	"strings"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
)

func TestQQT1UncappedDailyAwardsRemainDurableIsolatedAndLifetimeCapped(t *testing.T) {
	store := newRankingTestStore(t)
	saveRankingTestProfile(t, store, 1, 0, 0)
	at := time.Date(2026, 10, 8, 12, 0, 0, 0, rankingLocation)
	daily := CompetitiveExperienceAward{At: at, Bucket: CompetitiveExperienceBucketFeatured, Uncapped: true}
	ordinary := CompetitiveExperienceAward{At: at, Bucket: CompetitiveExperienceBucketOrdinary, Limit: 7}
	workbookXPGrant(t, store, 1, 1, 1000000, daily)
	profile := workbookXPGrant(t, store, 1, 2, 2000000, daily)
	if profile.GameInfo.Point != 3000000 || workbookXPUsed(t, store, 1, daily) != 3000000 {
		t.Fatalf("daily exemption lost XP or its audit ledger: %+v", profile.GameInfo)
	}
	if amount, err := store.PreviewCompetitiveExperienceAward(t.Context(), 1, 10, ordinary); err != nil || amount != 7 {
		t.Fatalf("unlimited daily XP consumed ordinary allowance: %d %v", amount, err)
	}
	profile.GameInfo.Point += 100
	err := workbookXPSave(t, store, map[uint32]game.PlayerProfile{1: profile}, nil, map[uint32]uint32{1: 2}, strings.Repeat("a", 32), map[uint32]CompetitiveExperienceAward{1: daily})
	if !errors.Is(err, ErrMatchSettlementAlreadyApplied) {
		t.Fatalf("unlimited daily bypassed durable replay guard: %v", err)
	}
	closed := daily
	closed.Uncapped = false
	if amount, err := store.PreviewCompetitiveExperienceAward(t.Context(), 1, 10, closed); err != nil || amount != 0 {
		t.Fatalf("zero limit alone became unlimited: %d %v", amount, err)
	}
	invalid := daily
	invalid.Bucket = CompetitiveExperienceBucketOrdinary
	if _, err := store.PreviewCompetitiveExperienceAward(t.Context(), 1, 10, invalid); err == nil {
		t.Fatal("ordinary award acquired the daily exemption")
	}
	saveRankingTestProfile(t, store, 2, game.MaxPlayerExperience-3, 0)
	limited := workbookXPGrant(t, store, 2, 3, 1000000, daily)
	if limited.GameInfo.Point != game.MaxPlayerExperience || workbookXPUsed(t, store, 2, daily) != 3 {
		t.Fatal("daily exemption bypassed the lifetime cap")
	}
}

func TestQQT1BossFrozenAwardKeepsLegacyCapAndAtomicBaseAllowance(t *testing.T) {
	store := newRankingTestStore(t)
	saveRankingTestProfile(t, store, 1, 0, 0)
	at := time.Date(2026, 10, 8, 23, 59, 0, 0, rankingLocation)
	boss := CompetitiveExperienceAward{At: at, Bucket: CompetitiveExperienceBucketBoss, Limit: 20, BossBasePoints: 5, BossBaseLimit: 50}
	store.SetCompetitiveDailyExperienceLimit(func() uint32 { t.Error("Boss award reread live GM quota"); return 1 })
	for i := 0; i < 2; i++ {
		if amount, err := store.PreviewCompetitiveExperienceAward(t.Context(), 1, 1000, boss); err != nil || amount != 20 {
			t.Fatalf("Boss preview: %d %v", amount, err)
		}
	}
	if used, err := store.DailyPointsEarned(t.Context(), 1, "2026-10-08"); err != nil || used != 0 {
		t.Fatalf("preview consumed base allowance: %d %v", used, err)
	}
	if _, err := store.db.Exec(`CREATE TRIGGER qqt1_boss_fail BEFORE UPDATE ON local_players BEGIN SELECT RAISE(ABORT,'QQT1 rollback'); END`); err != nil {
		t.Fatal(err)
	}
	profile, err := store.Load(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	profile.GameInfo.Point = 1000
	err = workbookXPSave(t, store, map[uint32]game.PlayerProfile{1: profile}, nil, map[uint32]uint32{1: 1}, strings.Repeat("a", 32), map[uint32]CompetitiveExperienceAward{1: boss})
	if err == nil {
		t.Fatal("injected persistence failure succeeded")
	}
	if used, err := store.DailyPointsEarned(t.Context(), 1, "2026-10-08"); err != nil || used != 0 {
		t.Fatalf("rollback consumed base allowance: %d %v", used, err)
	}
	if _, err := store.db.Exec(`DROP TRIGGER qqt1_boss_fail`); err != nil {
		t.Fatal(err)
	}
	profile = workbookXPGrant(t, store, 1, 1, 1000, boss)
	if profile.GameInfo.Point != 20 {
		t.Fatalf("daily Boss escaped legacy final cap: %d", profile.GameInfo.Point)
	}
	if used, err := store.DailyPointsEarned(t.Context(), 1, "2026-10-08"); err != nil || used != 5 {
		t.Fatalf("committed base allowance: %d %v", used, err)
	}
	boss.Uncapped = true
	if _, err := store.PreviewCompetitiveExperienceAward(t.Context(), 1, 10, boss); err == nil {
		t.Fatal("daily Boss gained the non-Boss exemption")
	}
}
