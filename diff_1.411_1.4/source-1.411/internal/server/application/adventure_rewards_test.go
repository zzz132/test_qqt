package application

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func adventureRewardFixture(t *testing.T, count int) (*PlayerService, *persistence.PlayerStore, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "adventure.sqlite")
	store, err := persistence.OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	service, err := NewPlayerService(store, nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= count; i++ {
		profile := game.DefaultPlayerProfile()
		profile.GameInfo.Point = 100000
		profile.GameInfo.ExtPoint = 100000
		profile.GameInfo, _ = game.ApplyCompetitiveExperience(profile.GameInfo, 0)
		if err = store.Save(context.Background(), uint32(i), profile); err != nil {
			t.Fatal(err)
		}
	}
	return service, store, path
}

func finalAdventure(uin, gameID, base, whole, stage uint32, won bool) AdventureSettlementRequest {
	result := game.GameResultLoss
	if won {
		result = game.GameResultWin
	}
	return AdventureSettlementRequest{UIN: uin, Settlement: AdventureSettlement{Result: result, AdventurePoints: base,
		PetRound: PetRoundSettlement{GameID: gameID},
		Reward:   &persistence.AdventureReward{UIN: uin, GameID: gameID, RemoteIP: "[::ffff:203.0.113.9]:50000", Final: true, WholeElapsedMS: whole, ShortestStageMS: stage}}}
}

func TestAdventureRewardSQLiteStrictThresholdsAndReplay(t *testing.T) {
	for _, tc := range []struct{ whole, stage, balance uint32 }{
		{35000, 11000, 100060}, {34999, 11000, 99900},
		{30000, 11000, 99900}, {29999, 11000, 99000},
		{25000, 11000, 99000}, {24999, 11000, 98000},
		{20000, 11000, 98000}, {19999, 11000, 97000},
		{14999, 11000, 96000}, {9999, 11000, 95000}, {4999, 11000, 94000},
		{35000, 10999, 99900}, {35000, 9000, 99900},
		{35000, 8999, 99000}, {35000, 7000, 99000}, {35000, 6999, 97000},
		{34000, 6000, 97000}, {1000, 6000, 94000}, {29999, 8999, 99000},
		{39999, 11000, 100060}, {40000, 11000, 100200}, {40001, 11000, 100200},
		{60000, 11000, 100200}, {60001, 11000, 100200},
		{599999, 11000, 100200}, {600000, 11000, 100200}, {600001, 11000, 100200},
		{1499999, 11000, 100200}, {1500000, 11000, 100200}, {1500001, 11000, 100200},
		{2999999, 11000, 100200}, {3000000, 11000, 100200}, {3000001, 11000, 100200},
		{4799999, 11000, 100200}, {4800000, 11000, 100200}, {4800001, 11000, 100200},
		{40000, 5001, 97000}, {40000, 5000, 90000}, {40000, 4999, 90000},
		{600001, 5000, 90000}, {1000, 1, 90000}, {40000, 0, 100200},
	} {
		t.Run((time.Duration(tc.whole)*time.Millisecond).String()+"/"+(time.Duration(tc.stage)*time.Millisecond).String(), func(t *testing.T) {
			service, store, path := adventureRewardFixture(t, 1)
			request := finalAdventure(1, 7, 100, tc.whole, tc.stage, true)
			result, err := service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{request})
			if err != nil {
				t.Fatal(err)
			}
			profile := result[1].Profile
			if profile.GameInfo.Point != 100000 || profile.GameInfo.ExtPoint != int64(tc.balance) {
				t.Fatalf("balance=%+v want competitive100000 adventure%d", profile.GameInfo, tc.balance)
			}
			if profile.GameInfo.Degree != game.CompetitiveRankForPoints(100000).Degree {
				t.Fatalf("adventure changed competitive degree: %+v", profile.GameInfo)
			}
			if _, err = service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{request}); err != nil {
				t.Fatal(err)
			}
			committed, err := store.Load(t.Context(), 1)
			if err != nil {
				t.Fatal(err)
			}
			if committed.GameInfo.Point != 100000 || committed.GameInfo.ExtPoint != int64(tc.balance) {
				t.Fatal("settlement replay mutated balance")
			}
			db, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			var rows int
			var ip string
			var base, dexp, dcourage, awarded uint32
			if err = db.QueryRow(`SELECT COUNT(*),remote_ip,base_courage,deducted_experience,deducted_courage,awarded_experience FROM adventure_reward_ledger WHERE finalized=1`).Scan(&rows, &ip, &base, &dexp, &dcourage, &awarded); err != nil {
				t.Fatal(err)
			}
			if rows != 1 || ip != "203.0.113.9" || base != 100 {
				t.Fatalf("audit identity/count=%d %s %d", rows, ip, base)
			}
			if (dexp != 0 && dcourage != 0) || (tc.balance < 100000 && (dexp+dcourage != 100000-tc.balance || awarded != 0)) || (tc.balance > 100000 && (awarded != tc.balance-100000 || dexp+dcourage != 0)) {
				t.Fatalf("audit charge=%d/%d award%d", dexp, dcourage, awarded)
			}
		})
	}
}

