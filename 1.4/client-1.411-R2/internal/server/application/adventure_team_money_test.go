package application

import (
	"database/sql"
	"testing"

	"qqtang/internal/server/persistence"
)

func teamMoney(requested, daily uint32) *persistence.MoneyAward {
	return &persistence.MoneyAward{Bucket: "adventure", Day: "2026-11-24", DailyLimit: daily, Requested: requested}
}

func teamMoneyFixture(t *testing.T, count int) (*PlayerService, *persistence.PlayerStore, string) {
	t.Helper()
	service, store, path := adventureRewardFixture(t, count)
	for u := uint32(1); u <= uint32(count); u++ {
		profile, err := store.Load(t.Context(), u)
		if err != nil {
			t.Fatal(err)
		}
		profile.GameInfo.Money = 0
		if err = store.Save(t.Context(), u, profile); err != nil {
			t.Fatal(err)
		}
	}
	return service, store, path
}

func TestAdventureTeamMoneyFinalAtomicReplayAndPersonalLoss(t *testing.T) {
	service, store, path := teamMoneyFixture(t, 2)
	before, _ := store.Load(t.Context(), 1)
	request := finalAdventure(1, 701, 100, 50000, 12000, false)
	request.Settlement.Reward.MoneyAward = teamMoney(4000, 50000)
	result, err := service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{request})
	if err != nil {
		t.Fatal(err)
	}
	if result[1].MoneyAwarded != 4000 || result[1].MoneyCredit == nil || result[1].AdventureReward.MoneyCredit == nil || result[1].Profile.GameInfo.Money != before.GameInfo.Money+4000 {
		t.Fatalf("personal loss suppressed team authorization: %+v", result[1])
	}
	if _, err = service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{request}); err != nil {
		t.Fatal(err)
	}
	after, _ := store.Load(t.Context(), 1)
	if after.GameInfo.Money != before.GameInfo.Money+4000 {
		t.Fatal("replay paid twice")
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var count int
	if err = db.QueryRow(`SELECT COUNT(*) FROM match_money_receipts WHERE uin=1 AND awarded=4000`).Scan(&count); err != nil || count != 1 {
		t.Fatal(count, err)
	}
	// Existing XP penalty tiers are independent of the target authorization.
	penalized := finalAdventure(2, 702, 100, 1000, 5000, true)
	penalized.Settlement.Reward.MoneyAward = teamMoney(800, 50000)
	result, err = service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{penalized})
	if err != nil || result[2].MoneyAwarded != 800 || result[2].Profile.GameInfo.ExtPoint >= 100000 {
		t.Fatal("XP and team currency mixed", result, err)
	}
}

func TestAdventureTeamMoneyEscrowRoundTripAndLegacyIsolation(t *testing.T) {
	service, store, path := teamMoneyFixture(t, 3)
	for _, u := range []uint32{1, 2, 3} {
		request := finalAdventure(u, 710, 100, 50000, 12000, false)
		request.Settlement.Reward.Final = false
		request.Settlement.PetRound.RewardEventID = 709
		if u == 1 {
			request.Settlement.Reward.MoneyAward = teamMoney(1200, 50000)
		}
		if _, err := service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{request}); err != nil {
			t.Fatal(err)
		}
	}
	before, _ := store.Load(t.Context(), 1)
	if pending, err := store.PendingAdventureRewards(t.Context(), service.rewardRunNonce, 710); err != nil || len(pending) != 3 || pending[0].MoneyAward == nil || pending[0].MoneyAward.Requested != 1200 {
		t.Fatal(pending, err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// Old 1.31 data must remain inert despite a plausible old authorization.
	if _, err = db.Exec(`UPDATE adventure_reward_ledger SET victory_money=5000,money_policy_json='{"bucket":"adventure","day":"2026-11-24","daily_limit":50000,"requested":5000}' WHERE uin=2`); err != nil {
		t.Fatal(err)
	}
	legacyBefore, _ := store.Load(t.Context(), 2)
	finish := finalAdventure(3, 710, 100, 50000, 12000, true)
	finish.Settlement.Reward.MoneyAward = teamMoney(1200, 50000)
	result, err := service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{finish})
	if err != nil {
		t.Fatal(err)
	}
	if result[1].Profile.GameInfo.Money != before.GameInfo.Money+1200 || result[1].MoneyAwarded != 1200 {
		t.Fatal("departed authorization lost", result[1])
	}
	if result[2].Profile.GameInfo.Money != legacyBefore.GameInfo.Money || result[2].MoneyAwarded != 0 {
		t.Fatal("legacy escrow paid", result[2])
	}
}

func TestAdventureTeamMoneyDailyCapAndRollback(t *testing.T) {
	service, store, path := teamMoneyFixture(t, 1)
	before, _ := store.Load(t.Context(), 1)
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(`CREATE TRIGGER fail_team_receipt BEFORE INSERT ON match_money_receipts BEGIN SELECT RAISE(ABORT,'synthetic receipt failure'); END`); err != nil {
		t.Fatal(err)
	}
	request := finalAdventure(1, 720, 100, 50000, 12000, true)
	request.Settlement.Reward.MoneyAward = teamMoney(4000, 2500)
	if _, err = service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{request}); err == nil {
		t.Fatal("expected rollback")
	}
	after, _ := store.Load(t.Context(), 1)
	if after.GameInfo.Money != before.GameInfo.Money || after.GameInfo.ExtPoint != before.GameInfo.ExtPoint {
		t.Fatal("partial balance commit")
	}
	var count int
	if err = db.QueryRow(`SELECT COUNT(*) FROM adventure_reward_ledger WHERE game_id=720`).Scan(&count); err != nil || count != 0 {
		t.Fatal("partial ledger", count, err)
	}
	if _, err = db.Exec(`DROP TRIGGER fail_team_receipt`); err != nil {
		t.Fatal(err)
	}
	result, err := service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{request})
	if err != nil || result[1].MoneyAwarded != 2500 || result[1].MoneyCredit.Capped != 1500 {
		t.Fatal(result, err)
	}
}
