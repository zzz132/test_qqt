package persistence

import (
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
)

func workbookXPAward(at time.Time, bucket string, limit uint32) CompetitiveExperienceAward {
	return CompetitiveExperienceAward{At: at, Bucket: bucket, Limit: limit}
}

// Tests of the transaction boundary provide the current revision explicitly.
// Application tests separately force stale projections between load and save.
func workbookXPSave(t *testing.T, store *PlayerStore, profiles map[uint32]game.PlayerProfile, growth map[uint32]PetGrowth, stages map[uint32]uint32, nonce string, awards map[uint32]CompetitiveExperienceAward) error {
	t.Helper()
	revisions := make(map[uint32]uint64, len(profiles))
	for uin := range profiles {
		_, revision, err := store.LoadCompetitiveSettlementProfile(t.Context(), uin)
		if err != nil {
			return err
		}
		revisions[uin] = revision
	}
	_, err := store.SaveCompetitiveMatchProfilesWithPetGrowth(t.Context(), profiles, growth, stages, nonce, awards, revisions)
	return err
}

func workbookXPGrant(t *testing.T, store *PlayerStore, uin, event, requested uint32, award CompetitiveExperienceAward) game.PlayerProfile {
	t.Helper()
	profile, err := store.Load(t.Context(), uin)
	if err != nil {
		t.Fatal(err)
	}
	profile.GameInfo, _ = game.ApplyCompetitiveExperience(profile.GameInfo, requested)
	profile.GameInfo.WinNum++
	profile.GameInfo, _ = game.ApplyGameMoneyReward(profile.GameInfo, 7)
	if err = workbookXPSave(t, store, map[uint32]game.PlayerProfile{uin: profile}, nil,
		map[uint32]uint32{uin: event}, strings.Repeat("a", 32), map[uint32]CompetitiveExperienceAward{uin: award}); err != nil {
		t.Fatal(err)
	}
	profile, err = store.Load(t.Context(), uin)
	if err != nil {
		t.Fatal(err)
	}
	return profile
}

func workbookXPUsed(t *testing.T, store *PlayerStore, uin uint32, award CompetitiveExperienceAward) uint32 {
	t.Helper()
	var points uint32
	if err := store.db.QueryRow(`SELECT COALESCE((SELECT points FROM player_competitive_experience_buckets WHERE uin=? AND day=? AND bucket=?),0)`,
		uin, award.At.In(rankingLocation).Format("2006-01-02"), award.Bucket).Scan(&points); err != nil {
		t.Fatal(err)
	}
	return points
}

func TestWorkbookXPBucketsIndependentFinalQuota(t *testing.T) {
	store := newRankingTestStore(t)
	store.SetCompetitiveDailyExperienceLimit(func() uint32 {
		t.Error("snapshotted non-Boss award read legacy live policy")
		return 1
	})
	initial := saveRankingTestProfile(t, store, 1, 0, 0)
	initial.GameInfo.Money = 100
	if err := store.Save(t.Context(), 1, initial); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 10, 8, 2, 0, 0, 0, time.UTC)
	ordinary := workbookXPAward(at, CompetitiveExperienceBucketOrdinary, 200_000)
	featured := workbookXPAward(at, CompetitiveExperienceBucketFeatured, 400_000)
	if _, err := store.db.Exec(`INSERT INTO player_daily_increases(uin,day,points,courage) VALUES(1,'2026-10-08',9000000,0)`); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if allowed, err := store.PreviewCompetitiveExperienceAward(t.Context(), 1, 900_000, ordinary); err != nil || allowed != 200_000 {
			t.Fatalf("preview consumed a bucket or used the legacy quota: %d %v", allowed, err)
		}
	}
	first := workbookXPGrant(t, store, 1, 1, 250_000, ordinary)
	if first.GameInfo.Point != 200_000 || first.GameInfo.WinNum != initial.GameInfo.WinNum+1 || first.GameInfo.Money != initial.GameInfo.Money+7 {
		t.Fatalf("ordinary final quota changed unrelated rewards: %+v", first.GameInfo)
	}
	if allowed, err := store.PreviewCompetitiveExperienceAward(t.Context(), 1, 50_000, featured); err != nil || allowed != 50_000 {
		t.Fatalf("ordinary exhausted featured bucket: %d %v", allowed, err)
	}
	workbookXPGrant(t, store, 1, 2, 300_000, featured)
	last := workbookXPGrant(t, store, 1, 3, 200_000, featured)
	if last.GameInfo.Point != 600_000 || workbookXPUsed(t, store, 1, ordinary) != 200_000 || workbookXPUsed(t, store, 1, featured) != 400_000 {
		t.Fatalf("independent final-XP buckets not enforced: %+v", last.GameInfo)
	}
	for _, award := range []CompetitiveExperienceAward{ordinary, featured} {
		if allowed, err := store.PreviewCompetitiveExperienceAward(t.Context(), 1, 1, award); err != nil || allowed != 0 {
			t.Fatalf("exhausted bucket preview: %d %v", allowed, err)
		}
	}
	// Only the explicit policy snapshot changes the cap; lowering it never
	// subtracts XP, and a raised cap makes just its newly available portion usable.
	raised := ordinary
	raised.Limit = 300_000
	if allowed, err := store.PreviewCompetitiveExperienceAward(t.Context(), 1, 200_000, raised); err != nil || allowed != 100_000 {
		t.Fatalf("snapshot limit was not used: %d %v", allowed, err)
	}
	closed := ordinary
	closed.Limit = 0
	if allowed, err := store.PreviewCompetitiveExperienceAward(t.Context(), 1, 200_000, closed); err != nil || allowed != 0 {
		t.Fatalf("zero budget became unlimited: %d %v", allowed, err)
	}
	if got := workbookXPGrant(t, store, 1, 4, 100_000, closed); got.GameInfo.Point != 600_000 || got.GameInfo.WinNum != initial.GameInfo.WinNum+4 {
		t.Fatalf("zero budget changed XP or lost non-XP settlement: %+v", got.GameInfo)
	}
}

