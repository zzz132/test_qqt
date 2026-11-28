package application

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func c29MarriageFixture(t *testing.T, count int) (*PlayerService, *persistence.PlayerStore, string, persistence.Marriage) {
	t.Helper()
	service, store, path := adventureRewardFixture(t, count)
	for uin := uint32(1); uin <= uint32(count); uin++ {
		profile, err := store.Load(t.Context(), uin)
		if err != nil {
			t.Fatal(err)
		}
		profile.PlayerID = uint16(uin)
		profile.Nickname = "C29"
		profile.Gender = 0
		profile.Inventory = nil
		if uin == 1 {
			profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(persistence.MarriageProposalItemID, 1)}
		}
		if uin == 2 {
			profile.Gender = 1
		}
		if err := store.Save(t.Context(), uin, profile); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.CreateMarriageProposal(t.Context(), 1, 2, "C29"); err != nil {
		t.Fatal(err)
	}
	marriage, err := store.AnswerMarriageProposal(t.Context(), 2, 1, true)
	if err != nil {
		t.Fatal(err)
	}
	return service, store, path, marriage
}

func c29PendingMarriage(t *testing.T, store *persistence.PlayerStore, want int) []persistence.AdventureMarriageReward {
	t.Helper()
	jobs, err := store.PendingAdventureMarriageRewards(t.Context(), time.Now().Add(time.Minute), 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) != want {
		t.Fatalf("pending marriage jobs = %+v, want %d", jobs, want)
	}
	return jobs
}

func c29MarriageLoyalty(t *testing.T, store *persistence.PlayerStore, want uint32) {
	t.Helper()
	for _, uin := range []uint32{1, 2} {
		marriage, err := store.LoadMarriage(t.Context(), uin)
		if err != nil || marriage.Loyalty != want {
			t.Fatalf("UIN %d marriage = %+v, %v; want shared loyalty %d", uin, marriage, err, want)
		}
	}
}

func c29DrainMarriage(t *testing.T, service *PlayerService, want int) {
	t.Helper()
	count, err := service.ProcessAdventureMarriageRewards(t.Context(), time.Now().Add(time.Minute), 100)
	if err != nil || count != want {
		t.Fatalf("drained marriage jobs = %d, %v; want %d", count, err, want)
	}
}

func TestC29AdventureFinalExpandsDepartedSpouseIntoMarriageAward(t *testing.T) {
	service, store, _, _ := c29MarriageFixture(t, 2)
	if err := service.RegisterAdventureParticipants(t.Context(), []persistence.AdventureReward{{UIN: 1, GameID: 7}, {UIN: 2, GameID: 7}}); err != nil {
		t.Fatal(err)
	}
	departure := finalAdventure(2, 7, 50, 40000, 11000, false)
	departure.Settlement.Reward.Final = false
	departure.Settlement.CollectedItems = map[uint32]uint32{99: 1}
	if _, err := service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{departure}); err != nil {
		t.Fatal(err)
	}
	c29PendingMarriage(t, store, 0)
	live := finalAdventure(1, 7, 100, 40000, 11000, true)
	expanded, err := service.expandAdventureFinalSettlement(t.Context(), []AdventureSettlementRequest{live})
	if err != nil || len(expanded) != 2 || expanded[1].UIN != 2 || !expanded[1].Settlement.Reward.Final || expanded[1].Settlement.Result != game.GameResultLoss {
		t.Fatalf("final expansion dropped or changed departed spouse: %+v, %v", expanded, err)
	}
	results, err := service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{live})
	if err != nil || len(results) != 2 {
		t.Fatalf("final party settlement = %+v, %v", results, err)
	}
	job := c29PendingMarriage(t, store, 1)[0]
	if job.GameID != 7 || job.RunNonce != service.rewardRunNonce || job.Delta != 2 {
		t.Fatalf("departed spouse win/loss award = %+v, want one captured delta of 2", job)
	}
	c29MarriageLoyalty(t, store, 0)
	c29DrainMarriage(t, service, 1)
	c29MarriageLoyalty(t, store, 2)
	item, found, err := store.InventoryItem(t.Context(), 2, 99)
	if err != nil || !found || item.NumOfItem != 1 {
		t.Fatalf("departed spouse loot duplicated or lost: %+v, %v", item, err)
	}
}

