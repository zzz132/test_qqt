package persistence

import (
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"

	"qqtang/internal/game/petcatalog"
	"qqtang/internal/protocol/game"
)

func roomPetJournalFixture(t *testing.T) (*PlayerStore, RoomPetMutation, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "room-pet.sqlite")
	store, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	profile := game.DefaultPlayerProfile()
	profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(26002, 5), game.NewPermanentItemInfo(25002, 3), game.NewPermanentItemInfo(27001, 3)}
	if err = store.Save(t.Context(), 1, profile); err != nil {
		t.Fatal(err)
	}
	pet, err := store.GrantPet(t.Context(), 1, 25001, "existing")
	if err != nil {
		t.Fatal(err)
	}
	mutation := RoomPetMutation{Operation: RoomPetOperation{UIN: 1, Token: fmt.Sprintf("%032x", 1), RoomID: 63, EventID: game.PetEventFeed, PetID: pet.PetID, ItemID: 26002},
		Food: petcatalog.FoodEffect{Experience: 10}, Thresholds: []uint32{0, 180, 580, 1380, 2920, 5230, 8570, 16490, 29810, 51410}}
	return store, mutation, path
}

func assertRoomPetJournalState(t *testing.T, store *PlayerStore, petID, xp, quantity uint32) {
	t.Helper()
	pets, err := store.ListPets(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, pet := range pets {
		if pet.PetID == petID {
			found = true
			if pet.PetExperience != xp {
				t.Fatalf("pet XP=%d want=%d", pet.PetExperience, xp)
			}
		}
	}
	item, owned, err := store.InventoryItem(t.Context(), 1, 26002)
	if !found || err != nil || owned != (quantity != 0) || owned && item.NumOfItem != quantity {
		t.Fatalf("food=%+v owned=%v want=%d err=%v petFound=%v", item, owned, quantity, err, found)
	}
}

func TestRoomPetJournalThreeUsesReopenAndImmutableReplay(t *testing.T) {
	store, mutation, path := roomPetJournalFixture(t)
	for index := 1; index <= 3; index++ {
		mutation.Operation.Token = fmt.Sprintf("%032x", index)
		receipt, err := store.ApplyRoomPetOperation(t.Context(), mutation)
		if err != nil || receipt.Status != 0 {
			t.Fatalf("use %d=%+v err=%v", index, receipt, err)
		}
		assertRoomPetJournalState(t, store, mutation.Operation.PetID, uint32(index*10), uint32(5-index))
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reopened.Close() })
	mutation.Operation.Token = fmt.Sprintf("%032x", 1)
	if receipt, err := reopened.ApplyRoomPetOperation(t.Context(), mutation); err != nil || receipt.Status != 0 {
		t.Fatalf("durable replay=%+v err=%v", receipt, err)
	}
	assertRoomPetJournalState(t, reopened, mutation.Operation.PetID, 30, 2)
	for _, change := range []func(*RoomPetMutation){
		func(m *RoomPetMutation) { m.Operation.RoomID++ },
		func(m *RoomPetMutation) { m.Operation.PetID++ },
		func(m *RoomPetMutation) { m.Operation.ItemID++ },
		func(m *RoomPetMutation) { m.Operation.EventID = game.PetEventLearnSkill },
	} {
		altered := mutation
		change(&altered)
		if _, err := reopened.ApplyRoomPetOperation(t.Context(), altered); !errors.Is(err, ErrRoomPetOperationConflict) {
			t.Fatalf("token rebound to new arguments: %v", err)
		}
	}
	assertRoomPetJournalState(t, reopened, mutation.Operation.PetID, 30, 2)
}

