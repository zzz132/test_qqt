package persistence

import (
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"reflect"
	"sync"
	"testing"

	"qqtang/internal/game/craftcatalog"
	"qqtang/internal/protocol/game"
)

func batchCraftFixture(t *testing.T) (*PlayerStore, craftcatalog.CombineRecipe, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "craft.sqlite")
	store, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	recipe := craftcatalog.CombineRecipe{Category: "药水", Name: "全能药水", BookItemID: 24003, ProductItemID: 20003,
		Materials: []craftcatalog.CombineMaterial{{ItemID: 30001, Name: "瓶子", Quantity: 1}, {ItemID: 30091, Name: "雨水", Quantity: 2}, {ItemID: 30013, Name: "蔬菜", Quantity: 3}}}
	profile := game.DefaultPlayerProfile()
	profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(24003, 1), game.NewPermanentItemInfo(20003, 4),
		game.NewPermanentItemInfo(30001, 20), game.NewPermanentItemInfo(30091, 40), game.NewPermanentItemInfo(30013, 60)}
	if err := store.Save(t.Context(), 1000001, profile); err != nil {
		t.Fatal(err)
	}
	if _, err := store.LearnCombineRecipe(t.Context(), 1000001, recipe); err != nil {
		t.Fatal(err)
	}
	return store, recipe, path
}

func batchCraftQuantity(t *testing.T, store *PlayerStore, id uint16) uint32 {
	t.Helper()
	item, _, err := store.InventoryItem(t.Context(), 1000001, id)
	if err != nil {
		t.Fatal(err)
	}
	return item.NumOfItem
}

func TestCombineBatchAtomicAndDurableReplay(t *testing.T) {
	store, recipe, path := batchCraftFixture(t)
	const token = "00000000000000000000000000000001"
	if _, err := store.ApplyCombineBatch(t.Context(), 1000001, recipe, 10, token); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[uint16]uint32{20003: 14, 30001: 10, 30091: 20, 30013: 30, 24003: 1} {
		if got := batchCraftQuantity(t, store, id); got != want {
			t.Fatalf("item %d = %d want %d", id, got, want)
		}
	}
	if _, err := store.ApplyCombineBatch(t.Context(), 1000001, recipe, 11, token); !errors.Is(err, ErrCombineBatchInvalid) {
		t.Fatal(err)
	}
	other := recipe
	other.ProductItemID++
	if _, err := store.ApplyCombineBatch(t.Context(), 1000001, other, 10, token); !errors.Is(err, ErrCombineBatchInvalid) {
		t.Fatal(err)
	}
	// Other inventory activity occurred while a result was lost. Retry must
	// refresh current quantities, not overwrite the client with the old result.
	if err := store.SetInventoryItem(t.Context(), 1000001, game.NewPermanentItemInfo(20003, 9)); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	items, err := reopened.ApplyCombineBatch(t.Context(), 1000001, recipe, 10, token)
	if err != nil {
		t.Fatal(err)
	}
	if items[0].NumOfItem != 9 || batchCraftQuantity(t, reopened, 30001) != 10 {
		t.Fatalf("replay = %+v", items)
	}
}

func TestCombineBatchRollsBackEveryFailure(t *testing.T) {
	for _, kind := range []string{"last_material", "unlearned", "overflow", "receipt_write", "wide_material_cost"} {
		t.Run(kind, func(t *testing.T) {
			store, recipe, _ := batchCraftFixture(t)
			var want error
			switch kind {
			case "last_material":
				store.SetInventoryItem(t.Context(), 1000001, game.NewPermanentItemInfo(30013, 29))
				want = ErrInventoryItemMissing
			case "unlearned":
				store.SetInventoryItem(t.Context(), 1000001, game.NewPermanentItemInfo(24003, 1))
				want = ErrRecipeNotLearned
			case "overflow":
				store.SetInventoryItem(t.Context(), 1000001, game.NewPermanentItemInfo(20003, math.MaxUint32))
				want = ErrCombineProductFull
			case "receipt_write":
				if _, err := store.db.Exec(`CREATE TRIGGER reject_receipt BEFORE INSERT ON combine_batch_receipts BEGIN SELECT RAISE(ABORT, 'fixture failure'); END`); err != nil {
					t.Fatal(err)
				}
			case "wide_material_cost":
				recipe.Materials[2].Quantity = math.MaxUint32
				want = ErrInventoryItemMissing
			}
			before, err := store.Load(t.Context(), 1000001)
			if err != nil {
				t.Fatal(err)
			}
			_, err = store.ApplyCombineBatch(t.Context(), 1000001, recipe, 10, "00000000000000000000000000000002")
			if err == nil || (want != nil && !errors.Is(err, want)) {
				t.Fatalf("error = %v, want %v", err, want)
			}
			after, err := store.Load(t.Context(), 1000001)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(before, after) {
				t.Fatal("failed batch changed profile or inventory")
			}
			var receipts int
			if err := store.db.QueryRow(`SELECT COUNT(*) FROM combine_batch_receipts`).Scan(&receipts); err != nil || receipts != 0 {
				t.Fatalf("receipts=%d err=%v", receipts, err)
			}
		})
	}
}

