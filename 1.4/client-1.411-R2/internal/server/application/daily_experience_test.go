package application

import (
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestFinalDailyExperienceConcurrentReceiptsAndUnrestrictedAdventure(t *testing.T) {
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	var limit atomic.Uint32
	limit.Store(100_000)
	store.SetCompetitiveDailyExperienceLimit(limit.Load)
	initial := game.DefaultPlayerProfile()
	initial.GameInfo.ExtPoint = 4_000_000_000
	if err := store.Save(t.Context(), 1, initial); err != nil {
		t.Fatal(err)
	}
	service, err := NewPlayerService(store, nil)
	if err != nil {
		t.Fatal(err)
	}
	run := func(offset uint32) uint64 {
		t.Helper()
		var sum atomic.Uint64
		var wg sync.WaitGroup
		for i := uint32(1); i <= 40; i++ {
			wg.Go(func() {
				_, receipt, err := service.ApplyCompetitiveSettlement(t.Context(), 1, initial, CompetitiveSettlement{
					Result: game.GameResultWin, Points: 5000, PetRound: PetRoundSettlement{GameID: offset + i},
				})
				if err != nil {
					t.Error(err)
					return
				}
				if receipt.CurrentPoints-receipt.PreviousPoints != int64(receipt.AppliedPoints) || receipt.AppliedPoints > 10000 {
					t.Errorf("receipt not actual committed increase: %+v", receipt)
				}
				sum.Add(uint64(receipt.AppliedPoints))
			})
		}
		wg.Wait()
		return sum.Load()
	}
	if got := run(0); got != 100_000 {
		t.Fatalf("concurrent 1x final EXP %d", got)
	}
	limit.Store(250_000)
	if got := run(40); got != 150_000 {
		t.Fatalf("concurrent live 2.5x remaining EXP %d", got)
	}
	profile, err := store.Load(t.Context(), 1)
	if err != nil || profile.GameInfo.Point != 250_000 || profile.GameInfo.WinNum != 80 || profile.GameInfo.ExtPoint != 4_000_000_000 {
		t.Fatalf("quota touched outcomes/courage %+v %v", profile.GameInfo, err)
	}
	if _, receipt, err := service.ApplyCompetitiveSettlement(t.Context(), 1, profile, CompetitiveSettlement{
		Result: game.GameResultWin, Points: 5000, PetRound: PetRoundSettlement{GameID: 1},
	}); err != nil || receipt.AppliedPoints != 0 {
		t.Fatalf("replayed reward credited %+v %v", receipt, err)
	}
	updated, _, err := service.ApplyAdventureSettlement(t.Context(), 1, profile, AdventureSettlement{
		Result: game.GameResultWin, AdventurePoints: 1_000_000, PetRound: PetRoundSettlement{GameID: 999},
	})
	if err != nil || updated.GameInfo.Point != 250_000 || updated.GameInfo.ExtPoint != 4_001_000_000 {
		t.Fatalf("adventure limited by competitive daily quota %+v %v", updated.GameInfo, err)
	}
}