func TestWorkbookXPBucketDebitsActualLifetimeClippedXP(t *testing.T) {
	store := newRankingTestStore(t)
	saveRankingTestProfile(t, store, 1, game.MaxPlayerExperience-9, 0)
	award := workbookXPAward(time.Now(), CompetitiveExperienceBucketOrdinary, 200_000)
	if allowed, err := store.PreviewCompetitiveExperienceAward(t.Context(), 1, 500_000, award); err != nil || allowed != 9 {
		t.Fatalf("lifetime preview cap: %d %v", allowed, err)
	}
	profile := workbookXPGrant(t, store, 1, 1, 500_000, award)
	if profile.GameInfo.Point != game.MaxPlayerExperience || workbookXPUsed(t, store, 1, award) != 9 {
		t.Fatalf("bucket debited requested rather than committed XP: %+v", profile.GameInfo)
	}
	workbookXPGrant(t, store, 1, 2, 500_000, award)
	if got := workbookXPUsed(t, store, 1, award); got != 9 {
		t.Fatalf("lifetime-capped reward consumed quota: %d", got)
	}
}

func TestWorkbookXPBucketFailureAtomicityAndRetry(t *testing.T) {
	store := newRankingTestStore(t)
	profiles := make(map[uint32]game.PlayerProfile)
	awards := make(map[uint32]CompetitiveExperienceAward)
	stages := map[uint32]uint32{1: 91, 2: 91}
	award := workbookXPAward(time.Now(), CompetitiveExperienceBucketOrdinary, 200_000)
	for _, uin := range []uint32{1, 2} {
		profile := saveRankingTestProfile(t, store, uin, 0, 0)
		profile.GameInfo.Point = 250_000
		profile.GameInfo.WinNum++
		profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(20052, 1)}
		profiles[uin], awards[uin] = profile, award
	}
	if _, err := store.db.Exec(`CREATE TRIGGER workbook_xp_failure BEFORE INSERT ON player_inventory WHEN NEW.uin=2 BEGIN SELECT RAISE(ABORT,'fixture failure'); END`); err != nil {
		t.Fatal(err)
	}
	nonce := strings.Repeat("b", 32)
	if err := workbookXPSave(t, store, profiles, nil, stages, nonce, awards); err == nil {
		t.Fatal("injected later-player failure succeeded")
	}
	for _, uin := range []uint32{1, 2} {
		profile, err := store.Load(t.Context(), uin)
		if err != nil || profile.GameInfo.Point != 0 || len(profile.Inventory) != 0 || workbookXPUsed(t, store, uin, award) != 0 {
			t.Fatalf("room rollback lost atomicity for %d: %+v %v", uin, profile, err)
		}
	}
	var events, increases uint32
	if err := store.db.QueryRow(`SELECT COUNT(*) FROM player_match_reward_events`).Scan(&events); err != nil || events != 0 {
		t.Fatalf("failed transaction claimed event: %d %v", events, err)
	}
	if err := store.db.QueryRow(`SELECT COALESCE(SUM(points),0) FROM player_daily_increases`).Scan(&increases); err != nil || increases != 0 {
		t.Fatalf("failed transaction credited ranking: %d %v", increases, err)
	}
	if _, err := store.db.Exec(`DROP TRIGGER workbook_xp_failure`); err != nil {
		t.Fatal(err)
	}
	if err := workbookXPSave(t, store, profiles, nil, stages, nonce, awards); err != nil {
		t.Fatal(err)
	}
	for _, uin := range []uint32{1, 2} {
		profile, err := store.Load(t.Context(), uin)
		if err != nil || profile.GameInfo.Point != 200_000 || len(profile.Inventory) != 1 || workbookXPUsed(t, store, uin, award) != 200_000 {
			t.Fatalf("retry did not settle atomically for %d: %+v %v", uin, profile, err)
		}
	}
	if err := workbookXPSave(t, store, profiles, nil, stages, nonce, awards); !errors.Is(err, ErrMatchSettlementAlreadyApplied) {
		t.Fatalf("successful retry replayed: %v", err)
	}
}

