package application

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func workbookXPApplicationFixture(t *testing.T, identities ...uint32) (*PlayerService, *persistence.PlayerStore) {
	t.Helper()
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	service, err := NewPlayerService(store, nil)
	if err != nil {
		t.Fatal(err)
	}
	for i, identity := range identities {
		profile := game.DefaultPlayerProfile()
		profile.Identity = identity
		profile.GameInfo.Money = 0
		if err := store.Save(t.Context(), uint32(i+1), profile); err != nil {
			t.Fatal(err)
		}
	}
	return service, store
}

func TestWorkbookXPApplicationSnapshotBucketsAndCommittedProgression(t *testing.T) {
	service, store := workbookXPApplicationFixture(t, 0, uint32(game.IdentityPurpleDiamond))
	store.SetCompetitiveDailyExperienceLimit(func() uint32 { return 1 })
	award := persistence.CompetitiveExperienceAward{At: time.Now(), Bucket: persistence.CompetitiveExperienceBucketOrdinary, Limit: 200_000}
	requests := []CompetitiveSettlementRequest{
		{UIN: 1, Settlement: CompetitiveSettlement{Result: game.GameResultWin, Points: 300_000, ExperienceAward: &award,
			MoneyReward: 7, PatternMode: game.PatternGameModeBun, PatternAward: 1, PetRound: PetRoundSettlement{GameID: 1}}},
		{UIN: 2, Settlement: CompetitiveSettlement{Result: game.GameResultWin, Points: 900_000, ExperienceAward: &award,
			MoneyReward: 7, PatternMode: game.PatternGameModeBun, PatternAward: 1, PetRound: PetRoundSettlement{GameID: 1}}},
	}
	results, err := service.ApplyCompetitiveSettlements(t.Context(), requests)
	if err != nil {
		t.Fatal(err)
	}
	for uin, result := range results {
		if result.Profile.GameInfo.Point != 200_000 || result.Progression.AppliedPoints != 200_000 || !result.Progression.Capped ||
			result.Progression.CurrentPoints != 200_000 || result.Profile.GameInfo.WinNum != 1 || result.Profile.GameInfo.Money != 7 {
			t.Fatalf("UIN %d final quota/progression or non-XP reward: %+v", uin, result)
		}
		if result.Progression.CurrentLevel != result.Profile.GameInfo.Degree {
			t.Fatal("returned progression differs from committed degree")
		}
	}
	featured := award
	featured.Bucket, featured.Limit = persistence.CompetitiveExperienceBucketFeatured, 400_000
	for i := range requests {
		requests[i].Settlement.ExperienceAward = &featured
		requests[i].Settlement.Points = 500_000
		requests[i].Settlement.PetRound.GameID = 2
	}
	results, err = service.ApplyCompetitiveSettlements(t.Context(), requests)
	if err != nil {
		t.Fatal(err)
	}
	for uin, result := range results {
		if result.Profile.GameInfo.Point != 600_000 || result.Progression.AppliedPoints != 400_000 || result.Profile.GameInfo.WinNum != 2 {
			t.Fatalf("featured quota was not independent for %d: %+v", uin, result)
		}
	}
	// Changing day or bucket cannot reopen an event already settled in the
	// same durable process namespace, even when another day's quota is empty.
	featured.At = featured.At.AddDate(0, 0, 1)
	featured.Bucket = persistence.CompetitiveExperienceBucketOrdinary
	replayed, err := service.ApplyCompetitiveSettlements(t.Context(), requests)
	if err != nil {
		t.Fatal(err)
	}
	for uin, result := range replayed {
		if result.Profile.GameInfo.Point != 600_000 || result.Progression.AppliedPoints != 0 || result.Progression.EarnedPoints != 0 || result.Profile.GameInfo.WinNum != 2 {
			t.Fatalf("cross-day replay returned an invented reward for %d: %+v", uin, result)
		}
	}
}

