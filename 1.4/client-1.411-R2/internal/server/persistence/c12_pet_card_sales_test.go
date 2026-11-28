package persistence

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	"qqtang/internal/game/petplan"
	"qqtang/internal/protocol/game"
)

const c12UIN uint32 = 1000120

var c12Now = time.Unix(1800000000, 0)

func c12Fixture(t *testing.T, quantity, money uint32) (*PlayerStore, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "sales.sqlite")
	store, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	p := game.DefaultPlayerProfile()
	p.GameInfo.Money = money
	p.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(28047, quantity)}
	if err := store.Save(t.Context(), c12UIN, p); err != nil {
		t.Fatal(err)
	}
	return store, path
}
func c12Quote(t *testing.T, s *PlayerStore, id uint16) PetCardSaleQuote {
	t.Helper()
	q, e := s.QuotePetCardSale(t.Context(), c12UIN, id, c12Now)
	if e != nil {
		t.Fatal(e)
	}
	return q
}
func c12Assert(t *testing.T, s *PlayerStore, quantity, money uint32) {
	t.Helper()
	p, e := s.Load(t.Context(), c12UIN)
	if e != nil {
		t.Fatal(e)
	}
	n := uint32(0)
	for _, i := range p.Inventory {
		if i.ItemID == 28047 {
			n = i.NumOfItem
		}
	}
	if n != quantity || p.GameInfo.Money != money {
		t.Fatalf("state quantity=%d money=%d, want %d/%d", n, p.GameInfo.Money, quantity, money)
	}
}

func TestC12PetCardSaleEveryRankAndActivePetPreserved(t *testing.T) {
	for rank, price := range map[petplan.Rank]uint32{petplan.RankS: 40000, petplan.RankA: 800, petplan.RankB: 800, petplan.RankC: 200, petplan.RankD: 100} {
		t.Run(string(rank), func(t *testing.T) {
			s, _ := c12Fixture(t, 1, 0)
			card := petplan.ByRank(rank)[0]
			if e := s.SetInventoryItem(t.Context(), c12UIN, game.NewPermanentItemInfo(card.CardItemID, 2)); e != nil {
				t.Fatal(e)
			}
			pet, e := s.GrantPet(t.Context(), c12UIN, card.PetTypeID, card.Name)
			if e != nil {
				t.Fatal(e)
			}
			if _, e = s.SetPetActive(t.Context(), c12UIN, pet.PetID, true); e != nil {
				t.Fatal(e)
			}
			before, e := s.ListPets(t.Context(), c12UIN)
			if e != nil {
				t.Fatal(e)
			}
			codexBefore, e := s.ListPetCodexAt(t.Context(), c12UIN, c12Now)
			if e != nil {
				t.Fatal(e)
			}
			q := c12Quote(t, s, card.CardItemID)
			r, e := s.SellPetCard(t.Context(), c12UIN, card.CardItemID, q.Token, c12Now)
			if e != nil {
				t.Fatal(e)
			}
			if r.Price != price || r.Balance != price || r.Item.NumOfItem != 1 || r.Replayed {
				t.Fatalf("sale %+v", r)
			}
			after, e := s.ListPets(t.Context(), c12UIN)
			if e != nil || !reflect.DeepEqual(before, after) {
				t.Fatalf("active pet changed: %+v %v", after, e)
			}
			codexAfter, e := s.ListPetCodexAt(t.Context(), c12UIN, c12Now)
			if e != nil || !reflect.DeepEqual(codexBefore, codexAfter) {
				t.Fatal("codex changed", e)
			}
		})
	}
}

