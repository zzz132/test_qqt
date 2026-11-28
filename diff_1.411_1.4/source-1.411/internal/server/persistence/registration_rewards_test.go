package persistence

import (
	"bytes"
	"errors"
	"path/filepath"
	"sync"
	"testing"

	"qqtang/internal/accountauth"
	"qqtang/internal/protocol/game"
)

func registrationRewardFixture(t *testing.T) (*PlayerStore, game.PlayerProfile, accountauth.Verifier) {
	t.Helper()
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	verifier, err := accountauth.NewVerifierWithReader("register8", bytes.NewReader(bytes.Repeat([]byte{1}, accountauth.SaltSize)))
	if err != nil {
		t.Fatal(err)
	}
	profile := game.DefaultPlayerProfile()
	profile.Nickname = "新奖励"
	profile.Inventory = nil
	profile.GameInfo.Money = 10
	return store, profile, verifier
}

func assertRegistrationReward(t *testing.T, store *PlayerStore, uin, money, quantity uint32) {
	t.Helper()
	profile, err := store.Load(t.Context(), uin)
	if err != nil || profile.GameInfo.Money != money {
		t.Fatalf("profile=%+v err=%v want money=%d", profile, err, money)
	}
	item, found, err := store.InventoryItem(t.Context(), uin, 20044)
	if err != nil || (quantity > 0) != found || (found && item.NumOfItem != quantity) {
		t.Fatalf("item=%+v found=%t err=%v want quantity=%d", item, found, err, quantity)
	}
}

func TestRegistrationRewardDirectOnceSurvivesAccountRecreation(t *testing.T) {
	store, profile, verifier := registrationRewardFixture(t)
	reward := RegistrationRewardTemplate{Enabled: true, Money: 25, Items: []RewardItem{{ItemID: 20044, Quantity: 2}}}
	submit := func(uin uint32) error {
		return store.SubmitRegistrationWithReward(t.Context(), uin, "192.0.2.8", profile, verifier, 100, false, reward)
	}
	const uin uint32 = 13001
	if err := submit(uin); err != nil {
		t.Fatal(err)
	}
	assertRegistrationReward(t, store, uin, 35, 2)
	if err := submit(uin); !errors.Is(err, ErrAccountExists) {
		t.Fatalf("replay=%v", err)
	}
	history, err := store.ListGMHistory(t.Context(), "rewards", 1, 10)
	if err != nil || history.TotalCount != 1 || history.Records[0].Details.Scope != "new_registration" {
		t.Fatalf("audit=%+v err=%v", history, err)
	}
	if removed, err := store.Delete(t.Context(), uin); err != nil || !removed {
		t.Fatalf("delete=%t,%v", removed, err)
	}
	var claims int
	if err := store.db.QueryRowContext(t.Context(), `SELECT count(*) FROM player_welcome_claims WHERE uin=? AND campaign_id=?`, uin, RegistrationRewardClaimID).Scan(&claims); err != nil || claims != 1 {
		t.Fatalf("claim lost on delete: %d,%v", claims, err)
	}
	reward.Money = 100
	reward.Items[0].Quantity = 9
	if err := submit(uin); err != nil {
		t.Fatal(err)
	}
	assertRegistrationReward(t, store, uin, 10, 0)
	// Existing accounts do not get rewards merely because this template exists.
	if err := store.Save(t.Context(), 13002, profile); err != nil {
		t.Fatal(err)
	}
	if err := submit(13002); !errors.Is(err, ErrAccountExists) {
		t.Fatalf("existing registration=%v", err)
	}
	assertRegistrationReward(t, store, 13002, 10, 0)
}

