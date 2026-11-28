package application

import (
	"context"
	"path/filepath"
	"sync"
	"testing"

	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestPetCardSaleCountSharesAccountLockAndDurableReplay(t *testing.T) {
	s, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "sales.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	const uin uint32 = 1000120
	p := game.DefaultPlayerProfile()
	p.GameInfo.Money = 0
	p.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(28047, 5)}
	if err := s.Save(t.Context(), uin, p); err != nil {
		t.Fatal(err)
	}
	service, err := NewPlayerService(s, nil)
	if err != nil {
		t.Fatal(err)
	}
	q, err := service.QuotePetCardSaleCount(t.Context(), uin, 28047, 3)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errs := make(chan error, 20)
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			if n%2 == 0 {
				_, _, err := service.SellPetCardCount(context.Background(), uin, 28047, 3, q.Token)
				errs <- err
			} else {
				_, err := service.UpdateProfile(context.Background(), uin, func(p *game.PlayerProfile) error { p.GameInfo.Money++; return nil })
				errs <- err
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	r, p, err := service.SellPetCardCount(t.Context(), uin, 28047, 3, q.Token)
	if err != nil || !r.Replayed || r.Count != 3 || r.Balance != 120010 || p.GameInfo.Money != 120010 || r.Item.NumOfItem != 2 {
		t.Fatalf("concurrent batch/replay %+v money %d %v", r, p.GameInfo.Money, err)
	}
}