func TestC12PetCardSaleRejectsUnknownProtectedAndMissing(t *testing.T) {
	for name, modify := range map[string]func(*game.ItemInfo){
		"zero-quantity-row": func(i *game.ItemInfo) { i.NumOfItem = 0 },
		"missing-row":       func(i *game.ItemInfo) { i.NumOfItem = 0 }, "active": func(i *game.ItemInfo) { i.ItemStatus = 1 },
		"collected": func(i *game.ItemInfo) { i.ItemStatus = 2 }, "unknown-status": func(i *game.ItemInfo) { i.ItemStatus = 128 },
		"role": func(i *game.ItemInfo) { i.ItemRoleID = 1 }, "effect": func(i *game.ItemInfo) { i.ItemEffect = 1 },
		"color": func(i *game.ItemInfo) { i.ItemColor = 1 }, "timed": func(i *game.ItemInfo) { i.BuyTime = 1; i.AvailPeriod = 3600 },
		"unset-period": func(i *game.ItemInfo) { i.AvailPeriod = 0 },
		"active-timed": func(i *game.ItemInfo) { i.BuyTime = uint32(c12Now.Unix()); i.AvailPeriod = 3600 },
		"legacy-zero-buy-time-with-finite-period": func(i *game.ItemInfo) { i.BuyTime = 0; i.AvailPeriod = 3600 },
	} {
		t.Run(name, func(t *testing.T) {
			s, _ := c12Fixture(t, 2, 15)
			q := c12Quote(t, s, 28047)
			i := game.NewPermanentItemInfo(28047, 2)
			modify(&i)
			// SetInventoryItem intentionally normalizes terms to permanent; write the
			// exact stored fixture here so timed/unknown-period cases are meaningful.
			if _, e := s.db.ExecContext(t.Context(), `UPDATE player_inventory SET quantity=?,item_status=?,item_role_id=?,item_effect=?,item_color=?,buy_time=?,available_period=? WHERE uin=? AND item_id=?`, i.NumOfItem, i.ItemStatus, i.ItemRoleID, i.ItemEffect, i.ItemColor, i.BuyTime, i.AvailPeriod, c12UIN, i.ItemID); e != nil {
				t.Fatal(e)
			}
			// Main's corrupt zero-quantity row and a normally exhausted (absent)
			// stack are distinct rejection cases; preserve both.
			if name == "missing-row" {
				if _, e := s.db.ExecContext(t.Context(), `DELETE FROM player_inventory WHERE uin=? AND item_id=?`, c12UIN, i.ItemID); e != nil {
					t.Fatal(e)
				}
			}
			if _, e := s.SellPetCard(t.Context(), c12UIN, 28047, q.Token, c12Now); e == nil {
				t.Fatal("protected card sold")
			}
			if _, e := s.QuotePetCardSale(t.Context(), c12UIN, 28047, c12Now); e == nil {
				t.Fatal("protected card quoted")
			}
			// A deliberately corrupt zero-quantity fixture cannot be loaded as a valid
			// account. Check the unchanged durable wallet directly in this rejection case.
			var encoded string
			e := s.db.QueryRowContext(t.Context(), `SELECT profile_json FROM local_players WHERE uin=?`, c12UIN).Scan(&encoded)
			var p game.PlayerProfile
			if e == nil {
				e = json.Unmarshal([]byte(encoded), &p)
			}
			if e != nil || p.GameInfo.Money != 15 {
				t.Fatal("rejection credited money", e)
			}
			if name == "missing-row" {
				c12Assert(t, s, 0, 15)
			}
		})
	}
	s, _ := c12Fixture(t, 1, 0)
	for _, id := range []uint16{0, 25909, 65535, 20043} {
		if _, e := s.QuotePetCardSale(t.Context(), c12UIN, id, c12Now); e == nil {
			t.Fatal("invalid card quoted", id)
		}
	}
	c12Assert(t, s, 1, 0)
}

func TestC12PetCardSaleReplayRestartAndCurrentProjection(t *testing.T) {
	s, path := c12Fixture(t, 2, 7)
	q := c12Quote(t, s, 28047)
	if _, e := s.SellPetCard(t.Context(), c12UIN, 28047, q.Token, c12Now); e != nil {
		t.Fatal(e)
	}
	if e := s.Close(); e != nil {
		t.Fatal(e)
	}
	s, e := OpenPlayerStore(path)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	r, e := s.SellPetCard(t.Context(), c12UIN, 28047, q.Token, c12Now.Add(time.Hour))
	if e != nil || !r.Replayed {
		t.Fatalf("replay %+v %v", r, e)
	}
	c12Assert(t, s, 1, 40007)
	q2 := c12Quote(t, s, 28047)
	if _, e = s.SellPetCard(t.Context(), c12UIN, 28047, q2.Token, c12Now); e != nil {
		t.Fatal(e)
	}
	r, e = s.SellPetCard(t.Context(), c12UIN, 28047, q.Token, c12Now)
	if e != nil || r.Balance != 80007 || r.Item.NumOfItem != 0 {
		t.Fatalf("replay returned stale snapshot %+v %v", r, e)
	}
}

