package application

import (
	"testing"
	"time"

	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func baseRankingTotals(t *testing.T, store *persistence.PlayerStore) map[uint32]persistence.BaseRankingChange {
	t.Helper()
	rankings, err := store.PlayerRankings(t.Context(), time.Now().Add(time.Second), 100)
	if err != nil {
		t.Fatal(err)
	}
	result := make(map[uint32]persistence.BaseRankingChange)
	for _, hour := range rankings.Hourly {
		for _, entry := range hour.Points {
			value := result[entry.UIN]
			value.Points += entry.Change
			result[entry.UIN] = value
		}
		for _, entry := range hour.Courage {
			value := result[entry.UIN]
			value.Courage += entry.Change
			result[entry.UIN] = value
		}
	}
	return result
}

func TestBaseRankingsIgnoreBonusesButKeepActualAwardsAndReplayProtection(t *testing.T) {
	service, store, _ := adventureRewardFixture(t, 2)
	base := uint32(100)
	competitive := []CompetitiveSettlementRequest{
		{UIN: 1, Settlement: CompetitiveSettlement{PetRound: PetRoundSettlement{GameID: 31}, Result: game.GameResultWin, Points: 120, RankingBasePoints: &base}},
		{UIN: 2, Settlement: CompetitiveSettlement{PetRound: PetRoundSettlement{GameID: 31}, Result: game.GameResultWin, Points: 600, RankingBasePoints: &base}},
	}
	for i := 0; i < 2; i++ {
		if _, err := service.ApplyCompetitiveSettlements(t.Context(), competitive); err != nil {
			t.Fatal(err)
		}
	}
	first, second := finalAdventure(1, 32, 150, 600001, 11000, true), finalAdventure(2, 32, 900, 600001, 11000, true)
	first.Settlement.Reward.RankingBaseCourage, second.Settlement.Reward.RankingBaseCourage = &base, &base
	for i := 0; i < 2; i++ {
		if _, err := service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{first, second}); err != nil {
			t.Fatal(err)
		}
	}
	chatBase := persistence.BaseRankingChange{Points: 3, Courage: 3}
	if _, err := service.GrantChatIdleReward(t.Context(), 1, 30, 60, chatBase); err != nil {
		t.Fatal(err)
	}
	if _, err := service.GrantChatIdleReward(t.Context(), 2, 3, 3, chatBase); err != nil {
		t.Fatal(err)
	}
	totals := baseRankingTotals(t, store)
	if len(totals) != 2 {
		t.Fatalf("missing base rankings: %+v", totals)
	}
	for uin, value := range totals {
		if value.Points != 103 || value.Courage != 103 {
			t.Fatalf("account %d earned inflated base points: %+v", uin, value)
		}
	}
	a, err := store.Load(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	b, err := store.Load(t.Context(), 2)
	if err != nil {
		t.Fatal(err)
	}
	// No duration factor: 150*2+60 and 900*2+3, above the starting 100,000.
	if a.GameInfo.Point != 100270 || b.GameInfo.Point != 101203 || a.GameInfo.ExtPoint != 100360 || b.GameInfo.ExtPoint != 101803 {
		t.Fatalf("actual bonuses changed: %+v / %+v", a.GameInfo, b.GameInfo)
	}
}

func TestDeferredAdventureKeepsUnboostedCourageUntilFinalSettlement(t *testing.T) {
	service, store, _ := adventureRewardFixture(t, 1)
	request := finalAdventure(1, 51, 600, 600001, 11000, true)
	base := uint32(100)
	request.Settlement.Reward.Final = false
	request.Settlement.Reward.RankingBaseCourage = &base
	if _, err := service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{request}); err != nil {
		t.Fatal(err)
	}
	if baseRankingTotals(t, store)[1].Courage != 0 {
		t.Fatal("deferred reward entered the ranking too early")
	}
	pending, err := store.PendingAdventureRewards(t.Context(), service.rewardRunNonce, 51)
	if err != nil || len(pending) != 1 || pending[0].RankingBaseCourage == nil || *pending[0].RankingBaseCourage != 100 {
		t.Fatalf("pending base courage lost: %+v %v", pending, err)
	}
	for i := 0; i < 2; i++ {
		if _, err := service.FinalizeDeferredAdventureRewards(t.Context(), 51, 600001, 11000); err != nil {
			t.Fatal(err)
		}
	}
	if got := baseRankingTotals(t, store)[1].Courage; got != 100 {
		t.Fatalf("final base courage=%d, want 100 once", got)
	}
	profile, err := store.Load(t.Context(), 1)
	// The deferred 600 receives only the existing low-balance x2, once.
	if err != nil || profile.GameInfo.ExtPoint != 101200 {
		t.Fatalf("final actual courage=%d %v", profile.GameInfo.ExtPoint, err)
	}
}

func TestDeferredAdventureRankingBaseIsAnImmutableSnapshot(t *testing.T) {
	service, _, _ := adventureRewardFixture(t, 1)
	request := finalAdventure(1, 52, 600, 600001, 11000, true)
	base := uint32(100)
	request.Settlement.Reward.RankingBaseCourage = &base
	service.rememberDeferredAdventureRequest(request)
	base = 999
	value, found := service.adventureDeferred.Load(adventureDeferredKey{gameID: 52, uin: 1})
	if !found || *value.(AdventureSettlementRequest).Settlement.Reward.RankingBaseCourage != 100 {
		t.Fatal("external mutation changed pending base courage")
	}
}

func TestAdventureBaseRankingRetainsReductionsAndPenalties(t *testing.T) {
	base := uint32(100)
	info := game.GameInfo{ExtPoint: 100000}
	for _, test := range []struct {
		elapsed, experiencePenalty, couragePenalty uint32
		want                                       int64
	}{
		{600001, 0, 0, 100}, {35000, 0, 0, 30}, {30000, 1, 0, -100}, {30000, 1, 30, -3000},
	} {
		settlement := AdventureSettlement{AdventurePoints: 900, Reward: &persistence.AdventureReward{Final: true, WholeElapsedMS: test.elapsed, RankingBaseCourage: &base, ExperienceMultiplier: test.experiencePenalty, CourageMultiplier: test.couragePenalty}}
		if got := adventureBaseRankingChange(info, settlement).Courage; got != test.want {
			t.Fatalf("base change=%d, want %d for %+v", got, test.want, test)
		}
	}
}
