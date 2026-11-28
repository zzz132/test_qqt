package persistence

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"qqtang/internal/game/moneyreward"
	"qqtang/internal/protocol/game"
)

func TestAdventureCoinOldSchemaMigrationKeepsReceiptsAndIndexes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old-coins.sqlite")
	s, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	p := game.DefaultPlayerProfile()
	p.GameInfo.Money = 0
	if err = s.Save(t.Context(), 1000001, p); err != nil {
		t.Fatal(err)
	}
	at := time.Now()
	token, journey := strings.Repeat("b", 64), strings.Repeat("a", 32)
	policy := moneyreward.Adventure{Ground: true, N: 8, DailyLimit: 50000, RoundLimit: 5000}
	if credit, e := s.ClaimAdventureCoin(t.Context(), 1000001, token, journey, policy, at); e != nil || credit.Awarded != 100 {
		t.Fatal(credit, e)
	}
	// Recreate the exact previous CHECK(<=100) while retaining a real claim.
	if _, err = s.db.Exec(`ALTER TABLE adventure_coin_claims RENAME TO old_coin_receipts;` +
		strings.Replace(adventureCoinClaimsSchema, "<= 500", "<= 100", 1) +
		`; INSERT INTO adventure_coin_claims SELECT * FROM old_coin_receipts; DROP TABLE old_coin_receipts; CREATE INDEX adventure_coin_journey ON adventure_coin_claims(journey,uin);`); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`CREATE TRIGGER coin_no_zero BEFORE INSERT ON adventure_coin_claims WHEN NEW.awarded=0 BEGIN SELECT RAISE(ABORT,'zero coin'); END`); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if s != nil {
			s.Close()
		}
	}()
	policy.CoinValue = 500
	if credit, e := s.ClaimAdventureCoin(t.Context(), 1000001, token, journey, policy, at); e != nil || credit.Awarded != 100 {
		t.Fatal("old replay changed", credit, e)
	}
	if credit, e := s.ClaimAdventureCoin(t.Context(), 1000001, strings.Repeat("c", 64), journey, policy, at); e != nil || credit.Awarded != 500 {
		t.Fatal(credit, e)
	}
	var objects int
	if err = s.db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE name IN ('adventure_coin_journey','coin_no_zero')`).Scan(&objects); err != nil || objects != 2 {
		t.Fatal(objects, err)
	}
	if got, e := s.Load(t.Context(), 1000001); e != nil || got.GameInfo.Money != 600 {
		t.Fatal(got.GameInfo.Money, e)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = OpenPlayerStore(path)
	if err != nil {
		t.Fatal("second normalization", err)
	}
	policy.CoinValue = 200
	if credit, e := s.ClaimAdventureCoin(t.Context(), 1000001, strings.Repeat("d", 64), journey, policy, at); e != nil || credit.Awarded != 200 {
		t.Fatal(credit, e)
	}
}

func TestAdventureGoldCoinPartialCapsMidnightAndInvalidValue(t *testing.T) {
	s, err := OpenPlayerStore(filepath.Join(t.TempDir(), "gold.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	p := game.DefaultPlayerProfile()
	p.GameInfo.Money = 0
	if err = s.Save(t.Context(), 1000001, p); err != nil {
		t.Fatal(err)
	}
	policy := moneyreward.Adventure{Ground: true, N: 8, DailyLimit: 700, RoundLimit: 750, CoinValue: 500}
	journey := strings.Repeat("a", 32)
	at := time.Date(2026, 11, 21, 23, 59, 0, 0, moneyreward.Beijing)
	for n, want := range []uint32{500, 200} {
		credit, e := s.ClaimAdventureCoin(t.Context(), 1000001, fmt.Sprintf("%064x", n+1), journey, policy, at)
		if e != nil || credit.Awarded != want {
			t.Fatal(credit, e)
		}
	}
	unused := fmt.Sprintf("%064x", 3)
	if _, err = s.ClaimAdventureCoin(t.Context(), 1000001, unused, journey, policy, at); !errors.Is(err, ErrAdventureCoinCap) {
		t.Fatal(err)
	}
	if credit, e := s.ClaimAdventureCoin(t.Context(), 1000001, unused, journey, policy, at.Add(2*time.Minute)); e != nil || credit.Awarded != 50 {
		t.Fatal(credit, e)
	}
	policy.CoinValue = 501
	if _, err = s.ClaimAdventureCoin(t.Context(), 1000001, fmt.Sprintf("%064x", 4), strings.Repeat("e", 32), policy, at.Add(2*time.Minute)); err == nil {
		t.Fatal("unsupported denomination accepted")
	}
	if got, e := s.Load(t.Context(), 1000001); e != nil || got.GameInfo.Money != 750 {
		t.Fatal(got.GameInfo.Money, e)
	}
}
