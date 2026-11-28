package persistence

import (
	"errors"
	"testing"
	"time"

	"qqtang/internal/game/petplan"
	"qqtang/internal/protocol/game"
)

func TestPetCardSaleCountAllRanks(t *testing.T) {
	for rank, price := range map[petplan.Rank]uint32{petplan.RankS: 40000, petplan.RankA: 800, petplan.RankB: 800, petplan.RankC: 200, petplan.RankD: 100} {
		t.Run(string(rank), func(t *testing.T) {
			s, _ := c12Fixture(t, 1, 7)
			card := petplan.ByRank(rank)[0]
			if err := s.SetInventoryItem(t.Context(), c12UIN, game.NewPermanentItemInfo(card.CardItemID, 5)); err != nil {
				t.Fatal(err)
			}
			q, err := s.QuotePetCardSaleCount(t.Context(), c12UIN, card.CardItemID, 3, c12Now)
			if err != nil || q.Count != 3 || q.Quantity != 5 || q.Price != price {
				t.Fatalf("quote %+v %v", q, err)
			}
			for replay := 0; replay < 2; replay++ {
				r, err := s.SellPetCardCount(t.Context(), c12UIN, card.CardItemID, 3, q.Token, c12Now.Add(time.Duration(replay)*time.Hour))
				if err != nil || r.Count != 3 || r.Item.NumOfItem != 2 || r.Balance != 7+3*price || r.Replayed != (replay == 1) {
					t.Fatalf("sale %+v %v", r, err)
				}
			}
		})
	}
}

func TestPetCardSaleCountRejectsChangedCountStockAndMoney(t *testing.T) {
	s, _ := c12Fixture(t, 5, 7)
	for _, count := range []uint32{0, 100000, 4294967295} {
		if _, err := s.QuotePetCardSaleCount(t.Context(), c12UIN, 28047, count, c12Now); !errors.Is(err, ErrPetCardSaleCount) {
			t.Fatalf("count %d: %v", count, err)
		}
	}
	if _, err := s.QuotePetCardSaleCount(t.Context(), c12UIN, 28047, 6, c12Now); !errors.Is(err, ErrInventoryItemMissing) {
		t.Fatal(err)
	}
	q, err := s.QuotePetCardSaleCount(t.Context(), c12UIN, 28047, 3, c12Now)
	if err != nil {
		t.Fatal(err)
	}
	for _, count := range []uint32{1, 2, 4} {
		if _, err := s.SellPetCardCount(t.Context(), c12UIN, 28047, count, q.Token, c12Now); !errors.Is(err, ErrPetCardQuote) {
			t.Fatalf("changed count %d: %v", count, err)
		}
	}
	c12Assert(t, s, 5, 7)
	if err := s.SetInventoryItem(t.Context(), c12UIN, game.NewPermanentItemInfo(28047, 2)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SellPetCardCount(t.Context(), c12UIN, 28047, 3, q.Token, c12Now); !errors.Is(err, ErrInventoryItemMissing) {
		t.Fatal(err)
	}
	c12Assert(t, s, 2, 7)
	p, err := s.Load(t.Context(), c12UIN)
	if err != nil {
		t.Fatal(err)
	}
	p.GameInfo.Money = game.MaxGameMoney - 80000
	p.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(28047, 99999)}
	if err := s.Save(t.Context(), c12UIN, p); err != nil {
		t.Fatal(err)
	}
	for _, count := range []uint32{3, 99999} {
		q, err := s.QuotePetCardSaleCount(t.Context(), c12UIN, 28047, count, c12Now)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.SellPetCardCount(t.Context(), c12UIN, 28047, count, q.Token, c12Now); !errors.Is(err, ErrPetCardMoneyLimit) {
			t.Fatal(err)
		}
		c12Assert(t, s, 99999, game.MaxGameMoney-80000)
	}
}

func TestPetCardSaleCountFaultAtomicityAndRestartReplay(t *testing.T) {
	for _, at := range []string{"inventory", "balance", "receipt", "committed"} {
		t.Run(at, func(t *testing.T) {
			s, path := c12Fixture(t, 5, 7)
			q, err := s.QuotePetCardSaleCount(t.Context(), c12UIN, 28047, 3, c12Now)
			if err != nil {
				t.Fatal(err)
			}
			injected := errors.New("lost response or transaction failure")
			_, err = s.sellPetCardCount(t.Context(), c12UIN, 28047, 3, q.Token, c12Now, func(stage string) error {
				if stage == at {
					return injected
				}
				return nil
			})
			if !errors.Is(err, injected) {
				t.Fatal(err)
			}
			if at == "committed" {
				c12Assert(t, s, 2, 120007)
			} else {
				c12Assert(t, s, 5, 7)
			}
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			reopened, err := OpenPlayerStore(path)
			if err != nil {
				t.Fatal(err)
			}
			defer reopened.Close()
			r, err := reopened.SellPetCardCount(t.Context(), c12UIN, 28047, 3, q.Token, c12Now)
			if err != nil || r.Replayed != (at == "committed") {
				t.Fatalf("retry %+v %v", r, err)
			}
			c12Assert(t, reopened, 2, 120007)
			if _, err := reopened.SellPetCard(t.Context(), c12UIN, 28047, q.Token, c12Now); !errors.Is(err, ErrPetCardQuote) {
				t.Fatal("legacy single-card replay accepted batch token", err)
			}
		})
	}
}

func TestPetCardSaleCountMigratesLegacyReceipts(t *testing.T) {
	s, path := c12Fixture(t, 5, 7)
	q := c12Quote(t, s, 28047)
	if _, err := s.SellPetCard(t.Context(), c12UIN, 28047, q.Token, c12Now); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`ALTER TABLE pet_card_sales DROP COLUMN sale_count`); err != nil {
		t.Fatal(err)
	}
	s.Close()
	reopened, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	r, err := reopened.SellPetCard(t.Context(), c12UIN, 28047, q.Token, c12Now.Add(time.Hour))
	if err != nil || !r.Replayed || r.Count != 1 {
		t.Fatalf("legacy replay %+v %v", r, err)
	}
	c12Assert(t, reopened, 4, 40007)
}

func TestPetCardSaleCountMaximumAndFullStackRemoval(t *testing.T) {
	s, _ := c12Fixture(t, 1, 0)
	card := petplan.ByRank(petplan.RankD)[0]
	if err := s.SetInventoryItem(t.Context(), c12UIN, game.NewPermanentItemInfo(card.CardItemID, 99999)); err != nil {
		t.Fatal(err)
	}
	q, err := s.QuotePetCardSaleCount(t.Context(), c12UIN, card.CardItemID, 99999, c12Now)
	if err != nil {
		t.Fatal(err)
	}
	r, err := s.SellPetCardCount(t.Context(), c12UIN, card.CardItemID, 99999, q.Token, c12Now)
	if err != nil || r.Balance != 9999900 || r.Item.NumOfItem != 0 {
		t.Fatalf("maximum %+v %v", r, err)
	}
	var rows int
	if err := s.db.QueryRow(`SELECT count(*) FROM player_inventory WHERE uin=? AND item_id=?`, c12UIN, card.CardItemID).Scan(&rows); err != nil || rows != 0 {
		t.Fatalf("exhausted row %d %v", rows, err)
	}
}