func TestWorkbookXPBucketMidnightReopenAndCrossDayReplay(t *testing.T) {
	path := filepath.Join(t.TempDir(), "players.sqlite")
	store, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	saveRankingTestProfile(t, store, 1, 0, 0)
	before := workbookXPAward(time.Date(2026, 10, 5, 15, 59, 59, 999_000_000, time.UTC), CompetitiveExperienceBucketOrdinary, 200)
	after := before
	after.At = time.Date(2026, 10, 5, 16, 0, 0, 0, time.UTC)
	workbookXPGrant(t, store, 1, 10, 150, before)
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	for _, test := range []struct {
		award CompetitiveExperienceAward
		want  uint32
	}{{before, 50}, {after, 200}} {
		if got, err := store.PreviewCompetitiveExperienceAward(t.Context(), 1, 300, test.award); err != nil || got != test.want {
			t.Fatalf("Beijing day/reopen quota: got %d want %d, %v", got, test.want, err)
		}
	}
	profile := workbookXPGrant(t, store, 1, 11, 300, after)
	if profile.GameInfo.Point != 350 || workbookXPUsed(t, store, 1, before) != 150 || workbookXPUsed(t, store, 1, after) != 200 {
		t.Fatalf("day rollover failed: %+v", profile.GameInfo)
	}
	for _, replay := range []CompetitiveExperienceAward{before, after, workbookXPAward(after.At, CompetitiveExperienceBucketFeatured, 400)} {
		profile.GameInfo.Point += 100
		err := workbookXPSave(t, store, map[uint32]game.PlayerProfile{1: profile}, nil,
			map[uint32]uint32{1: 10}, strings.Repeat("a", 32), map[uint32]CompetitiveExperienceAward{1: replay})
		if !errors.Is(err, ErrMatchSettlementAlreadyApplied) {
			t.Fatalf("reopen/day/bucket change bypassed durable replay protection: %v", err)
		}
	}
	var oldDay, newDay uint32
	if err := store.db.QueryRow(`SELECT points FROM player_daily_increases WHERE uin=1 AND day='2026-10-05'`).Scan(&oldDay); err != nil || oldDay != 150 {
		t.Fatalf("ranking did not use snapshot day: %d %v", oldDay, err)
	}
	if err := store.db.QueryRow(`SELECT points FROM player_daily_increases WHERE uin=1 AND day='2026-10-06'`).Scan(&newDay); err != nil || newDay != 200 {
		t.Fatalf("next-day ranking did not use snapshot: %d %v", newDay, err)
	}
}