func TestAdventurePartyIncludesDeferredAndFreshBalances(t *testing.T) {
	service, store, _ := adventureRewardFixture(t, 3)
	entries := []persistence.AdventureReward{{UIN: 1, GameID: 7, RemoteIP: "203.0.113.1:1"}, {UIN: 2, GameID: 7, RemoteIP: "203.0.113.2:2"}, {UIN: 3, GameID: 7, RemoteIP: "203.0.113.3:3"}}
	if err := service.RegisterAdventureParticipants(t.Context(), entries); err != nil {
		t.Fatal(err)
	}
	for _, uin := range []uint32{2, 3} {
		deferred := finalAdventure(uin, 7, 50, 20000, 10000, false)
		deferred.Settlement.Reward.Final = false
		deferred.Settlement.CollectedItems = map[uint32]uint32{99: 1}
		if _, err := service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{deferred}); err != nil {
			t.Fatal(err)
		}
		profile, _ := store.Load(t.Context(), uin)
		if profile.GameInfo.Point != 100000 || profile.GameInfo.ExtPoint != 100000 {
			t.Fatal("departure credited before whole-party decision")
		}
	}
	// Re-registering a scene cannot replace the escrowed ordinary courage.
	if err := service.RegisterAdventureParticipants(t.Context(), entries); err != nil {
		t.Fatal(err)
	}
	if err := service.UpdateStoredProfile(t.Context(), 2, func(profile *game.PlayerProfile) error {
		profile.GameInfo.Point = 200000
		profile.GameInfo.ExtPoint = 200000
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	result, err := service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{finalAdventure(1, 7, 100, 34000, 5000, true)})
	if err != nil {
		t.Fatal(err)
	}
	if len(result) != 3 {
		t.Fatalf("original party lost offline players: %d", len(result))
	}
	for _, uin := range []uint32{2, 3} {
		old := uint32(100000)
		if uin == 2 {
			old = 200000
		}
		profile := result[uin].Profile
		if profile.GameInfo.Point != old || profile.GameInfo.ExtPoint != int64(old)+30 {
			t.Fatalf("departed%d fresh profile=%+v", uin, profile.GameInfo)
		}
		item, found, err := store.InventoryItem(t.Context(), uin, 99)
		if err != nil || !found || item.NumOfItem != 1 {
			t.Fatalf("loot repeated/omitted=%+v %v", item, err)
		}
	}
	if result[1].Profile.GameInfo.Point != 100000 || result[1].Profile.GameInfo.ExtPoint != 90000 {
		t.Fatal("winner penalty used the wrong base/tier")
	}
	if result[2].AdventureReward.ExperienceMultiplier != 0 || result[2].AdventureReward.CourageMultiplier != 0 {
		t.Fatal("departed loser received clear-time penalty")
	}
	if _, err = service.FinalizeDeferredAdventureRewards(t.Context(), 7, 34000, 5000); err != nil {
		t.Fatal(err)
	}
	profile, _ := store.Load(t.Context(), 3)
	if profile.GameInfo.ExtPoint != 100030 {
		t.Fatal("whole-party finalization charged twice")
	}
}

func TestAdventurePenaltyAllowsDebtAndDoesNotCountPhantomRankingIncreases(t *testing.T) {
	service, store, _ := adventureRewardFixture(t, 1)
	result, err := service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{finalAdventure(1, 7, ^uint32(0), 1, 1, true)})
	if err != nil {
		t.Fatal(err)
	}
	if result[1].Profile.GameInfo.Point != 100000 || result[1].Profile.GameInfo.ExtPoint != game.MinAdventureExperience || result[1].Profile.GameInfo.Degree != game.CompetitiveRankForPoints(100000).Degree {
		t.Fatalf("unsigned wrap/floor/rank=%+v", result[1].Profile.GameInfo)
	}
	if result[1].AdventureReward.DeductedExperience != 0 || result[1].AdventureReward.DeductedCourage != uint64(100000-game.MinAdventureExperience) {
		t.Fatal("audit recorded requested amount instead of actual balance deduction")
	}
	rankings, err := store.PlayerRankings(t.Context(), time.Now().AddDate(0, 0, 1), 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(rankings.YesterdayPoints) != 0 || len(rankings.YesterdayCourage) != 0 {
		t.Fatalf("negative settlement counted phantom gains: %+v", rankings)
	}
}