func TestWorkbookXPApplicationConcurrentAwardsUseFinalQuota(t *testing.T) {
	service, store := workbookXPApplicationFixture(t, 0)
	award := persistence.CompetitiveExperienceAward{At: time.Now(), Bucket: persistence.CompetitiveExperienceBucketOrdinary, Limit: 200_000}
	const workers = 32
	type outcome struct {
		applied uint32
		err     error
	}
	outcomes := make(chan outcome, workers)
	var group sync.WaitGroup
	for event := uint32(1); event <= workers; event++ {
		group.Add(1)
		go func(event uint32) {
			defer group.Done()
			results, err := service.ApplyCompetitiveSettlements(t.Context(), []CompetitiveSettlementRequest{{UIN: 1, Settlement: CompetitiveSettlement{
				Result: game.GameResultWin, Points: 17_000, ExperienceAward: &award, PetRound: PetRoundSettlement{GameID: event},
			}}})
			outcomes <- outcome{applied: results[1].Progression.AppliedPoints, err: err}
		}(event)
	}
	group.Wait()
	close(outcomes)
	var total uint32
	for result := range outcomes {
		if result.err != nil {
			t.Fatal(result.err)
		}
		total += result.applied
	}
	profile, err := store.Load(t.Context(), 1)
	if err != nil || total != 200_000 || profile.GameInfo.Point != 200_000 || profile.GameInfo.WinNum != workers {
		t.Fatalf("concurrent final awards were lost or overdrawn: total=%d profile=%+v error=%v", total, profile.GameInfo, err)
	}
	if allowed, err := store.PreviewCompetitiveExperienceAward(t.Context(), 1, 1, award); err != nil || allowed != 0 {
		t.Fatalf("final preview disagrees with committed quota: %d %v", allowed, err)
	}
}

func TestWorkbookXPApplicationPetFailureRollsBackQuotaAndEvent(t *testing.T) {
	service, store, _ := petGrowthFixture(t)
	award := persistence.CompetitiveExperienceAward{At: time.Now(), Bucket: persistence.CompetitiveExperienceBucketOrdinary, Limit: 40}
	request := []CompetitiveSettlementRequest{{UIN: 1, Settlement: CompetitiveSettlement{
		Result: game.GameResultWin, Points: 50, ExperienceAward: &award, PetRound: PetRoundSettlement{GameID: 10, ElapsedMS: 90_000},
	}}}
	if err := service.StartPetRound(t.Context(), 1, 10, time.Now().Add(-90*time.Second), []uint32{0, 0}, 10); err != nil {
		t.Fatal(err)
	}
	if _, err := service.ApplyCompetitiveSettlements(t.Context(), request); err == nil {
		t.Fatal("invalid pet thresholds settled the XP award")
	}
	if allowed, err := store.PreviewCompetitiveExperienceAward(t.Context(), 1, 100, award); err != nil || allowed != 40 {
		t.Fatalf("failed pet transaction consumed XP quota: %d %v", allowed, err)
	}
	if profile, err := store.Load(t.Context(), 1); err != nil || profile.GameInfo.Point != 0 || profile.GameInfo.WinNum != 0 {
		t.Fatalf("failed pet transaction saved rewards: %+v %v", profile, err)
	}
	if _, exists := service.petRounds.Load(uint32(1)); !exists {
		t.Fatal("failed transaction consumed pet round")
	}
	// Explicitly replace this intentionally invalid fixture. Starting the
	// same game twice is idempotent and must not mutate its saved thresholds.
	service.CancelPetRound(1)
	if err := service.StartPetRound(t.Context(), 1, 10, time.Now().Add(-90*time.Second), petGrowthThresholds, 10); err != nil {
		t.Fatal(err)
	}
	results, err := service.ApplyCompetitiveSettlements(t.Context(), request)
	if err != nil || results[1].Progression.AppliedPoints != 40 || results[1].Profile.GameInfo.Point != 40 {
		t.Fatalf("retry failed to reuse event/quota: %+v %v", results, err)
	}
	pets, err := store.ListPets(t.Context(), 1)
	if err != nil || len(pets) != 1 || pets[0].PetExperience != 9 {
		t.Fatalf("pet growth not committed with XP: %+v %v", pets, err)
	}
	replayed, err := service.ApplyCompetitiveSettlements(t.Context(), request)
	if err != nil || replayed[1].Progression.AppliedPoints != 0 || replayed[1].Profile.GameInfo.Point != 40 {
		t.Fatalf("retry replayed: %+v %v", replayed, err)
	}
	pets, err = store.ListPets(t.Context(), 1)
	if err != nil || pets[0].PetExperience != 9 {
		t.Fatalf("replay granted pet growth: %+v %v", pets, err)
	}
}