func TestWorkbookXPBucketConcurrentCommitsAndReplays(t *testing.T) {
	store := newRankingTestStore(t)
	profile := saveRankingTestProfile(t, store, 1, 0, 0)
	profile.GameInfo.Point = 200_000
	award := workbookXPAward(time.Now(), CompetitiveExperienceBucketOrdinary, 100_000)
	const workers = 24
	errorsCh := make(chan error, workers)
	var group sync.WaitGroup
	for event := uint32(1); event <= workers; event++ {
		group.Add(1)
		go func(event uint32) {
			defer group.Done()
			for {
				err := workbookXPSave(t, store, map[uint32]game.PlayerProfile{1: profile}, nil,
					map[uint32]uint32{1: event}, strings.Repeat("c", 32), map[uint32]CompetitiveExperienceAward{1: award})
				if errors.Is(err, ErrCompetitiveSettlementStale) && t.Context().Err() == nil {
					continue
				}
				errorsCh <- err
				return
			}
		}(event)
	}
	group.Wait()
	close(errorsCh)
	for err := range errorsCh {
		if err != nil {
			t.Fatal(err)
		}
	}
	got, err := store.Load(t.Context(), 1)
	if err != nil || got.GameInfo.Point != 100_000 || workbookXPUsed(t, store, 1, award) != 100_000 {
		t.Fatalf("concurrent quota debit not exact: %+v %v", got.GameInfo, err)
	}
	var events uint32
	if err := store.db.QueryRow(`SELECT COUNT(*) FROM player_match_reward_events`).Scan(&events); err != nil || events != workers {
		t.Fatalf("capped awards failed to claim their events: %d %v", events, err)
	}
	if err := workbookXPSave(t, store, map[uint32]game.PlayerProfile{1: profile}, nil,
		map[uint32]uint32{1: 1}, strings.Repeat("c", 32), map[uint32]CompetitiveExperienceAward{1: award}); !errors.Is(err, ErrMatchSettlementAlreadyApplied) {
		t.Fatalf("concurrent award replayed: %v", err)
	}
}

func TestWorkbookXPBucketRejectsInvalidSnapshotsAndUnkeyedAwards(t *testing.T) {
	store := newRankingTestStore(t)
	profile := saveRankingTestProfile(t, store, 1, 0, 0)
	profile.GameInfo.Point = 100
	valid := workbookXPAward(time.Now(), CompetitiveExperienceBucketOrdinary, 200)
	for _, bucket := range []string{"", "boss", "Ordinary", "featured-mode-1"} {
		bad := valid
		bad.Bucket = bucket
		if _, err := store.PreviewCompetitiveExperienceAward(t.Context(), 1, 100, bad); err == nil {
			t.Fatalf("invalid bucket %q was previewed", bucket)
		}
		if err := workbookXPSave(t, store, map[uint32]game.PlayerProfile{1: profile}, nil,
			map[uint32]uint32{1: 1}, strings.Repeat("a", 32), map[uint32]CompetitiveExperienceAward{1: bad}); err == nil {
			t.Fatalf("invalid bucket %q was committed", bucket)
		}
	}
	badTime := valid
	badTime.At = time.Time{}
	if _, err := store.PreviewCompetitiveExperienceAward(t.Context(), 1, 100, badTime); err == nil {
		t.Fatal("zero snapshot time was previewed")
	}
	for _, test := range []struct {
		stages map[uint32]uint32
		awards map[uint32]CompetitiveExperienceAward
	}{{nil, map[uint32]CompetitiveExperienceAward{1: valid}},
		{map[uint32]uint32{1: 1}, map[uint32]CompetitiveExperienceAward{1: badTime}},
		{map[uint32]uint32{1: 1}, map[uint32]CompetitiveExperienceAward{2: valid}}} {
		if err := workbookXPSave(t, store, map[uint32]game.PlayerProfile{1: profile}, nil,
			test.stages, strings.Repeat("a", 32), test.awards); err == nil {
			t.Fatal("invalid or unkeyed award succeeded")
		}
	}
	if _, err := store.db.Exec(`INSERT INTO player_competitive_experience_buckets(uin,day,bucket,points) VALUES(1,'2026-10-08','boss',1)`); err == nil {
		t.Fatal("database allowed an unknown bucket")
	}
	// Every rejected request must leave both the event and allowance reusable.
	if got := workbookXPGrant(t, store, 1, 1, 100, valid); got.GameInfo.Point != 100 || workbookXPUsed(t, store, 1, valid) != 100 {
		t.Fatal("rejected snapshot consumed event or quota")
	}
}