func TestC29AdventureAllOfflineFinalizationAwardsCoupleOnce(t *testing.T) {
	for _, test := range []struct {
		name          string
		first, second bool
		want          uint32
	}{{"both_loss", false, false, 1}, {"mixed", true, false, 2}, {"both_win", true, true, 3}} {
		t.Run(test.name, func(t *testing.T) {
			service, store, _, _ := c29MarriageFixture(t, 2)
			if err := service.RegisterAdventureParticipants(t.Context(), []persistence.AdventureReward{{UIN: 1, GameID: 7}, {UIN: 2, GameID: 7}}); err != nil {
				t.Fatal(err)
			}
			for index, won := range []bool{test.first, test.second} {
				departure := finalAdventure(uint32(index+1), 7, 100, 40000, 11000, won)
				departure.Settlement.Reward.Final = false
				if _, err := service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{departure}); err != nil {
					t.Fatal(err)
				}
			}
			c29PendingMarriage(t, store, 0)
			results, err := service.FinalizeDeferredAdventureRewards(t.Context(), 7, 40000, 11000)
			if err != nil || len(results) != 2 {
				t.Fatalf("all-offline final result = %+v, %v", results, err)
			}
			if job := c29PendingMarriage(t, store, 1)[0]; job.Delta != test.want {
				t.Fatalf("offline couple snapshot = %+v, want delta %d", job, test.want)
			}
			c29DrainMarriage(t, service, 1)
			c29MarriageLoyalty(t, store, test.want)
			if results, err := service.FinalizeDeferredAdventureRewards(t.Context(), 7, 40000, 11000); err != nil || len(results) != 0 {
				t.Fatalf("all-offline replay = %+v, %v", results, err)
			}
			c29DrainMarriage(t, service, 0)
			c29MarriageLoyalty(t, store, test.want)
		})
	}
}

func TestC29AdventureSpouseAbsentFromFinalPartyGetsNoAward(t *testing.T) {
	service, store, _, _ := c29MarriageFixture(t, 3)
	requests := []AdventureSettlementRequest{finalAdventure(1, 7, 100, 40000, 11000, true), finalAdventure(3, 7, 100, 40000, 11000, true)}
	if _, err := service.ApplyAdventureSettlements(t.Context(), requests); err != nil {
		t.Fatal(err)
	}
	c29PendingMarriage(t, store, 0)
	c29DrainMarriage(t, service, 0)
	c29MarriageLoyalty(t, store, 0)
}

func TestC29AdventureDuplicateFinalsDoNotDuplicateMarriageJob(t *testing.T) {
	service, store, _, _ := c29MarriageFixture(t, 2)
	requests := []AdventureSettlementRequest{finalAdventure(1, 7, 100, 40000, 11000, true), finalAdventure(2, 7, 100, 40000, 11000, true)}
	if _, err := service.ApplyAdventureSettlements(t.Context(), requests); err != nil {
		t.Fatal(err)
	}
	original := c29PendingMarriage(t, store, 1)[0]
	requests[0], requests[1] = requests[1], requests[0]
	if _, err := service.ApplyAdventureSettlements(t.Context(), requests); err != nil {
		t.Fatal(err)
	}
	if replay := c29PendingMarriage(t, store, 1)[0]; replay.RunNonce != original.RunNonce || replay.GameID != original.GameID || replay.MarriageID != original.MarriageID || replay.Delta != original.Delta {
		t.Fatalf("duplicate final changed job identity or amount: before %+v after %+v", original, replay)
	}
	c29DrainMarriage(t, service, 1)
	if _, err := service.ApplyAdventureSettlements(t.Context(), requests); err != nil {
		t.Fatal(err)
	}
	c29PendingMarriage(t, store, 0)
	c29DrainMarriage(t, service, 0)
	c29MarriageLoyalty(t, store, 3)
	for _, uin := range []uint32{1, 2} {
		profile, err := store.Load(t.Context(), uin)
		if err != nil || profile.GameInfo.ExtPoint != 100200 {
			t.Fatalf("duplicate final changed courage: UIN %d %+v, %v", uin, profile.GameInfo, err)
		}
	}
}