func TestAdventureProfileAndAuditRollbackTogether(t *testing.T) {
	service, store, path := adventureRewardFixture(t, 2)
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(`CREATE TRIGGER reject_test_penalty BEFORE UPDATE ON local_players WHEN NEW.uin=2 BEGIN SELECT RAISE(ABORT,'injected'); END`); err != nil {
		t.Fatal(err)
	}
	requests := []AdventureSettlementRequest{finalAdventure(1, 7, 100, 34000, 5000, true), finalAdventure(2, 7, 50, 34000, 5000, false)}
	if _, err = service.ApplyAdventureSettlements(t.Context(), requests); err == nil {
		t.Fatal("injected SQL failure ignored")
	}
	for _, uin := range []uint32{1, 2} {
		profile, _ := store.Load(t.Context(), uin)
		if profile.GameInfo.Point != 100000 || profile.GameInfo.ExtPoint != 100000 {
			t.Fatal("partial party balance committed")
		}
	}
	var count int
	if err = db.QueryRow(`SELECT COUNT(*) FROM adventure_reward_ledger WHERE finalized=1`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("partial audit committed: %d %v", count, err)
	}
	if _, err = db.Exec(`DROP TRIGGER reject_test_penalty`); err != nil {
		t.Fatal(err)
	}
	if _, err = service.ApplyAdventureSettlements(t.Context(), requests); err != nil {
		t.Fatal(err)
	}
	profile, _ := store.Load(t.Context(), 1)
	if profile.GameInfo.Point != 100000 || profile.GameInfo.ExtPoint != 90000 {
		t.Fatal("retry failed after atomic rollback")
	}
}

func TestAdventureMissingDepartureRewardCannotFinalizeWithZero(t *testing.T) {
	service, store, path := adventureRewardFixture(t, 2)
	if err := service.RegisterAdventureParticipants(t.Context(), []persistence.AdventureReward{{UIN: 1, GameID: 7}, {UIN: 2, GameID: 7}}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{finalAdventure(1, 7, 100, 34000, 6000, true)}); err == nil {
		t.Fatal("missing escrow was falsely finalized with zero base")
	}
	if _, err := service.FinalizeDeferredAdventureRewards(t.Context(), 7, 34000, 6000); err == nil {
		t.Fatal("all-offline missing escrow was falsely finalized")
	}
	for _, uin := range []uint32{1, 2} {
		profile, _ := store.Load(t.Context(), uin)
		if profile.GameInfo.Point != 100000 || profile.GameInfo.ExtPoint != 100000 {
			t.Fatal("unknown escrow changed an account balance")
		}
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var final int
	if err = db.QueryRow(`SELECT COUNT(*) FROM adventure_reward_ledger WHERE finalized=1`).Scan(&final); err != nil || final != 0 {
		t.Fatalf("unknown base lost pending audit: %d %v", final, err)
	}
}

func TestAdventureFinalRetriesCapturedDepartureAfterTemporarySQLiteFailure(t *testing.T) {
	service, store, path := adventureRewardFixture(t, 2)
	if err := service.RegisterAdventureParticipants(t.Context(), []persistence.AdventureReward{{UIN: 1, GameID: 7}, {UIN: 2, GameID: 7, RemoteIP: "203.0.113.77:50000"}}); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(`CREATE TRIGGER reject_departure BEFORE UPDATE ON local_players WHEN NEW.uin=2 BEGIN SELECT RAISE(ABORT,'temporary'); END`); err != nil {
		t.Fatal(err)
	}
	departure := finalAdventure(2, 7, 50, 10000, 10000, false)
	departure.Settlement.Reward.Final = false
	departure.Settlement.Reward.RemoteIP = "203.0.113.77:50000"
	departure.Settlement.CollectedItems = map[uint32]uint32{99: 1}
	if _, err = service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{departure}); err == nil {
		t.Fatal("temporary escrow SQL failure ignored")
	}
	if _, err = service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{finalAdventure(1, 7, 100, 34000, 6000, true)}); err == nil {
		t.Fatal("final ignored a still failing captured departure")
	}
	if _, err = db.Exec(`DROP TRIGGER reject_departure`); err != nil {
		t.Fatal(err)
	}
	// Subsequent mutations to the caller-owned request cannot alter the captured
	// award/IP/items whose original transaction failed.
	departure.Settlement.AdventurePoints = 999
	departure.Settlement.Reward.RemoteIP = "203.0.113.88:60000"
	departure.Settlement.CollectedItems[99] = 999
	results, err := service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{finalAdventure(1, 7, 100, 34000, 6000, true)})
	if err != nil {
		t.Fatal(err)
	}
	if results[2].Profile.GameInfo.Point != 100000 || results[2].Profile.GameInfo.ExtPoint != 100030 || results[2].AdventureReward.BaseCourage != 50 || results[2].AdventureReward.RemoteIP != "203.0.113.77" {
		t.Fatalf("retry discarded or changed captured reward: %+v", results[2])
	}
	item, found, err := store.InventoryItem(t.Context(), 2, 99)
	if err != nil || !found || item.NumOfItem != 1 {
		t.Fatalf("captured loot not applied once: %+v %v", item, err)
	}
	if _, err = service.FinalizeDeferredAdventureRewards(t.Context(), 7, 34000, 6000); err != nil {
		t.Fatal(err)
	}
	item, _, _ = store.InventoryItem(t.Context(), 2, 99)
	if item.NumOfItem != 1 {
		t.Fatal("departure retry duplicated loot")
	}
	if _, exists := service.adventureDeferred.Load(adventureDeferredKey{gameID: 7, uin: 2}); exists {
		t.Fatal("successful escrow retained retry state")
	}
}