func TestRegistrationRewardApprovalSnapshotReplayAndResubmit(t *testing.T) {
	store, profile, verifier := registrationRewardFixture(t)
	reward := RegistrationRewardTemplate{Enabled: true, Money: 25, Items: []RewardItem{{ItemID: 20044, Quantity: 2}}}
	if err := store.SubmitRegistrationWithReward(t.Context(), 13101, "192.0.2.8", profile, verifier, 100, true, reward); err != nil {
		t.Fatal(err)
	}
	reward.Money = 999
	reward.Items[0].Quantity = 999
	// Two concurrent approvals must create/award once. No second grant path exists.
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); results <- store.ReviewRegistration(t.Context(), 13101, true) }()
	}
	wg.Wait()
	close(results)
	successes := 0
	for err := range results {
		if err == nil {
			successes++
		} else if !errors.Is(err, ErrRegistrationNotPending) {
			t.Fatal(err)
		}
	}
	if successes != 1 {
		t.Fatalf("successful approvals=%d", successes)
	}
	assertRegistrationReward(t, store, 13101, 35, 2)
	if err := store.SubmitRegistrationWithReward(t.Context(), 13102, "192.0.2.8", profile, verifier, 100, true, reward); err != nil {
		t.Fatal(err)
	}
	if err := store.ReviewRegistration(t.Context(), 13102, false); err != nil {
		t.Fatal(err)
	}
	reward.Money = 7
	reward.Items[0].Quantity = 3
	if err := store.SubmitRegistrationWithReward(t.Context(), 13102, "192.0.2.8", profile, verifier, 100, true, reward); err != nil {
		t.Fatal(err)
	}
	if err := store.ReviewRegistration(t.Context(), 13102, true); err != nil {
		t.Fatal(err)
	}
	assertRegistrationReward(t, store, 13102, 17, 3)
	// Legacy pending rows and disabled snapshots remain without this new gift.
	if err := store.SubmitRegistration(t.Context(), 13103, "192.0.2.8", profile, verifier, 100, true); err != nil {
		t.Fatal(err)
	}
	if err := store.ReviewRegistration(t.Context(), 13103, true); err != nil {
		t.Fatal(err)
	}
	assertRegistrationReward(t, store, 13103, 10, 0)
	if err := store.SubmitRegistrationWithReward(t.Context(), 13104, "192.0.2.8", profile, verifier, 100, true, RegistrationRewardTemplate{}); err != nil {
		t.Fatal(err)
	}
	if err := store.ReviewRegistration(t.Context(), 13104, true); err != nil {
		t.Fatal(err)
	}
	assertRegistrationReward(t, store, 13104, 10, 0)
}

func TestRegistrationRewardRollsBackAccountClaimAndApproval(t *testing.T) {
	for _, approval := range []bool{false, true} {
		t.Run(map[bool]string{false: "direct", true: "approval"}[approval], func(t *testing.T) {
			store, profile, verifier := registrationRewardFixture(t)
			const uin uint32 = 13201
			reward := RegistrationRewardTemplate{Enabled: true, Money: 25, Items: []RewardItem{{ItemID: 20044, Quantity: 2}}}
			if _, err := store.db.ExecContext(t.Context(), `CREATE TRIGGER reject_registration_item BEFORE INSERT ON player_inventory WHEN NEW.item_id=20044 BEGIN SELECT RAISE(ABORT,'fixture rollback'); END`); err != nil {
				t.Fatal(err)
			}
			err := store.SubmitRegistrationWithReward(t.Context(), uin, "192.0.2.8", profile, verifier, 100, approval, reward)
			if approval {
				if err != nil {
					t.Fatal(err)
				}
				err = store.ReviewRegistration(t.Context(), uin, true)
			}
			if err == nil {
				t.Fatal("injected failure committed")
			}
			var accounts, claims int
			if err := store.db.QueryRowContext(t.Context(), `SELECT count(*) FROM local_players WHERE uin=?`, uin).Scan(&accounts); err != nil {
				t.Fatal(err)
			}
			if err := store.db.QueryRowContext(t.Context(), `SELECT count(*) FROM player_welcome_claims WHERE uin=? AND campaign_id=?`, uin, RegistrationRewardClaimID).Scan(&claims); err != nil {
				t.Fatal(err)
			}
			if accounts != 0 || claims != 0 {
				t.Fatalf("partial account/claim=%d/%d", accounts, claims)
			}
			if _, err := store.db.ExecContext(t.Context(), `DROP TRIGGER reject_registration_item`); err != nil {
				t.Fatal(err)
			}
			if approval {
				err = store.ReviewRegistration(t.Context(), uin, true)
			} else {
				err = store.SubmitRegistrationWithReward(t.Context(), uin, "192.0.2.8", profile, verifier, 100, false, reward)
			}
			if err != nil {
				t.Fatal(err)
			}
			assertRegistrationReward(t, store, uin, 35, 2)
		})
	}
}