func TestWorkbookXPApplicationRejectsUnkeyedAward(t *testing.T) {
	service, store := workbookXPApplicationFixture(t, 0)
	award := persistence.CompetitiveExperienceAward{At: time.Now(), Bucket: persistence.CompetitiveExperienceBucketOrdinary, Limit: 200_000}
	request := []CompetitiveSettlementRequest{{UIN: 1, Settlement: CompetitiveSettlement{
		Result: game.GameResultWin, Points: 50, ExperienceAward: &award,
	}}}
	if _, err := service.ApplyCompetitiveSettlements(t.Context(), request); err == nil {
		t.Fatal("non-Boss award without replay key succeeded")
	}
	profile, err := store.Load(t.Context(), 1)
	if err != nil || profile.GameInfo.Point != 0 || profile.GameInfo.WinNum != 0 {
		t.Fatalf("unkeyed reward changed profile: %+v %v", profile, err)
	}
	// Legacy callers intentionally preserve their historical optional event ID.
	request[0].Settlement.ExperienceAward = nil
	results, err := service.ApplyCompetitiveSettlements(t.Context(), request)
	if err != nil || results[1].Profile.GameInfo.Point != 100 {
		t.Fatalf("legacy nil-snapshot compatibility changed: %+v %v", results, err)
	}
}

type workbookXPStaleLoadBarrier struct {
	*persistence.PlayerStore
	loaded  chan struct{}
	release chan struct{}
	once    sync.Once
}

func (repository *workbookXPStaleLoadBarrier) LoadCompetitiveSettlementProfile(ctx context.Context, uin uint32) (game.PlayerProfile, uint64, error) {
	profile, revision, err := repository.PlayerStore.LoadCompetitiveSettlementProfile(ctx, uin)
	repository.once.Do(func() {
		close(repository.loaded)
		<-repository.release
	})
	return profile, revision, err
}

func TestWorkbookXPIndependentServicesRetryStaleProjectionWithoutLosingRewards(t *testing.T) {
	other, store := workbookXPApplicationFixture(t, 0)
	barrier := &workbookXPStaleLoadBarrier{PlayerStore: store, loaded: make(chan struct{}), release: make(chan struct{})}
	service, err := NewPlayerService(barrier, nil)
	if err != nil {
		t.Fatal(err)
	}
	award := persistence.CompetitiveExperienceAward{At: time.Now(), Bucket: persistence.CompetitiveExperienceBucketOrdinary, Limit: 100}
	request := func(event, money uint32) []CompetitiveSettlementRequest {
		return []CompetitiveSettlementRequest{{UIN: 1, Settlement: CompetitiveSettlement{
			Result: game.GameResultWin, Points: 35, MoneyReward: money, CollectedItems: map[uint32]uint32{28047: 1},
			ExperienceAward: &award, PetRound: PetRoundSettlement{GameID: event},
		}}}
	}
	type outcome struct {
		results map[uint32]SettlementResult
		err     error
	}
	done := make(chan outcome, 1)
	go func() {
		results, err := service.ApplyCompetitiveSettlements(t.Context(), request(1, 11))
		done <- outcome{results, err}
	}()
	select {
	case <-barrier.loaded:
	case <-time.After(5 * time.Second):
		close(barrier.release)
		t.Fatal("first service did not capture its profile snapshot")
	}
	first, firstErr := other.ApplyCompetitiveSettlements(t.Context(), request(2, 7))
	close(barrier.release)
	second := <-done
	if firstErr != nil || second.err != nil || first[1].Progression.AppliedPoints != 70 || second.results[1].Progression.AppliedPoints != 30 {
		t.Fatalf("independent service awards lost/overcounted: first=%+v %v, second=%+v %v", first, firstErr, second.results, second.err)
	}
	profile, err := store.Load(t.Context(), 1)
	if err != nil || profile.GameInfo.Point != 100 || profile.GameInfo.WinNum != 2 || profile.GameInfo.Money != 18 || len(profile.Inventory) != 1 || profile.Inventory[0].NumOfItem != 2 {
		t.Fatalf("stale retry overwrote another service's rewards: %+v %v", profile, err)
	}
	if allowed, err := store.PreviewCompetitiveExperienceAward(t.Context(), 1, 1, award); err != nil || allowed != 0 {
		t.Fatalf("concurrent service quota is inconsistent: %d %v", allowed, err)
	}
}

