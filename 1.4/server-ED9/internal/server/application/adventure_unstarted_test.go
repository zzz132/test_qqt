package application

import (
	"database/sql"
	"strings"
	"testing"

	"qqtang/internal/server/persistence"
)

func TestCancelUnstartedAdventureRegistrationIsScopedAndDoesNotSettle(t *testing.T) {
	service, store, _ := adventureRewardFixture(t, 2)
	entries := []persistence.AdventureReward{{UIN: 1, GameID: 73}, {UIN: 2, GameID: 73}}
	if err := service.RegisterAdventureParticipants(t.Context(), entries); err != nil {
		t.Fatal(err)
	}
	otherNonce := strings.Repeat("a", 32)
	if err := store.InitializeAdventureRewards(t.Context(), otherNonce, entries); err != nil {
		t.Fatal(err)
	}
	for i := range entries {
		entries[i].GameID = 74
	}
	if err := service.RegisterAdventureParticipants(t.Context(), entries); err != nil {
		t.Fatal(err)
	}
	for retry := 0; retry < 2; retry++ {
		if err := service.CancelUnstartedAdventureParticipants(t.Context(), 73); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		nonce string
		game  uint32
		count int
	}{{service.rewardRunNonce, 73, 0}, {service.rewardRunNonce, 74, 2}, {otherNonce, 73, 2}} {
		rows, err := store.PendingAdventureRewards(t.Context(), tc.nonce, tc.game)
		if err != nil || len(rows) != tc.count {
			t.Fatal("cancellation touched another process/game or retained placeholders", rows, err)
		}
	}
	for uin := uint32(1); uin <= 2; uin++ {
		profile, err := store.Load(t.Context(), uin)
		if err != nil || profile.GameInfo.Point != 100000 || profile.GameInfo.ExtPoint != 100000 {
			t.Fatal("cancellation fabricated a win/loss or charged points", profile.GameInfo, err)
		}
	}
}

func TestCancelUnstartedAdventureProtectsHeldAndFinalizedParty(t *testing.T) {
	for _, assignment := range []string{"ready=1", "finalized=1", "base_courage=20", "victory_money=100"} {
		t.Run(assignment, func(t *testing.T) {
			service, _, path := adventureRewardFixture(t, 2)
			if err := service.RegisterAdventureParticipants(t.Context(), []persistence.AdventureReward{{UIN: 1, GameID: 73}, {UIN: 2, GameID: 73}}); err != nil {
				t.Fatal(err)
			}
			db, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if _, err := db.ExecContext(t.Context(), "UPDATE adventure_reward_ledger SET "+assignment+" WHERE game_id=73 AND uin=2"); err != nil {
				t.Fatal(err)
			}
			if err := service.CancelUnstartedAdventureParticipants(t.Context(), 73); err == nil {
				t.Fatal("a held/finalized party was cancelled")
			}
			var count int
			if err := db.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM adventure_reward_ledger WHERE game_id=73").Scan(&count); err != nil || count != 2 {
				t.Fatal("rejection partially deleted a party", count, err)
			}
		})
	}
}

func TestCancelUnstartedAdventureDeleteFailureRollsBackAndRetryWorks(t *testing.T) {
	service, store, path := adventureRewardFixture(t, 2)
	if err := service.RegisterAdventureParticipants(t.Context(), []persistence.AdventureReward{{UIN: 1, GameID: 73}, {UIN: 2, GameID: 73}}); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(t.Context(), `CREATE TRIGGER fail_cancel BEFORE DELETE ON adventure_reward_ledger
		WHEN OLD.game_id=73 AND OLD.uin=2 BEGIN SELECT RAISE(ABORT,'synthetic cancellation failure'); END`); err != nil {
		t.Fatal(err)
	}
	if err := service.CancelUnstartedAdventureParticipants(t.Context(), 73); err == nil {
		t.Fatal("synthetic delete failure was hidden")
	}
	if rows, err := store.PendingAdventureRewards(t.Context(), service.rewardRunNonce, 73); err != nil || len(rows) != 2 {
		t.Fatal("failed transaction lost one account", rows, err)
	}
	if _, err := db.ExecContext(t.Context(), "DROP TRIGGER fail_cancel"); err != nil {
		t.Fatal(err)
	}
	if err := service.CancelUnstartedAdventureParticipants(t.Context(), 73); err != nil {
		t.Fatal(err)
	}
	if rows, err := store.PendingAdventureRewards(t.Context(), service.rewardRunNonce, 73); err != nil || len(rows) != 0 {
		t.Fatal("safe retry did not remove the unstarted placeholders", rows, err)
	}
}

func TestCancelUnstartedAdventureProtectsCapturedDeparture(t *testing.T) {
	service, store, _ := adventureRewardFixture(t, 1)
	if err := service.RegisterAdventureParticipants(t.Context(), []persistence.AdventureReward{{UIN: 1, GameID: 73}}); err != nil {
		t.Fatal(err)
	}
	request := finalAdventure(1, 73, 100, 60000, 11000, true)
	service.rememberDeferredAdventureRequest(request)
	if err := service.CancelUnstartedAdventureParticipants(t.Context(), 73); err == nil {
		t.Fatal("captured in-memory departure was discarded")
	}
	if rows, err := store.PendingAdventureRewards(t.Context(), service.rewardRunNonce, 73); err != nil || len(rows) != 1 {
		t.Fatal("captured departure lost its durable registration", rows, err)
	}
}
