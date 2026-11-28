package application

import (
	"context"
	"path/filepath"
	"sync"
	"testing"

	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func competitiveMoneyAwardFixture(t *testing.T, balance uint32) (*PlayerService, uint32) {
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
	const uin uint32 = 1_000_001
	profile := game.DefaultPlayerProfile()
	profile.GameInfo.Money = balance
	if _, err := service.LoadOrCreate(t.Context(), uin, profile); err != nil {
		t.Fatal(err)
	}
	return service, uin
}

func TestCompetitiveSettlementReportsActualMoneyAward(t *testing.T) {
	for _, test := range []struct {
		name                       string
		before, requested, awarded uint32
	}{
		{"normal", 500, 120, 120},
		{"zero", 500, 0, 0},
		{"partially_capped", game.MaxGameMoney - 2, 120, 2},
		{"fully_capped", game.MaxGameMoney, 120, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			service, uin := competitiveMoneyAwardFixture(t, test.before)
			results, err := service.ApplyCompetitiveSettlements(t.Context(), []CompetitiveSettlementRequest{{
				UIN: uin, Settlement: CompetitiveSettlement{Result: game.GameResultWin, MoneyReward: test.requested},
			}})
			if err != nil {
				t.Fatal(err)
			}
			result := results[uin]
			if result.MoneyAwarded != test.awarded || result.Profile.GameInfo.Money != test.before+test.awarded {
				t.Fatalf("requested=%d result=%+v", test.requested, result)
			}
			stored, err := service.Load(t.Context(), uin)
			if err != nil || stored.GameInfo.Money != result.Profile.GameInfo.Money {
				t.Fatalf("credit differs from durable balance: %+v err=%v", stored.GameInfo, err)
			}
		})
	}
}

func TestCompetitiveSettlementMoneyRewardReplayReturnsZero(t *testing.T) {
	service, uin := competitiveMoneyAwardFixture(t, 500)
	request := []CompetitiveSettlementRequest{{UIN: uin, Settlement: CompetitiveSettlement{
		Result: game.GameResultWin, MoneyReward: 120, Points: 25,
		PetRound: PetRoundSettlement{GameID: 72, RewardEventID: 72},
	}}}
	first, err := service.ApplyCompetitiveSettlements(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	replay, err := service.ApplyCompetitiveSettlements(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	if first[uin].MoneyAwarded != 120 || replay[uin].MoneyAwarded != 0 ||
		replay[uin].Profile.GameInfo != first[uin].Profile.GameInfo {
		t.Fatalf("replay reported an uncommitted award: first=%+v replay=%+v", first[uin], replay[uin])
	}
	request[0].Settlement.PetRound.RewardEventID++
	next, err := service.ApplyCompetitiveSettlements(t.Context(), request)
	if err != nil || next[uin].MoneyAwarded != 120 || next[uin].Profile.GameInfo.Money != 740 {
		t.Fatalf("new event after replay: %+v err=%v", next[uin], err)
	}
}

func TestCompetitiveSettlementMoneyRewardConcurrentCredits(t *testing.T) {
	service, uin := competitiveMoneyAwardFixture(t, 500)
	const count = 12
	var workers sync.WaitGroup
	errors := make(chan error, count)
	awards := make(chan uint32, count)
	for index := range count {
		workers.Go(func() {
			results, err := service.ApplyCompetitiveSettlements(t.Context(), []CompetitiveSettlementRequest{{UIN: uin, Settlement: CompetitiveSettlement{
				Result: game.GameResultWin, MoneyReward: 10,
				PetRound: PetRoundSettlement{GameID: 80, RewardEventID: uint32(100 + index)},
			}}})
			errors <- err
			awards <- results[uin].MoneyAwarded
		})
	}
	workers.Wait()
	for range count {
		if err := <-errors; err != nil {
			t.Fatal(err)
		}
		if awarded := <-awards; awarded != 10 {
			t.Fatalf("another event contaminated this credit: %d", awarded)
		}
	}
	stored, err := service.Load(t.Context(), uin)
	if err != nil || stored.GameInfo.Money != 500+count*10 {
		t.Fatalf("lost concurrent credits: %+v err=%v", stored.GameInfo, err)
	}
}

func TestCompetitiveSettlementMoneyRewardFailureHasNoCredit(t *testing.T) {
	service, uin := competitiveMoneyAwardFixture(t, 500)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	results, err := service.ApplyCompetitiveSettlements(ctx, []CompetitiveSettlementRequest{{UIN: uin, Settlement: CompetitiveSettlement{
		Result: game.GameResultWin, MoneyReward: 120,
	}}})
	if err == nil || len(results) != 0 {
		t.Fatalf("failed settlement returned credit: %+v err=%v", results, err)
	}
	stored, err := service.Load(t.Context(), uin)
	if err != nil || stored.GameInfo.Money != 500 {
		t.Fatalf("failed settlement changed balance: %+v err=%v", stored.GameInfo, err)
	}
}