func TestWorkbookXPLegacyPathsDoNotConsumeBuckets(t *testing.T) {
	store := newRankingTestStore(t)
	store.SetCompetitiveDailyExperienceLimit(func() uint32 { return 1_000 })
	profile := saveRankingTestProfile(t, store, 1, 0, 0)
	profile.GameInfo.Point = 400
	if err := store.SaveMatchProfilesWithPetGrowth(t.Context(), map[uint32]game.PlayerProfile{1: profile}, nil,
		map[uint32]uint32{1: 1}, strings.Repeat("d", 32)); err != nil {
		t.Fatal(err)
	}
	if err := store.ApplyChatIdleReward(t.Context(), 1, 300, 50); err != nil {
		t.Fatal(err)
	}
	day := time.Now().In(rankingLocation).Format("2006-01-02")
	if _, err := store.EnsureDailyTasks(t.Context(), 1, day, []TaskSeed{{TaskID: 1, ProgressSlots: 1}}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.UpdateDailyTasks(t.Context(), 1, day, func(rows []TaskRecord) error { rows[0].State = TaskStateCompleted; return nil }); err != nil {
		t.Fatal(err)
	}
	got, err := store.ClaimTask(t.Context(), 1, day, 1, TaskReward{Points: 1_000})
	if err != nil || got.GameInfo.Point != 1_000 || got.GameInfo.ExtPoint != 50 {
		t.Fatalf("legacy match/chat/task quota changed: %+v %v", got.GameInfo, err)
	}
	got.GameInfo.ExtPoint += 100
	if err := store.SaveMatchProfilesWithPetGrowth(t.Context(), map[uint32]game.PlayerProfile{1: got}, nil,
		map[uint32]uint32{1: 2}, strings.Repeat("d", 32)); err != nil {
		t.Fatal(err)
	}
	for _, bucket := range []string{CompetitiveExperienceBucketOrdinary, CompetitiveExperienceBucketFeatured} {
		award := workbookXPAward(time.Now(), bucket, 200_000)
		if workbookXPUsed(t, store, 1, award) != 0 {
			t.Fatal("legacy rewards consumed a non-Boss bucket")
		}
		if allowed, err := store.PreviewCompetitiveExperienceAward(t.Context(), 1, 300_000, award); err != nil || allowed != 200_000 {
			t.Fatalf("legacy exhaustion limited a non-Boss bucket: %d %v", allowed, err)
		}
	}
}

func TestWorkbookXPRevisionRejectsProfileInventoryAndPetChanges(t *testing.T) {
	for _, mutation := range []string{"money", "inventory", "pet"} {
		t.Run(mutation, func(t *testing.T) {
			store := newRankingTestStore(t)
			saveRankingTestProfile(t, store, 1, 0, 0)
			pet, err := store.GrantPet(t.Context(), 1, 25001, "pet")
			if err != nil {
				t.Fatal(err)
			}
			before, revision, err := store.LoadCompetitiveSettlementProfile(t.Context(), 1)
			if err != nil {
				t.Fatal(err)
			}
			projected := before
			projected.GameInfo.Point = 100
			switch mutation {
			case "money":
				// Models any atomic Money-only writer, including future C12
				// pet-card sale integration, without touching that candidate.
				before.GameInfo.Money--
				err = store.Save(t.Context(), 1, before)
			case "inventory":
				err = store.SetInventoryItem(t.Context(), 1, game.NewPermanentItemInfo(20052, 1))
			case "pet":
				_, err = store.SetPetActive(t.Context(), 1, pet.PetID, true)
			}
			if err != nil {
				t.Fatal(err)
			}
			award := workbookXPAward(time.Now(), CompetitiveExperienceBucketOrdinary, 200)
			awards, stages := map[uint32]CompetitiveExperienceAward{1: award}, map[uint32]uint32{1: 1}
			nonce := strings.Repeat("e", 32)
			if _, err := store.SaveCompetitiveMatchProfilesWithPetGrowth(t.Context(), map[uint32]game.PlayerProfile{1: projected}, nil,
				stages, nonce, awards, map[uint32]uint64{1: revision}); !errors.Is(err, ErrCompetitiveSettlementStale) {
				t.Fatalf("stale %s projection was accepted: %v", mutation, err)
			}
			current, nextRevision, err := store.LoadCompetitiveSettlementProfile(t.Context(), 1)
			if err != nil || current.GameInfo.Point != 0 || nextRevision <= revision || workbookXPUsed(t, store, 1, award) != 0 {
				t.Fatalf("stale rejection changed state or lost revision: %+v revision=%d %v", current, nextRevision, err)
			}
			var events uint32
			if err := store.db.QueryRow(`SELECT COUNT(*) FROM player_match_reward_events`).Scan(&events); err != nil || events != 0 {
				t.Fatalf("stale projection consumed its event: %d %v", events, err)
			}
			current.GameInfo.Point = 100
			applied, err := store.SaveCompetitiveMatchProfilesWithPetGrowth(t.Context(), map[uint32]game.PlayerProfile{1: current}, nil,
				stages, nonce, awards, map[uint32]uint64{1: nextRevision})
			if err != nil || applied[1] != 100 {
				t.Fatalf("fresh retry lost event or exact XP: %+v %v", applied, err)
			}
		})
	}
}