func TestRoomPetJournalUnknownCancelAndAtomicRejection(t *testing.T) {
	store, mutation, _ := roomPetJournalFixture(t)
	if _, found, err := store.RoomPetOperation(t.Context(), 1, mutation.Operation.Token); err != nil || found {
		t.Fatalf("unknown read=%v %v", found, err)
	}
	var rows int
	if err := store.db.QueryRowContext(t.Context(), "SELECT count(*) FROM room_pet_operations").Scan(&rows); err != nil || rows != 0 {
		t.Fatalf("status wrote journal: rows=%d err=%v", rows, err)
	}
	cancel := mutation
	cancel.Reject = "cancelled before use"
	if receipt, err := store.ApplyRoomPetOperation(t.Context(), cancel); err != nil || receipt.Status != 1 {
		t.Fatalf("cancel=%+v %v", receipt, err)
	}
	if receipt, err := store.ApplyRoomPetOperation(t.Context(), mutation); err != nil || receipt.Status != 1 {
		t.Fatalf("late cancelled use=%+v %v", receipt, err)
	}
	assertRoomPetJournalState(t, store, mutation.Operation.PetID, 0, 5)
	// Force a failure AFTER card consumption. The shared legacy transaction
	// helper must roll the item back before recording a definite refusal.
	if _, err := store.db.ExecContext(t.Context(), `CREATE TRIGGER reject_room_pet_adopt BEFORE INSERT ON player_pets BEGIN SELECT RAISE(ABORT,'injected adoption failure'); END`); err != nil {
		t.Fatal(err)
	}
	adopt := RoomPetMutation{Operation: RoomPetOperation{UIN: 1, Token: fmt.Sprintf("%032x", 2), RoomID: 63, EventID: game.PetEventAdopt, ItemID: 25002}, PetTypeID: 25002, PetName: "new"}
	if receipt, err := store.ApplyRoomPetOperation(t.Context(), adopt); err != nil || receipt.Status != 1 {
		t.Fatalf("atomic rejected adopt=%+v %v", receipt, err)
	}
	if item, _, err := store.InventoryItem(t.Context(), 1, 25002); err != nil || item.NumOfItem != 3 {
		t.Fatalf("failed adopt consumed card=%+v %v", item, err)
	}
	if _, err := store.db.ExecContext(t.Context(), "DROP TRIGGER reject_room_pet_adopt"); err != nil {
		t.Fatal(err)
	}
	if receipt, err := store.ApplyRoomPetOperation(t.Context(), adopt); err != nil || receipt.Status != 1 {
		t.Fatalf("failed token became consumptive=%+v %v", receipt, err)
	}
	adopt.Operation.Token = fmt.Sprintf("%032x", 3)
	if receipt, err := store.ApplyRoomPetOperation(t.Context(), adopt); err != nil || receipt.Status != 0 {
		t.Fatalf("fresh adopt did not recover=%+v %v", receipt, err)
	}
	if item, _, err := store.InventoryItem(t.Context(), 1, 25002); err != nil || item.NumOfItem != 2 {
		t.Fatalf("fresh adopt card=%+v %v", item, err)
	}
}

func TestRoomPetJournalConcurrentUseStatusAndSkillNoDoubleConsumption(t *testing.T) {
	store, mutation, _ := roomPetJournalFixture(t)
	var group sync.WaitGroup
	for index := 0; index < 16; index++ {
		group.Go(func() {
			if receipt, err := store.ApplyRoomPetOperation(t.Context(), mutation); err != nil || receipt.Status != 0 {
				t.Errorf("concurrent replay=%+v %v", receipt, err)
			}
			if _, _, err := store.RoomPetOperation(t.Context(), 1, mutation.Operation.Token); err != nil {
				t.Error(err)
			}
		})
	}
	group.Wait()
	assertRoomPetJournalState(t, store, mutation.Operation.PetID, 10, 4)
	book := RoomPetMutation{Operation: RoomPetOperation{UIN: 1, Token: fmt.Sprintf("%032x", 2), RoomID: 63, EventID: game.PetEventLearnSkill, PetID: mutation.Operation.PetID, ItemID: 27001}, SkillID: 51, SkillLevel: 1}
	for attempt := 0; attempt < 3; attempt++ {
		if receipt, err := store.ApplyRoomPetOperation(t.Context(), book); err != nil || receipt.Status != 0 {
			t.Fatalf("skill replay=%+v %v", receipt, err)
		}
	}
	if item, _, err := store.InventoryItem(t.Context(), 1, 27001); err != nil || item.NumOfItem != 2 {
		t.Fatalf("skill replay quantity=%+v %v", item, err)
	}
	book.Operation.Token = fmt.Sprintf("%032x", 3)
	if receipt, err := store.ApplyRoomPetOperation(t.Context(), book); err != nil || receipt.Status != 1 {
		t.Fatalf("known skill should refuse without debit=%+v %v", receipt, err)
	}
	if item, _, err := store.InventoryItem(t.Context(), 1, 27001); err != nil || item.NumOfItem != 2 {
		t.Fatalf("known skill consumed a book=%+v %v", item, err)
	}
}