func TestC12PetCardSaleRejectsTokenConflictExpiryAndOverflow(t *testing.T) {
	s, _ := c12Fixture(t, 1, game.MaxGameMoney-100)
	q := c12Quote(t, s, 28047)
	for _, step := range []struct {
		name  string
		uin   uint32
		id    uint16
		token string
		now   time.Time
		want  error
	}{
		{"account", c12UIN + 1, 28047, q.Token, c12Now, ErrPetCardQuote},
		{"id", c12UIN, 28048, q.Token, c12Now, ErrPetCardQuote},
		{"malformed", c12UIN, 28047, "x", c12Now, ErrPetCardQuote},
		{"expired", c12UIN, 28047, q.Token, c12Now.Add(2 * time.Minute), ErrPetCardQuote},
		{"overflow", c12UIN, 28047, q.Token, c12Now, ErrPetCardMoneyLimit},
	} {
		t.Run(step.name, func(t *testing.T) {
			_, e := s.SellPetCard(t.Context(), step.uin, step.id, step.token, step.now)
			if !errors.Is(e, step.want) {
				t.Fatalf("error %v want %v", e, step.want)
			}
		})
	}
	q2 := c12Quote(t, s, 28047)
	if q.Token == q2.Token {
		t.Fatal("token reused")
	}
	if _, e := s.SellPetCard(t.Context(), c12UIN, 28047, q.Token, c12Now); !errors.Is(e, ErrPetCardQuote) {
		t.Fatal("superseded quote accepted", e)
	}
	c12Assert(t, s, 1, game.MaxGameMoney-100)
	var count int
	if e := s.db.QueryRow(`SELECT count(*) FROM pet_card_sales WHERE completed=0`).Scan(&count); e != nil || count != 1 {
		t.Fatal("pending quotes unbounded", count, e)
	}
}

func TestC12PetCardSaleRollbackAtEveryWriteAndLostCommitResponse(t *testing.T) {
	for _, phase := range []string{"inventory", "balance", "receipt", "committed"} {
		t.Run(phase, func(t *testing.T) {
			s, _ := c12Fixture(t, 1, 0)
			q := c12Quote(t, s, 28047)
			_, e := s.sellPetCard(t.Context(), c12UIN, 28047, q.Token, c12Now, func(p string) error {
				if p == phase {
					return fmt.Errorf("injected %s", p)
				}
				return nil
			})
			if e == nil {
				t.Fatal("fault not injected")
			}
			if phase == "committed" {
				c12Assert(t, s, 0, 40000)
			} else {
				c12Assert(t, s, 1, 0)
			}
			r, e := s.SellPetCard(t.Context(), c12UIN, 28047, q.Token, c12Now)
			if e != nil || r.Replayed != (phase == "committed") {
				t.Fatalf("retry %+v %v", r, e)
			}
			c12Assert(t, s, 0, 40000)
		})
	}
}

func TestC12PetCardSaleConcurrentReplayAndLastCard(t *testing.T) {
	for _, same := range []bool{true, false} {
		t.Run(fmt.Sprint(same), func(t *testing.T) {
			s, _ := c12Fixture(t, 1, 0)
			q := c12Quote(t, s, 28047)
			var wg sync.WaitGroup
			var mu sync.Mutex
			sales := 0
			start := make(chan struct{})
			for i := 0; i < 24; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					<-start
					token := q.Token
					if !same {
						next, e := s.QuotePetCardSale(context.Background(), c12UIN, 28047, c12Now)
						if e != nil {
							return
						}
						token = next.Token
					}
					r, e := s.SellPetCard(context.Background(), c12UIN, 28047, token, c12Now)
					if e == nil && !r.Replayed {
						mu.Lock()
						sales++
						mu.Unlock()
					}
				}()
			}
			close(start)
			wg.Wait()
			if sales != 1 {
				t.Fatalf("completed %d sales", sales)
			}
			c12Assert(t, s, 0, 40000)
		})
	}
}

