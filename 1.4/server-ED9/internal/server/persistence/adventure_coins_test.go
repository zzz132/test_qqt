package persistence

import (
	"errors"
	"fmt"
	"path/filepath"
	"qqtang/internal/game/moneyreward"
	"qqtang/internal/protocol/game"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestAdventureCoinDurableClaimCapsReplayAndMidnight(t *testing.T) {
	path := filepath.Join(t.TempDir(), "coins.sqlite")
	s, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	p := game.DefaultPlayerProfile()
	p.GameInfo.Money = 0
	p.Inventory = nil
	for _, uin := range []uint32{1000001, 1000002} {
		if err = s.Save(t.Context(), uin, p); err != nil {
			t.Fatal(err)
		}
	}
	policy := moneyreward.Adventure{Ground: true, N: 3, DailyLimit: 150, RoundLimit: 250}
	journey := strings.Repeat("a", 32)
	at := time.Date(2026, 11, 5, 23, 59, 0, 0, moneyreward.Beijing)
	claim := func(token string, uin uint32, when time.Time) MoneyCredit {
		t.Helper()
		c, e := s.ClaimAdventureCoin(t.Context(), uin, token, journey, policy, when)
		if e != nil {
			t.Fatal(e)
		}
		return c
	}
	token := strings.Repeat("b", 64)
	if c := claim(token, 1000001, at); c.Awarded != 100 {
		t.Fatal(c)
	}
	if c := claim(strings.Repeat("c", 64), 1000001, at); c.Awarded != 50 || c.DailyTotal != 150 {
		t.Fatal(c)
	}
	unclaimed := strings.Repeat("d", 64)
	if _, e := s.ClaimAdventureCoin(t.Context(), 1000001, unclaimed, journey, policy, at); !errors.Is(e, ErrAdventureCoinCap) {
		t.Fatal(e)
	}
	// A capped player must not consume the object: a teammate can still claim it.
	if c := claim(unclaimed, 1000002, at); c.Awarded != 100 {
		t.Fatal(c)
	}
	s.Close()
	s, err = OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if c := claim(token, 1000001, at.Add(2*time.Minute)); c.Awarded != 100 {
		t.Fatal(c)
	}
	if _, e := s.ClaimAdventureCoin(t.Context(), 1000002, token, journey, policy, at); e == nil {
		t.Fatal("changed recipient replay")
	}
	if c := claim(strings.Repeat("e", 64), 1000001, at.Add(2*time.Minute)); c.Awarded != 100 || c.DailyTotal != 100 {
		t.Fatal(c)
	}
	if _, e := s.ClaimAdventureCoin(t.Context(), 1000001, strings.Repeat("f", 64), journey, policy, at.Add(2*time.Minute)); !errors.Is(e, ErrAdventureCoinCap) {
		t.Fatal("round cap did not span midnight", e)
	}
	loaded, e := s.Load(t.Context(), 1000001)
	if e != nil || loaded.GameInfo.Money != 250 || len(loaded.Inventory) != 0 {
		t.Fatalf("%+v %v", loaded, e)
	}
	n, e := s.AdventureCoinTotal(t.Context(), 1000001, journey)
	if e != nil || n != 250 {
		t.Fatal(n, e)
	}
}

func TestAdventureCoinAtomicFailureAndCompetingCollectors(t *testing.T) {
	s, err := OpenPlayerStore(filepath.Join(t.TempDir(), "coins.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, uin := range []uint32{1000001, 1000002} {
		p := game.DefaultPlayerProfile()
		p.GameInfo.Money = 0
		if err = s.Save(t.Context(), uin, p); err != nil {
			t.Fatal(err)
		}
	}
	p := moneyreward.Adventure{Ground: true, N: 1, DailyLimit: 50000, RoundLimit: 5000}
	journey, token := strings.Repeat("a", 32), strings.Repeat("b", 64)
	if _, err = s.db.Exec(`CREATE TRIGGER fail_coin BEFORE INSERT ON adventure_coin_claims BEGIN SELECT RAISE(ABORT,'test'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ClaimAdventureCoin(t.Context(), 1000001, token, journey, p, time.Now()); err == nil {
		t.Fatal("failed claim committed")
	}
	loaded, err := s.Load(t.Context(), 1000001)
	if err != nil || loaded.GameInfo.Money != 0 {
		t.Fatal(loaded.GameInfo.Money, err)
	}
	daily, err := s.AdventureDailyMoneyEarned(t.Context(), 1000001, moneyreward.Day(time.Now()))
	if err != nil || daily != 0 {
		t.Fatal(daily, err)
	}
	if _, err = s.db.Exec(`DROP TRIGGER fail_coin`); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for _, uin := range []uint32{1000001, 1000002} {
		wg.Add(1)
		go func(u uint32) {
			defer wg.Done()
			_, e := s.ClaimAdventureCoin(t.Context(), u, token, journey, p, time.Now())
			results <- e
		}(uin)
	}
	wg.Wait()
	close(results)
	success := 0
	for e := range results {
		if e == nil {
			success++
		}
	}
	if success != 1 {
		t.Fatal("competing winners", success)
	}
	var sum uint32
	for _, uin := range []uint32{1000001, 1000002} {
		v, e := s.Load(t.Context(), uin)
		if e != nil {
			t.Fatal(e)
		}
		sum += v.GameInfo.Money
	}
	if sum != 100 {
		t.Fatal(sum)
	}
	// Wallet cap allows a final partial credit without inventing a full coin.
	loaded.GameInfo.Money = game.MaxGameMoney - 20
	if err = s.Save(t.Context(), 1000001, loaded); err != nil {
		t.Fatal(err)
	}
	c, err := s.ClaimAdventureCoin(t.Context(), 1000001, fmt.Sprintf("%064x", 9), journey, p, time.Now())
	if err != nil || c.Awarded != 20 {
		t.Fatal(c, err)
	}
}
