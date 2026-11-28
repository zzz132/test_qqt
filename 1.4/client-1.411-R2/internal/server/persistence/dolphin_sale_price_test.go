package persistence

import (
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
)

func dolphinSaleFixture(t *testing.T, money uint32) (*PlayerStore, string) {
	t.Helper()
	store, path := c12Fixture(t, 2, money)
	if err := store.SetInventoryItem(t.Context(), c12UIN, game.NewPermanentItemInfo(28052, 5)); err != nil {
		t.Fatal(err)
	}
	return store, path
}

func dolphinSaleAssert(t *testing.T, store *PlayerStore, count, money uint32) {
	t.Helper()
	profile, err := store.Load(t.Context(), c12UIN)
	if err != nil {
		t.Fatal(err)
	}
	var quantity uint32
	for _, item := range profile.Inventory {
		if item.ItemID == 28052 {
			quantity = item.NumOfItem
		}
	}
	if quantity != count || profile.GameInfo.Money != money {
		t.Fatalf("actual dolphin quantity/money %d/%d, want %d/%d", quantity, profile.GameInfo.Money, count, money)
	}
}

func TestDolphinSalePriceQuoteBatchRestartAndIsolation(t *testing.T) {
	store, path := dolphinSaleFixture(t, 7)
	pet, err := store.GrantPet(t.Context(), c12UIN, 25904, "海豚")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetPetActive(t.Context(), c12UIN, pet.PetID, true); err != nil {
		t.Fatal(err)
	}
	petsBefore, err := store.ListPets(t.Context(), c12UIN)
	if err != nil {
		t.Fatal(err)
	}
	q, err := store.QuotePetCardSaleCount(t.Context(), c12UIN, 28052, 3, c12Now)
	if err != nil || q.Price != 4000 || q.Count != 3 || q.Quantity != 5 {
		t.Fatalf("Dolphin batch quote %+v, %v", q, err)
	}
	for _, wrong := range []struct{ uin, count uint32 }{{c12UIN + 1, 3}, {c12UIN, 2}} {
		if _, err := store.SellPetCardCount(t.Context(), wrong.uin, 28052, wrong.count, q.Token, c12Now); !errors.Is(err, ErrPetCardQuote) {
			t.Fatalf("wrong account/count accepted: %v", err)
		}
	}
	r, err := store.SellPetCardCount(t.Context(), c12UIN, 28052, 3, q.Token, c12Now)
	if err != nil || r.Price != 4000 || r.Balance != 12007 || r.Item.NumOfItem != 2 || r.Replayed {
		t.Fatalf("Dolphin sale %+v, %v", r, err)
	}
	petsAfter, err := store.ListPets(t.Context(), c12UIN)
	if err != nil || !reflect.DeepEqual(petsBefore, petsAfter) {
		t.Fatal("active pet entity changed by inventory-card sale", err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	var wait sync.WaitGroup
	failures := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			r, err := reopened.SellPetCardCount(t.Context(), c12UIN, 28052, 3, q.Token, c12Now.Add(time.Hour))
			if err == nil && (!r.Replayed || r.Price != 4000 || r.Balance != 12007 || r.Item.NumOfItem != 2) {
				err = errors.New("replayed Dolphin receipt changed its count, price or absolute state")
			}
			failures <- err
		}()
	}
	wait.Wait()
	close(failures)
	for err := range failures {
		if err != nil {
			t.Fatal(err)
		}
	}
	dolphinSaleAssert(t, reopened, 2, 12007)
	other, err := reopened.QuotePetCardSale(t.Context(), c12UIN, 28047, c12Now)
	if err != nil || other.Price != 40000 {
		t.Fatalf("other S-card quote changed %+v %v", other, err)
	}
}

func TestDolphinSaleRejectsOldPendingPriceAndRollsBack(t *testing.T) {
	t.Run("old-uncommitted-40000-quote", func(t *testing.T) {
		store, _ := dolphinSaleFixture(t, 7)
		q, err := store.QuotePetCardSale(t.Context(), c12UIN, 28052, c12Now)
		if err != nil {
			t.Fatal(err)
		}
		// Synthetic pre-upgrade pending quote; no real account is accessed.
		if _, err := store.db.ExecContext(t.Context(), `UPDATE pet_card_sales SET price=40000 WHERE uin=? AND token=?`, c12UIN, q.Token); err != nil {
			t.Fatal(err)
		}
		if _, err := store.SellPetCard(t.Context(), c12UIN, 28052, q.Token, c12Now); !errors.Is(err, ErrPetCardQuote) {
			t.Fatalf("old higher price accepted: %v", err)
		}
		dolphinSaleAssert(t, store, 5, 7)
	})
	for _, checkpoint := range []string{"inventory", "balance", "receipt"} {
		t.Run(checkpoint, func(t *testing.T) {
			store, _ := dolphinSaleFixture(t, 7)
			q, err := store.QuotePetCardSaleCount(t.Context(), c12UIN, 28052, 3, c12Now)
			if err != nil {
				t.Fatal(err)
			}
			injected := errors.New("owned transaction fault")
			_, err = store.sellPetCardCount(t.Context(), c12UIN, 28052, 3, q.Token, c12Now, func(at string) error {
				if at == checkpoint {
					return injected
				}
				return nil
			})
			if !errors.Is(err, injected) {
				t.Fatal(err)
			}
			dolphinSaleAssert(t, store, 5, 7)
			result, err := store.SellPetCardCount(t.Context(), c12UIN, 28052, 3, q.Token, c12Now)
			if err != nil || result.Price != 4000 || result.Balance != 12007 || result.Replayed {
				t.Fatalf("retry after rollback %+v %v", result, err)
			}
		})
	}
}

func TestDolphinSaleCurrentPriceBalanceCap(t *testing.T) {
	store, _ := dolphinSaleFixture(t, game.MaxGameMoney-8000)
	q, err := store.QuotePetCardSaleCount(t.Context(), c12UIN, 28052, 3, c12Now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SellPetCardCount(t.Context(), c12UIN, 28052, 3, q.Token, c12Now); !errors.Is(err, ErrPetCardMoneyLimit) {
		t.Fatalf("balance overflow accepted: %v", err)
	}
	dolphinSaleAssert(t, store, 5, game.MaxGameMoney-8000)
	q, err = store.QuotePetCardSaleCount(t.Context(), c12UIN, 28052, 2, c12Now)
	if err != nil {
		t.Fatal(err)
	}
	result, err := store.SellPetCardCount(t.Context(), c12UIN, 28052, 2, q.Token, c12Now)
	if err != nil || result.Price != 4000 || result.Balance != game.MaxGameMoney || result.Item.NumOfItem != 3 {
		t.Fatalf("exact cap sale %+v %v", result, err)
	}
}
