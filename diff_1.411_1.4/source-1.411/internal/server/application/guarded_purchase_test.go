package application

import (
	"context"
	"errors"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"qqtang/internal/game/itemcatalog"
	"qqtang/internal/game/shopcatalog"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func guardedPurchaseFixture(t *testing.T) (*PlayerService, *persistence.PlayerStore, *shopcatalog.Catalog) {
	t.Helper()
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "guarded.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	service, err := NewPlayerService(store, nil)
	if err != nil {
		t.Fatal(err)
	}
	seed := game.DefaultPlayerProfile()
	seed.GameInfo.Money = 5000
	if _, err := service.LoadOrCreate(t.Context(), 1000001, seed); err != nil {
		t.Fatal(err)
	}
	catalog, err := shopcatalog.NewCatalog(848,
		[]itemcatalog.RegistryEntry{{ItemID: 20043, Category: "bomb", ResourceID: 1, Name: "测试泡泡"}},
		[]itemcatalog.CommodityEntry{{CommodityID: 90001, Category: "bomb", ResourceID: 1, Name: "测试泡泡[5个"}}, 10)
	if err != nil {
		t.Fatal(err)
	}
	return service, store, catalog
}

func TestGuardedPurchaseRechecksRevocationAfterAccountQueue(t *testing.T) {
	service, store, catalog := guardedPurchaseFixture(t)
	unlock := service.lockPlayer(1000001)
	var revoked atomic.Bool
	authorizationCalled := make(chan struct{}, 1)
	started, done := make(chan struct{}), make(chan error, 1)
	go func() {
		close(started)
		_, err := service.PurchaseCommodityQuantityGuarded(t.Context(), 1000001, catalog, 90001, PaymentGameMoney, false, 1, func() (func(), error) {
			authorizationCalled <- struct{}{}
			if revoked.Load() {
				return nil, errors.New("login revoked while queued")
			}
			return func() {}, nil
		})
		done <- err
	}()
	<-started
	select {
	case <-authorizationCalled:
		unlock()
		<-done
		t.Fatal("authorization ran before the account lock")
	case <-time.After(20 * time.Millisecond):
	}
	revoked.Store(true)
	unlock()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("revoked queued purchase accepted")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("queued purchase did not finish")
	}
	profile, err := store.Load(t.Context(), 1000001)
	if err != nil {
		t.Fatal(err)
	}
	if profile.GameInfo.Money != 5000 || len(profile.Inventory) != 0 {
		t.Fatal("revoked request changed wallet or inventory")
	}
}

type guardedPurchaseRepository struct {
	*persistence.PlayerStore
	active *bool
	fail   bool
	t      *testing.T
}

func (r *guardedPurchaseRepository) PurchaseInventoryItem(ctx context.Context, uin uint32, item game.ItemInfo, price uint32, stackable bool) (game.PlayerProfile, error) {
	if !*r.active {
		r.t.Error("authorization lease missing before SQL purchase")
	}
	if r.fail {
		return game.PlayerProfile{}, errors.New("injected repository rejection")
	}
	profile, err := r.PlayerStore.PurchaseInventoryItem(ctx, uin, item, price, stackable)
	if !*r.active {
		r.t.Error("authorization released before SQL transaction finished")
	}
	return profile, err
}

func TestGuardedPurchaseReleaseSpansCommitAndRepositoryFailure(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(map[bool]string{false: "commit", true: "repository_error"}[fail], func(t *testing.T) {
			service, store, catalog := guardedPurchaseFixture(t)
			active, releases := false, 0
			service.repository = &guardedPurchaseRepository{PlayerStore: store, active: &active, fail: fail, t: t}
			result, err := service.PurchaseCommodityQuantityGuarded(t.Context(), 1000001, catalog, 90001, PaymentGameMoney, false, 1, func() (func(), error) {
				active = true
				return func() {
					active = false
					releases++
					profile, err := store.Load(t.Context(), 1000001)
					if err != nil {
						t.Error(err)
						return
					}
					if fail {
						if profile.GameInfo.Money != 5000 || len(profile.Inventory) != 0 {
							t.Error("failed purchase mutated account")
						}
					} else if profile.GameInfo.Money != 4000 || len(profile.Inventory) != 1 || profile.Inventory[0].NumOfItem != 5 {
						t.Error("lease released before durable debit and inventory grant")
					}
				}, nil
			})
			if fail && err == nil || !fail && (err != nil || result.Status != PurchaseSuccess) {
				t.Fatalf("unexpected result %+v, %v", result, err)
			}
			if active || releases != 1 {
				t.Fatal("purchase did not release its lease exactly once")
			}
		})
	}
}

func TestGuardedPurchaseDurableBanRejectsAfterAuthorization(t *testing.T) {
	service, store, catalog := guardedPurchaseFixture(t)
	releases := 0
	_, err := service.PurchaseCommodityQuantityGuarded(t.Context(), 1000001, catalog, 90001, PaymentGameMoney, false, 1, func() (func(), error) {
		profile, err := store.Load(t.Context(), 1000001)
		if err != nil {
			return nil, err
		}
		profile.BannedUntil = time.Now().Add(time.Hour).Unix()
		if err = store.Save(t.Context(), 1000001, profile); err != nil {
			return nil, err
		}
		return func() { releases++ }, nil
	})
	if err == nil {
		t.Fatal("durable ban allowed a transaction despite live authorization")
	}
	profile, err := store.Load(t.Context(), 1000001)
	if err != nil {
		t.Fatal(err)
	}
	if releases != 1 || profile.GameInfo.Money != 5000 || len(profile.Inventory) != 0 {
		t.Fatal("banned purchase changed account or leaked authorization lease")
	}
	profile.BannedUntil = time.Now().Add(-time.Second).Unix()
	if err = store.Save(t.Context(), 1000001, profile); err != nil {
		t.Fatal(err)
	}
	result, err := service.PurchaseCommodityQuantityGuarded(t.Context(), 1000001, catalog, 90001, PaymentGameMoney, false, 1, func() (func(), error) { return func() {}, nil })
	if err != nil || result.Status != PurchaseSuccess {
		t.Fatal("expired ban still prevented purchase", err)
	}
}