func TestC12PetCardSaleCrashRestart(t *testing.T) {
	if phase := os.Getenv("C12_CRASH_PHASE"); phase != "" {
		s, e := OpenPlayerStore(os.Getenv("C12_CRASH_DB"))
		if e != nil {
			t.Fatal(e)
		}
		_, e = s.sellPetCard(context.Background(), c12UIN, 28047, os.Getenv("C12_CRASH_TOKEN"), c12Now, func(p string) error {
			if p == phase {
				os.Exit(73)
			}
			return nil
		})
		t.Fatalf("child did not exit: %v", e)
	}
	for _, phase := range []string{"inventory", "balance", "receipt", "committed"} {
		t.Run(phase, func(t *testing.T) {
			s, path := c12Fixture(t, 1, 0)
			q := c12Quote(t, s, 28047)
			s.Close()
			cmd := exec.Command(os.Args[0], "-test.run=^TestC12PetCardSaleCrashRestart$")
			cmd.Env = append(os.Environ(), "C12_CRASH_PHASE="+phase, "C12_CRASH_DB="+path, "C12_CRASH_TOKEN="+q.Token)
			output, e := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(e, &exit) || exit.ExitCode() != 73 {
				t.Fatalf("child exit %v: %s", e, output)
			}
			reopened, e := OpenPlayerStore(path)
			if e != nil {
				t.Fatal(e)
			}
			defer reopened.Close()
			if phase == "committed" {
				c12Assert(t, reopened, 0, 40000)
			} else {
				c12Assert(t, reopened, 1, 0)
			}
			r, e := reopened.SellPetCard(t.Context(), c12UIN, 28047, q.Token, c12Now)
			if e != nil || r.Replayed != (phase == "committed") {
				t.Fatalf("restart retry %+v %v", r, e)
			}
			c12Assert(t, reopened, 0, 40000)
		})
	}
}

func TestC12PetCardSaleRejectsEquippedLoadoutAndLeavesOtherCards(t *testing.T) {
	s, _ := c12Fixture(t, 2, 0)
	q := c12Quote(t, s, 28047)
	if _, e := s.db.ExecContext(t.Context(), `INSERT INTO player_loadouts(uin,role_id,slot,item_id) VALUES(?,1,'fixture',28047)`, c12UIN); e != nil {
		t.Fatal(e)
	}
	if _, e := s.SellPetCard(t.Context(), c12UIN, 28047, q.Token, c12Now); !errors.Is(e, ErrPetCardNotSellable) {
		t.Fatal("equipped card accepted", e)
	}
	if _, e := s.QuotePetCardSale(t.Context(), c12UIN, 28047, c12Now); !errors.Is(e, ErrPetCardNotSellable) {
		t.Fatal("equipped card quoted", e)
	}
	if _, e := s.db.ExecContext(t.Context(), `DELETE FROM player_loadouts WHERE uin=?`, c12UIN); e != nil {
		t.Fatal(e)
	}
	if e := s.SetInventoryItem(t.Context(), c12UIN, game.NewPermanentItemInfo(28074, 3)); e != nil {
		t.Fatal(e)
	}
	if _, e := s.SellPetCard(t.Context(), c12UIN, 28047, q.Token, c12Now); e != nil {
		t.Fatal(e)
	}
	c12Assert(t, s, 1, 40000)
	item, found, e := s.InventoryItem(t.Context(), c12UIN, 28074)
	if e != nil || !found || item.NumOfItem != 3 {
		t.Fatalf("other card changed %+v %t %v", item, found, e)
	}
}

func TestC12PetCardSalePermanentCardRetainsPurchaseTimestamp(t *testing.T) {
	for _, buyTime := range []uint32{1, uint32(c12Now.Unix()), ^uint32(0)} {
		t.Run(fmt.Sprint(buyTime), func(t *testing.T) {
			s, _ := c12Fixture(t, 2, 7)
			// Historic imports preserve a purchase timestamp even for permanent cards.
			if _, e := s.db.ExecContext(t.Context(), `UPDATE player_inventory SET buy_time=? WHERE uin=? AND item_id=28047`, buyTime, c12UIN); e != nil {
				t.Fatal(e)
			}
			q := c12Quote(t, s, 28047)
			r, e := s.SellPetCard(t.Context(), c12UIN, 28047, q.Token, c12Now)
			if e != nil || r.Balance != 40007 || r.Item.NumOfItem != 1 || r.Item.BuyTime != buyTime || r.Item.AvailPeriod != game.LocalPermanentAvailablePeriod {
				t.Fatalf("permanent sale %+v %v", r, e)
			}
			stored, found, e := s.InventoryItem(t.Context(), c12UIN, 28047)
			if e != nil || !found || stored.BuyTime != buyTime || stored.AvailPeriod != game.LocalPermanentAvailablePeriod || stored.NumOfItem != 1 {
				t.Fatalf("purchase metadata changed %+v %t %v", stored, found, e)
			}
			replay, e := s.SellPetCard(t.Context(), c12UIN, 28047, q.Token, c12Now)
			if e != nil || !replay.Replayed || replay.Balance != 40007 || replay.Item.BuyTime != buyTime {
				t.Fatalf("permanent replay %+v %v", replay, e)
			}
		})
	}
}