type workbookXPCommitBarrier struct {
	*persistence.PlayerStore
	committed chan struct{}
	release   chan struct{}
	once      sync.Once
}

func (repository *workbookXPCommitBarrier) SaveCompetitiveMatchProfilesWithPetGrowth(ctx context.Context, profiles map[uint32]game.PlayerProfile, growth map[uint32]persistence.PetGrowth, stages map[uint32]uint32, nonce string, awards map[uint32]persistence.CompetitiveExperienceAward, revisions map[uint32]uint64, baseRankings ...map[uint32]persistence.BaseRankingChange) (map[uint32]uint32, error) {
	applied, err := repository.PlayerStore.SaveCompetitiveMatchProfilesWithPetGrowth(ctx, profiles, growth, stages, nonce, awards, revisions, baseRankings...)
	if err == nil {
		repository.once.Do(func() {
			close(repository.committed)
			<-repository.release
		})
	}
	return applied, err
}

func TestWorkbookXPIndependentCommitDoesNotInflateAnotherEventReceipt(t *testing.T) {
	other, store := workbookXPApplicationFixture(t, 0)
	barrier := &workbookXPCommitBarrier{PlayerStore: store, committed: make(chan struct{}), release: make(chan struct{})}
	service, err := NewPlayerService(barrier, nil)
	if err != nil {
		t.Fatal(err)
	}
	award := persistence.CompetitiveExperienceAward{At: time.Now(), Bucket: persistence.CompetitiveExperienceBucketOrdinary, Limit: 50}
	request := func(event, points uint32) []CompetitiveSettlementRequest {
		snapshot := award
		if event == 2 {
			snapshot.Bucket, snapshot.Limit = persistence.CompetitiveExperienceBucketFeatured, 200
		}
		return []CompetitiveSettlementRequest{{UIN: 1, Settlement: CompetitiveSettlement{
			Result: game.GameResultWin, Points: points, ExperienceAward: &snapshot, PetRound: PetRoundSettlement{GameID: event},
		}}}
	}
	type outcome struct {
		results map[uint32]SettlementResult
		err     error
	}
	done := make(chan outcome, 1)
	go func() {
		results, err := service.ApplyCompetitiveSettlements(t.Context(), request(1, 75))
		done <- outcome{results, err}
	}()
	select {
	case <-barrier.committed:
	case <-time.After(5 * time.Second):
		close(barrier.release)
		t.Fatal("first service did not commit")
	}
	second, secondErr := other.ApplyCompetitiveSettlements(t.Context(), request(2, 75))
	close(barrier.release)
	first := <-done
	if first.err != nil || secondErr != nil || first.results[1].Progression.AppliedPoints != 50 || second[1].Progression.AppliedPoints != 150 || first.results[1].Profile.GameInfo.Point != 200 {
		t.Fatalf("later reload inflated an earlier event: first=%+v %v second=%+v %v", first.results, first.err, second, secondErr)
	}
	// Progression balances use the main branch's signed representation. The
	// first receipt must still describe its own 50-point event, even though
	// its reloaded profile already contains the second event's 150 points.
	var firstPrevious, firstCurrent int64 = 0, 50
	var secondPrevious, secondCurrent int64 = 50, 200
	if first.results[1].Progression.PreviousPoints != firstPrevious || first.results[1].Progression.CurrentPoints != firstCurrent ||
		second[1].Progression.PreviousPoints != secondPrevious || second[1].Progression.CurrentPoints != secondCurrent {
		t.Fatalf("signed event balances differ from exact receipts: first=%+v second=%+v", first.results[1].Progression, second[1].Progression)
	}
}

type workbookXPAlwaysStale struct {
	*persistence.PlayerStore
	attempts int
}

