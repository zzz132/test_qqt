package persistence

import (
	"path/filepath"
	"testing"
	"time"
)

func TestDailyModeQuotaDoesNotConsumeLegacyXPAndSurvivesRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "players.sqlite")
	store, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	store.SetCompetitiveDailyExperienceLimit(func() uint32 { return 100 })
	saveRankingTestProfile(t, store, 1, 0, 0)
	at := time.Date(2026, 10, 8, 2, 0, 0, 0, time.UTC)
	featured := workbookXPAward(at, CompetitiveExperienceBucketFeatured, 200)
	workbookXPGrant(t, store, 1, 1, 200, featured)
	if allowed, err := store.PreviewCompetitiveExperience(t.Context(), 1, 100, at); err != nil || allowed != 100 {
		t.Fatalf("featured XP consumed the independent legacy budget: %d %v", allowed, err)
	}
	workbookXPGrant(t, store, 1, 2, 80, workbookXPAward(at, CompetitiveExperienceBucketBoss, 100))
	if allowed, err := store.PreviewCompetitiveExperience(t.Context(), 1, 100, at); err != nil || allowed != 20 {
		t.Fatalf("legacy allowance did not debit exactly its own 80 XP: %d %v", allowed, err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	store.SetCompetitiveDailyExperienceLimit(func() uint32 { return 100 })
	if allowed, err := store.PreviewCompetitiveExperience(t.Context(), 1, 100, at); err != nil || allowed != 20 {
		t.Fatalf("restart reset independent allowances: %d %v", allowed, err)
	}
	if allowed, err := store.PreviewCompetitiveExperienceAward(t.Context(), 1, 1, featured); err != nil || allowed != 0 {
		t.Fatalf("legacy grant or restart refilled daily-mode allowance: %d %v", allowed, err)
	}
	featured.At = at.AddDate(0, 0, 1)
	if allowed, err := store.PreviewCompetitiveExperienceAward(t.Context(), 1, 500, featured); err != nil || allowed != 200 {
		t.Fatalf("new Beijing day did not get its independent 200 XP: %d %v", allowed, err)
	}
}
