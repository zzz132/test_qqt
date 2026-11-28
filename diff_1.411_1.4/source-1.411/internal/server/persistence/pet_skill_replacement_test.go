package persistence

import (
	"bytes"
	"errors"
	"path/filepath"
	"testing"

	"qqtang/internal/protocol/game"
)

func TestPetSkillReplacementIsAtomicAndPreservesOtherSlots(t *testing.T) {
	full := []byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}
	for level := byte(0); level < 10; level++ {
		full = append(full, 51+3*level)
	}
	fullWant := bytes.Clone(full)
	fullWant[10] = 81
	for _, test := range []struct {
		name       string
		skills     []byte
		want       []byte
		level      uint16
		bookCount  uint32
		skill      byte
		skillLevel byte
		foreign    bool
		wantError  error
		fails      bool
	}{
		{name: "replace only the same level", skills: []byte{1, 51, 54}, want: []byte{1, 81, 54}, level: 2, bookCount: 2, skill: 81, skillLevel: 1},
		{name: "replacement with all protocol slots occupied", skills: full, want: fullWant, level: 10, bookCount: 2, skill: 81, skillLevel: 1},
		{name: "same skill is rejected", skills: []byte{1, 81, 54}, level: 2, bookCount: 2, skill: 81, skillLevel: 1, fails: true, wantError: ErrPetSkillKnown},
		{name: "missing book retains old skill", skills: []byte{1, 51}, level: 1, skill: 81, skillLevel: 1, fails: true, wantError: ErrInventoryItemMissing},
		{name: "pet level still restricts learning", skills: []byte{1, 51}, level: 1, bookCount: 2, skill: 84, skillLevel: 2, fails: true},
		{name: "another account cannot overwrite", skills: []byte{1, 51}, level: 1, bookCount: 2, skill: 81, skillLevel: 1, foreign: true, fails: true, wantError: ErrPetNotFound},
		{name: "invalid sparse skill does not consume book", skills: []byte{1, 51}, level: 1, bookCount: 2, skill: 83, skillLevel: 1, fails: true},
		{name: "malformed old slot is rejected", skills: []byte{1, 51, 111}, level: 1, bookCount: 2, skill: 81, skillLevel: 1, fails: true, wantError: ErrPetSkillLevelOccupied},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := t.Context()
			store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = store.Close() })
			const owner uint32 = 1_000_001
			profile := game.DefaultPlayerProfile()
			profile.Inventory = nil
			if test.bookCount > 0 {
				profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(27011, test.bookCount)}
			}
			if err := store.Save(ctx, owner, profile); err != nil {
				t.Fatal(err)
			}
			pet, err := store.GrantPet(ctx, owner, 25001, "覆盖测试")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := store.db.ExecContext(ctx, `UPDATE player_pets SET level = ?, skills = ? WHERE uin = ? AND pet_id = ?`, test.level, test.skills, owner, pet.PetID); err != nil {
				t.Fatal(err)
			}
			actor := owner
			if test.foreign {
				actor++
			}
			changed, remaining, err := store.LearnPetSkillFromInventory(ctx, actor, pet.PetID, 27011, test.skill, test.skillLevel)
			if test.fails {
				if err == nil || test.wantError != nil && !errors.Is(err, test.wantError) {
					t.Fatalf("error=%v, want %v", err, test.wantError)
				}
			} else if err != nil || remaining != test.bookCount-1 || !bytes.Equal(changed.Skills, test.want) {
				t.Fatalf("changed skills=%v remaining=%d err=%v", changed.Skills, remaining, err)
			}
			stored, err := store.ListPets(ctx, owner)
			want := test.want
			wantQuantity := test.bookCount - 1
			if test.fails {
				want, wantQuantity = test.skills, test.bookCount
			}
			if err != nil || len(stored) != 1 || !bytes.Equal(stored[0].Skills, want) {
				t.Fatalf("stored pets=%+v err=%v", stored, err)
			}
			book, found, err := store.InventoryItem(ctx, owner, 27011)
			if err != nil || found != (wantQuantity > 0) || found && book.NumOfItem != wantQuantity {
				t.Fatalf("book=%+v found=%t err=%v, want %d", book, found, err, wantQuantity)
			}
		})
	}
}