func TestCombineBatchRejectsBoundsAndConcurrentReplay(t *testing.T) {
	store, recipe, _ := batchCraftFixture(t)
	for _, count := range []uint32{0, 1001, math.MaxUint32} {
		if _, err := store.ApplyCombineBatch(t.Context(), 1000001, recipe, count, "00000000000000000000000000000003"); !errors.Is(err, ErrCombineBatchInvalid) {
			t.Fatal(err)
		}
	}
	for _, token := range []string{"", "not-hex", "zzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzz"} {
		if _, err := store.ApplyCombineBatch(t.Context(), 1000001, recipe, 1, token); !errors.Is(err, ErrCombineBatchInvalid) {
			t.Fatal(err)
		}
	}
	var wg sync.WaitGroup
	errorsCh := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := store.ApplyCombineBatch(t.Context(), 1000001, recipe, 3, "00000000000000000000000000000004")
			errorsCh <- err
		}()
	}
	wg.Wait()
	close(errorsCh)
	for err := range errorsCh {
		if err != nil {
			t.Fatal(err)
		}
	}
	if batchCraftQuantity(t, store, 20003) != 7 || batchCraftQuantity(t, store, 30001) != 17 {
		t.Fatal("duplicate debit")
	}
}

func TestCombineBatchMaximumAndAccountIsolation(t *testing.T) {
	store, recipe, _ := batchCraftFixture(t)
	for _, m := range recipe.Materials {
		if err := store.SetInventoryItem(t.Context(), 1000001, game.NewPermanentItemInfo(m.ItemID, m.Quantity*1000)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.ApplyCombineBatch(t.Context(), 1000001, recipe, 1000, "00000000000000000000000000000005"); err != nil {
		t.Fatal(err)
	}
	if batchCraftQuantity(t, store, 20003) != 1004 || batchCraftQuantity(t, store, 30001) != 0 {
		t.Fatal("incorrect maximum batch")
	}
	profile := game.DefaultPlayerProfile()
	profile.Inventory = []game.ItemInfo{}
	if err := store.Save(t.Context(), 1000002, profile); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ApplyCombineBatch(t.Context(), 1000002, recipe, 1000, "00000000000000000000000000000005"); !errors.Is(err, ErrRecipeNotLearned) {
		t.Fatal("receipt leaked to other account", err)
	}
}

func TestCombineBatchKindLimitAndFreedSlot(t *testing.T) {
	for _, quantity := range []uint32{11, 10} {
		t.Run(fmt.Sprint(quantity), func(t *testing.T) {
			book := game.NewPermanentItemInfo(20010, 1)
			book.ItemStatus = game.ItemStatusLearnedRecipe
			store := openInventoryKindLimitStore(t, 1000001, game.DefaultPlayerProfile(), book, game.NewPermanentItemInfo(20011, quantity))
			defer store.Close()
			recipe := craftcatalog.CombineRecipe{BookItemID: 20010, ProductItemID: 20012, Materials: []craftcatalog.CombineMaterial{{ItemID: 20011, Quantity: 1}}}
			_, err := store.ApplyCombineBatch(t.Context(), 1000001, recipe, 10, "00000000000000000000000000000006")
			if quantity == 11 {
				if !errors.Is(err, ErrInventoryKindLimitReached) || batchCraftQuantity(t, store, 20011) != quantity {
					t.Fatal("full inventory not atomic", err)
				}
			} else if err != nil || batchCraftQuantity(t, store, 20012) != 10 {
				t.Fatal("freed slot rejected", err)
			}
		})
	}
}
