package persistence

import (
	"path/filepath"
	"testing"

	"qqtang/internal/protocol/game"
)

func TestRewardHistoryWriteFailureRollsBackEntireGrant(t *testing.T) {
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	profile := game.DefaultPlayerProfile()
	profile.GameInfo.Money = 100
	profile.Inventory = nil
	for _, uin := range []uint32{1000001, 1000002} {
		if err := store.Save(t.Context(), uin, profile); err != nil {
			t.Fatal(err)
		}
	}
	_, err = store.db.Exec(`CREATE TRIGGER fail_history BEFORE INSERT ON gm_operation_history BEGIN SELECT RAISE(ABORT, 'history unavailable'); END`)
	if err != nil {
		t.Fatal(err)
	}
	grant := RewardGrant{UINs: []uint32{1000001, 1000002}, Money: 50, Items: []RewardItem{{ItemID: 20043, Quantity: 2}}, Audit: &GMRewardAudit{Actor: "gm", Scope: "selected"}}
	if err := store.GrantRewards(t.Context(), grant); err == nil {
		t.Fatal("history failure did not abort grant")
	}
	for _, uin := range grant.UINs {
		actual, err := store.Load(t.Context(), uin)
		if err != nil || actual.GameInfo.Money != 100 || len(actual.Inventory) != 0 {
			t.Fatalf("partial grant: %+v, %v", actual, err)
		}
	}
	page, err := store.ListGMHistory(t.Context(), "rewards", 1, 20)
	if err != nil || page.TotalCount != 0 {
		t.Fatalf("history: %+v, %v", page, err)
	}
}