func (repository *workbookXPAlwaysStale) SaveCompetitiveMatchProfilesWithPetGrowth(context.Context, map[uint32]game.PlayerProfile, map[uint32]persistence.PetGrowth, map[uint32]uint32, string, map[uint32]persistence.CompetitiveExperienceAward, map[uint32]uint64, ...map[uint32]persistence.BaseRankingChange) (map[uint32]uint32, error) {
	repository.attempts++
	return nil, persistence.ErrCompetitiveSettlementStale
}

func TestWorkbookXPStaleRetryExhaustionIsExplicitAndNonMutating(t *testing.T) {
	_, store := workbookXPApplicationFixture(t, 0)
	repository := &workbookXPAlwaysStale{PlayerStore: store}
	service, err := NewPlayerService(repository, nil)
	if err != nil {
		t.Fatal(err)
	}
	award := persistence.CompetitiveExperienceAward{At: time.Now(), Bucket: persistence.CompetitiveExperienceBucketOrdinary, Limit: 200}
	_, err = service.ApplyCompetitiveSettlements(t.Context(), []CompetitiveSettlementRequest{{UIN: 1, Settlement: CompetitiveSettlement{
		Result: game.GameResultWin, Points: 100, ExperienceAward: &award, PetRound: PetRoundSettlement{GameID: 1},
	}}})
	if !errors.Is(err, persistence.ErrCompetitiveSettlementStale) || repository.attempts != 8 {
		t.Fatalf("stale exhaustion was not explicit/bounded: attempts=%d err=%v", repository.attempts, err)
	}
	profile, err := store.Load(t.Context(), 1)
	if err != nil || profile.GameInfo.Point != 0 || profile.GameInfo.WinNum != 0 {
		t.Fatalf("failed retries committed a partial award: %+v %v", profile, err)
	}
}

type workbookXPPostCommitLoadFailure struct {
	*persistence.PlayerStore
	committed bool
	attempts  int
}

func (repository *workbookXPPostCommitLoadFailure) SaveCompetitiveMatchProfilesWithPetGrowth(ctx context.Context, profiles map[uint32]game.PlayerProfile, growth map[uint32]persistence.PetGrowth, stages map[uint32]uint32, nonce string, awards map[uint32]persistence.CompetitiveExperienceAward, revisions map[uint32]uint64, baseRankings ...map[uint32]persistence.BaseRankingChange) (map[uint32]uint32, error) {
	repository.attempts++
	applied, err := repository.PlayerStore.SaveCompetitiveMatchProfilesWithPetGrowth(ctx, profiles, growth, stages, nonce, awards, revisions, baseRankings...)
	repository.committed = err == nil
	return applied, err
}

func (repository *workbookXPPostCommitLoadFailure) Load(ctx context.Context, uin uint32) (game.PlayerProfile, error) {
	if repository.committed {
		return game.PlayerProfile{}, persistence.ErrCompetitiveSettlementStale
	}
	return repository.PlayerStore.Load(ctx, uin)
}

func TestWorkbookXPPostCommitReloadFailureDoesNotRetryAward(t *testing.T) {
	_, store := workbookXPApplicationFixture(t, 0)
	repository := &workbookXPPostCommitLoadFailure{PlayerStore: store}
	service, err := NewPlayerService(repository, nil)
	if err != nil {
		t.Fatal(err)
	}
	award := persistence.CompetitiveExperienceAward{At: time.Now(), Bucket: persistence.CompetitiveExperienceBucketOrdinary, Limit: 200}
	_, err = service.ApplyCompetitiveSettlements(t.Context(), []CompetitiveSettlementRequest{{UIN: 1, Settlement: CompetitiveSettlement{
		Result: game.GameResultWin, Points: 100, ExperienceAward: &award, PetRound: PetRoundSettlement{GameID: 1},
	}}})
	if err == nil || repository.attempts != 1 {
		t.Fatalf("post-commit failure retried a committed event: attempts=%d err=%v", repository.attempts, err)
	}
	profile, err := store.Load(t.Context(), 1)
	if err != nil || profile.GameInfo.Point != 200 || profile.GameInfo.WinNum != 1 {
		t.Fatalf("committed award lost or doubled: %+v %v", profile, err)
	}
}