func TestRegistrationRewardRejectsInvalidAndOldRegisteredIdentity(t *testing.T) {
	store, profile, verifier := registrationRewardFixture(t)
	for _, reward := range []RegistrationRewardTemplate{
		{Enabled: true}, {Enabled: true, Money: game.MaxGameMoney + 1},
		{Enabled: true, Items: []RewardItem{{ItemID: 20044, Quantity: 0}}},
		{Enabled: true, Items: []RewardItem{{ItemID: 20044, Quantity: 100000}}},
		{Enabled: true, Items: []RewardItem{{ItemID: 20044, Quantity: 1}, {ItemID: 20044, Quantity: 1}}},
	} {
		if err := store.SubmitRegistrationWithReward(t.Context(), 13301, "192.0.2.8", profile, verifier, 100, false, reward); err == nil {
			t.Fatalf("accepted invalid template=%+v", reward)
		}
	}
	// A pre-upgrade approved registration also remains an old identity on reuse.
	if err := store.SubmitRegistration(t.Context(), 13302, "192.0.2.8", profile, verifier, 100, false); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Delete(t.Context(), 13302); err != nil {
		t.Fatal(err)
	}
	reward := RegistrationRewardTemplate{Enabled: true, Money: 25}
	if err := store.SubmitRegistrationWithReward(t.Context(), 13302, "192.0.2.8", profile, verifier, 100, false, reward); err != nil {
		t.Fatal(err)
	}
	assertRegistrationReward(t, store, 13302, 10, 0)
}

func TestRegistrationRewardHistoricalApprovalSurvivesRejectedReapplications(t *testing.T) {
	for _, legacyReapplication := range []bool{false, true} {
		t.Run(map[bool]string{false: "template_request", true: "legacy_request"}[legacyReapplication], func(t *testing.T) {
			store, profile, verifier := registrationRewardFixture(t)
			const uin uint32 = 13303
			// This genuinely old registration predates templates and has no claim row.
			if err := store.SubmitRegistration(t.Context(), uin, "192.0.2.8", profile, verifier, 100, false); err != nil {
				t.Fatal(err)
			}
			if _, err := store.Delete(t.Context(), uin); err != nil {
				t.Fatal(err)
			}
			reward := RegistrationRewardTemplate{Enabled: true, Money: 25, Items: []RewardItem{{ItemID: 20044, Quantity: 2}}}
			var err error
			if legacyReapplication {
				err = store.SubmitRegistration(t.Context(), uin, "192.0.2.8", profile, verifier, 100, true)
			} else {
				err = store.SubmitRegistrationWithReward(t.Context(), uin, "192.0.2.8", profile, verifier, 100, true, reward)
			}
			if err != nil {
				t.Fatal(err)
			}
			var claims int
			if err := store.db.QueryRowContext(t.Context(), `SELECT count(*) FROM player_welcome_claims WHERE uin=? AND campaign_id=?`, uin, RegistrationRewardClaimID).Scan(&claims); err != nil || claims != 1 {
				t.Fatalf("prior approval not retained: %d, %v", claims, err)
			}
			if err := store.ReviewRegistration(t.Context(), uin, false); err != nil {
				t.Fatal(err)
			}
			// Rejecting and resubmitting more than once must not erase the provenance.
			for attempt := 0; attempt < 2; attempt++ {
				if err := store.SubmitRegistrationWithReward(t.Context(), uin, "192.0.2.8", profile, verifier, 100, true, reward); err != nil {
					t.Fatal(err)
				}
				if err := store.ReviewRegistration(t.Context(), uin, attempt == 1); err != nil {
					t.Fatal(err)
				}
			}
			assertRegistrationReward(t, store, uin, 10, 0)
			history, err := store.ListGMHistory(t.Context(), "rewards", 1, 10)
			if err != nil || history.TotalCount != 0 {
				t.Fatalf("old identity received reward audit=%+v err=%v", history, err)
			}
		})
	}
}
