package persistence

import (
	"path/filepath"
	"qqtang/internal/game/petegg"
	"qqtang/internal/protocol/game"
	"strings"
	"testing"
)

func TestPetEggClaimsDurableReplayEmptyAndConflict(t *testing.T) {
	path := filepath.Join(t.TempDir(), "eggs.sqlite")
	store, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	profile := game.DefaultPlayerProfile()
	profile.Inventory = nil
	for _, uin := range []uint32{1000001, 1000002} {
		if err = store.Save(t.Context(), uin, profile); err != nil {
			t.Fatal(err)
		}
	}
	token := strings.Repeat("a", 64)
	reward := petegg.Reward{ItemID: 26010, Quantity: 2}
	if err = store.ClaimPetEgg(t.Context(), 1000001, token, reward); err != nil {
		t.Fatal(err)
	}
	store.Close()
	store, err = OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err = store.ClaimPetEgg(t.Context(), 1000001, token, reward); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		uin uint32
		r   petegg.Reward
	}{{1000002, reward}, {1000001, petegg.Reward{ItemID: 28047, Quantity: 1}}} {
		if store.ClaimPetEgg(t.Context(), tc.uin, token, tc.r) == nil {
			t.Fatal("conflicting replay accepted")
		}
	}
	loaded, err := store.Load(t.Context(), 1000001)
	if err != nil || len(loaded.Inventory) != 1 || loaded.Inventory[0].NumOfItem != 2 {
		t.Fatalf("%+v %v", loaded.Inventory, err)
	}
	empty := strings.Repeat("b", 64)
	for i := 0; i < 2; i++ {
		if err = store.ClaimPetEgg(t.Context(), 1000001, empty, petegg.Reward{}); err != nil {
			t.Fatal(err)
		}
	}
	if store.ClaimPetEgg(t.Context(), 1000001, empty, reward) == nil {
		t.Fatal("empty egg rerolled")
	}
}

func TestPetEggGrantFailureRollsBackClaim(t *testing.T) {
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "eggs.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	p := game.DefaultPlayerProfile()
	p.Inventory = nil
	if err = store.Save(t.Context(), 1000001, p); err != nil {
		t.Fatal(err)
	}
	_, err = store.db.Exec(`CREATE TRIGGER fail_egg BEFORE INSERT ON player_inventory BEGIN SELECT RAISE(ABORT,'test grant failure'); END`)
	if err != nil {
		t.Fatal(err)
	}
	token := strings.Repeat("c", 64)
	r := petegg.Reward{ItemID: 28047, Quantity: 1}
	if store.ClaimPetEgg(t.Context(), 1000001, token, r) == nil {
		t.Fatal("grant failure ignored")
	}
	if _, err = store.db.Exec(`DROP TRIGGER fail_egg`); err != nil {
		t.Fatal(err)
	}
	if err = store.ClaimPetEgg(t.Context(), 1000001, token, r); err != nil {
		t.Fatal(err)
	}
	p, err = store.Load(t.Context(), 1000001)
	if err != nil || len(p.Inventory) != 1 || p.Inventory[0].ItemID != 28047 || p.Inventory[0].NumOfItem != 1 {
		t.Fatalf("%+v %v", p.Inventory, err)
	}
}