func TestC29AdventureQueuedMarriageKeepsCommittedBonusSnapshot(t *testing.T) {
	service, store, path, _ := c29MarriageFixture(t, 2)
	for _, id := range []uint16{9021, 9026, 4061} {
		if err := store.SetInventoryItem(t.Context(), 1, game.NewPermanentItemInfo(id, 1)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.EquipMarriageRing(t.Context(), 1, 9026); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.ActivateTimedEffect(t.Context(), 1, persistence.TimedEffectLoveCard, 4061, time.Now(), 24*time.Hour); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// Seed a known existing daily aggregate, so a later snapshot change cannot
	// accidentally be interpreted as a fresh bonus for this old reward.
	for _, uin := range []uint32{1, 2} {
		if _, err := store.PetCodexDailySnapshotAt(t.Context(), uin, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.ExecContext(t.Context(), `UPDATE player_pet_codex_daily SET intimacy_bps=5000 WHERE uin=1`); err != nil {
		t.Fatal(err)
	}
	requests := []AdventureSettlementRequest{finalAdventure(1, 7, 100, 40000, 11000, true), finalAdventure(2, 7, 100, 40000, 11000, true)}
	if _, err := service.ApplyAdventureSettlements(t.Context(), requests); err != nil {
		t.Fatal(err)
	}
	job := c29PendingMarriage(t, store, 1)[0]
	// Win 3 * love card 2, then raw codex 50% / 5 = 10%, with a fractional remainder.
	if job.Delta != 6 {
		t.Fatalf("committed marriage bonus snapshot = %+v, want delta 6", job)
	}
	if _, err := store.EquipMarriageRing(t.Context(), 1, 9021); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(t.Context(), `DELETE FROM player_timed_effects WHERE effect_kind='love_card'; UPDATE player_pet_codex_daily SET intimacy_bps=0`); err != nil {
		t.Fatal(err)
	}
	// A fresh service deliberately has a different process nonce. It must
	// still recover the old committed job, without recalculating its bonuses.
	restarted, err := NewPlayerService(store, nil)
	if err != nil {
		t.Fatal(err)
	}
	if restarted.rewardRunNonce == service.rewardRunNonce {
		t.Fatal("fixture failed to create a distinct process reward identity")
	}
	c29DrainMarriage(t, restarted, 1)
	c29MarriageLoyalty(t, store, 6)
	for index := range requests {
		requests[index].Settlement.Reward.GameID = 8
		requests[index].Settlement.PetRound.GameID = 8
	}
	if _, err := restarted.ApplyAdventureSettlements(t.Context(), requests); err != nil {
		t.Fatal(err)
	}
	if fresh := c29PendingMarriage(t, store, 1)[0]; fresh.Delta != 3 {
		t.Fatalf("later match did not use the changed card/codex bonuses: %+v", fresh)
	}
	c29DrainMarriage(t, restarted, 1)
	c29MarriageLoyalty(t, store, 9)
}

// Synchronize the two readers before either takes an account lock. Only the
// existing service lock serializes delivery; no SQLite writer contention is
// intentionally created by this fixture.
type c29BarrierMarriageRepository struct {
	*persistence.PlayerStore
	arrived chan struct{}
	release chan struct{}
}

func (repository *c29BarrierMarriageRepository) PendingAdventureMarriageRewards(ctx context.Context, at time.Time, limit int) ([]persistence.AdventureMarriageReward, error) {
	jobs, err := repository.PlayerStore.PendingAdventureMarriageRewards(ctx, at, limit)
	if err != nil {
		return nil, err
	}
	select {
	case repository.arrived <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	select {
	case <-repository.release:
		return jobs, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func TestC29AdventureConcurrentDeliveryOfSameSnapshotIsOnceOnly(t *testing.T) {
	service, store, _, _ := c29MarriageFixture(t, 2)
	if _, err := service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{finalAdventure(1, 7, 100, 40000, 11000, true), finalAdventure(2, 7, 100, 40000, 11000, true)}); err != nil {
		t.Fatal(err)
	}
	repository := &c29BarrierMarriageRepository{PlayerStore: store, arrived: make(chan struct{}, 2), release: make(chan struct{})}
	service.repository = repository
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	done := make(chan error, 2)
	for range 2 {
		go func() {
			_, err := service.ProcessAdventureMarriageRewards(ctx, time.Now().Add(time.Minute), 32)
			done <- err
		}()
	}
	for range 2 {
		select {
		case <-repository.arrived:
		case <-ctx.Done():
			t.Fatal("concurrent readers did not both capture the pending job")
		}
	}
	close(repository.release)
	for range 2 {
		select {
		case err := <-done:
			if err != nil && !errors.Is(err, ErrAdventureMarriagePlayerBusy) {
				t.Fatal(err)
			}
		case <-ctx.Done():
			t.Fatal("concurrent delivery did not finish under account serialization")
		}
	}
	c29MarriageLoyalty(t, store, 3)
	c29PendingMarriage(t, store, 0)
}

func TestC29AdventureDeliveryDeadlineReleasesFirstSpouseLock(t *testing.T) {
	for _, drain := range []bool{false, true} {
		name := "process"
		if drain {
			name = "drain"
		}
		t.Run(name, func(t *testing.T) {
			service, store, _, _ := c29MarriageFixture(t, 2)
			if _, err := service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{finalAdventure(1, 7, 100, 40000, 11000, true), finalAdventure(2, 7, 100, 40000, 11000, true)}); err != nil {
				t.Fatal(err)
			}
			unlock := service.lockPlayer(2)
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			started := time.Now()
			var err error
			if drain {
				_, err = service.DrainAdventureMarriageRewards(ctx, 32)
			} else {
				_, err = service.ProcessAdventureMarriageRewards(ctx, time.Now(), 32)
			}
			cancel()
			unlock()
			if !errors.Is(err, ErrAdventureMarriagePlayerBusy) || time.Since(started) > 500*time.Millisecond {
				t.Fatalf("held spouse lock did not defer promptly: elapsed=%v, err=%v", time.Since(started), err)
			}
			c29MarriageLoyalty(t, store, 0)
			readyAt := time.Now().Add(time.Minute)
			if drain {
				readyAt = time.Now().Add(48 * time.Hour)
			}
			jobs, pendingErr := store.PendingAdventureMarriageRewards(t.Context(), readyAt, 32)
			if pendingErr != nil || len(jobs) != 1 {
				t.Fatalf("busy delivery lost pending job: %+v, %v", jobs, pendingErr)
			}
			pending := jobs[0]
			if pending.Attempts != 0 || pending.State != "pending" {
				t.Fatalf("ordinary account contention consumed delivery failure budget: %+v", pending)
			}
			// An already-expired context still stops delivery before any work;
			// immediate TryLock must not override request cancellation.
			expired, expireCancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
			if drain {
				_, err = service.DrainAdventureMarriageRewards(expired, 32)
			} else {
				_, err = service.ProcessAdventureMarriageRewards(expired, time.Now().Add(time.Minute), 32)
			}
			expireCancel()
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("delivery ignored expired context: %v", err)
			}
			// Shutdown drain deliberately moves busy rows beyond its selection
			// cutoff. Startup recovery re-enables them without spending attempts.
			if drain {
				if err := store.RecoverAdventureMarriageRewards(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			// Retry with a bounded context proves that busy spouse 2 did not
			// leak spouse 1's lock when the first delivery yielded.
			retryCtx, retryCancel := context.WithTimeout(t.Context(), time.Second)
			defer retryCancel()
			if count, err := service.ProcessAdventureMarriageRewards(retryCtx, time.Now().Add(time.Minute), 32); err != nil || count != 1 {
				t.Fatalf("deferred delivery leaked the first account lock: count=%d, err=%v", count, err)
			}
			c29MarriageLoyalty(t, store, 3)
		})
	}
}

func TestC29AdventureMissingOfflineEscrowCannotEnqueueMarriage(t *testing.T) {
	service, store, _, _ := c29MarriageFixture(t, 2)
	if err := service.RegisterAdventureParticipants(t.Context(), []persistence.AdventureReward{{UIN: 1, GameID: 7}, {UIN: 2, GameID: 7}}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{finalAdventure(1, 7, 100, 40000, 11000, true)}); err == nil {
		t.Fatal("final with an unready offline spouse was accepted")
	}
	if _, err := service.FinalizeDeferredAdventureRewards(t.Context(), 7, 40000, 11000); err == nil {
		t.Fatal("all-offline final with missing escrow was accepted")
	}
	c29PendingMarriage(t, store, 0)
	c29DrainMarriage(t, service, 0)
	c29MarriageLoyalty(t, store, 0)
	for _, uin := range []uint32{1, 2} {
		profile, err := store.Load(t.Context(), uin)
		if err != nil || profile.GameInfo.ExtPoint != 100000 {
			t.Fatalf("rejected final changed UIN %d balance: %+v, %v", uin, profile.GameInfo, err)
		}
	}
}
