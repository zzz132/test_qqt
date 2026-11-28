package application

import (
	"context"
	"path/filepath"
	"sync"
	"testing"

	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestC12PetCardSaleSharesAccountLockWithProfileEdits(t *testing.T) {
	s, e := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "sales.sqlite"))
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	const uin uint32 = 1000120
	p := game.DefaultPlayerProfile()
	p.GameInfo.Money = 0
	p.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(28047, 2)}
	if e = s.Save(t.Context(), uin, p); e != nil {
		t.Fatal(e)
	}
	service, e := NewPlayerService(s, nil)
	if e != nil {
		t.Fatal(e)
	}
	q, e := service.QuotePetCardSale(t.Context(), uin, 28047)
	if e != nil {
		t.Fatal(e)
	}
	var wg sync.WaitGroup
	errs := make(chan error, 20)
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			if n%2 == 0 {
				_, _, e := service.SellPetCard(context.Background(), uin, 28047, q.Token)
				errs <- e
			} else {
				_, e := service.UpdateProfile(context.Background(), uin, func(p *game.PlayerProfile) error { p.GameInfo.Money++; return nil })
				errs <- e
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		if e != nil {
			t.Fatal(e)
		}
	}
	r, p, e := service.SellPetCard(t.Context(), uin, 28047, q.Token)
	if e != nil {
		t.Fatal(e)
	}
	if !r.Replayed || r.Balance != 40010 || p.GameInfo.Money != 40010 || r.Item.NumOfItem != 1 {
		t.Fatalf("lost profile update/replay: %+v %+v", r, p.GameInfo)
	}
}

func TestC12PetCardSaleDelayedProjectionReadsCurrentState(t *testing.T) {
	s, e := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "sales.sqlite"))
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	const uin uint32 = 1000120
	p := game.DefaultPlayerProfile()
	p.GameInfo.Money = 0
	p.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(28047, 2)}
	if e = s.Save(t.Context(), uin, p); e != nil {
		t.Fatal(e)
	}
	service, e := NewPlayerService(s, nil)
	if e != nil {
		t.Fatal(e)
	}
	q, e := service.QuotePetCardSale(t.Context(), uin, 28047)
	if e != nil {
		t.Fatal(e)
	}
	if _, _, e = service.SellPetCard(t.Context(), uin, 28047, q.Token); e != nil {
		t.Fatal(e)
	}
	q, e = service.QuotePetCardSale(t.Context(), uin, 28047)
	if e != nil {
		t.Fatal(e)
	}
	if _, _, e = service.SellPetCard(t.Context(), uin, 28047, q.Token); e != nil {
		t.Fatal(e)
	}
	calls := 0
	e = service.WithPetCardSaleProjection(t.Context(), uin, 28047, func(p game.PlayerProfile, i game.ItemInfo) {
		calls++
		if p.GameInfo.Money != 80000 || i.NumOfItem != 0 {
			t.Errorf("stale publication money %d item %+v", p.GameInfo.Money, i)
		}
	})
	if e != nil || calls != 1 {
		t.Fatal("projection", calls, e)
	}
}
