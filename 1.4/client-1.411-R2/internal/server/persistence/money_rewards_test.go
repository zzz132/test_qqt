package persistence

import (
	"errors"
	"qqtang/internal/protocol/game"
	"strings"
	"testing"
)

func TestMoneyAtomicQuotaBucketsRollbackAndReplay(t *testing.T) {
	s := newRankingTestStore(t)
	saveRankingTestProfile(t, s, 1, 0, 0)
	p, err := s.Load(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	p.GameInfo.Money = 0
	if err = s.Save(t.Context(), 1, p); err != nil {
		t.Fatal(err)
	}
	nonce := strings.Repeat("d", 32)
	apply := func(id, requested, limit uint32, bucket, day string) (MoneyCredit, error) {
		p, e := s.Load(t.Context(), 1)
		if e != nil {
			return MoneyCredit{}, e
		}
		p.GameInfo.Money += requested
		award := MoneyAward{Bucket: bucket, Day: day, DailyLimit: limit, Requested: requested}
		var rewards []AdventureReward
		if bucket == "adventure" {
			rewards = []AdventureReward{{UIN: 1, GameID: id, Final: true, MoneyAward: &award}}
		}
		_, credits, e := s.SaveMoneyMatchProfilesWithPetGrowth(t.Context(), map[uint32]game.PlayerProfile{1: p}, nil, map[uint32]uint32{1: id}, nonce, rewards, nil, nil, nil, map[uint32]MoneyAward{1: award})
		return credits[1], e
	}
	// Preserve already-earned competitive money from the existing table.
	if _, err = s.ReserveDailyMoney(t.Context(), 1, "2026-10-27", 49000, 50000); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`CREATE TRIGGER money_fail BEFORE UPDATE ON local_players BEGIN SELECT RAISE(ABORT,'money rollback'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err = apply(1, 5000, 50000, "competitive", "2026-10-27"); err == nil {
		t.Fatal("expected failed save")
	}
	if n, _ := s.DailyMoneyEarned(t.Context(), 1, "2026-10-27"); n != 49000 {
		t.Fatal("rollback consumed quota")
	}
	var count int
	s.db.QueryRow(`SELECT count(*) FROM match_money_receipts`).Scan(&count)
	if count != 0 {
		t.Fatal("rollback left receipt")
	}
	if _, err = s.db.Exec(`DROP TRIGGER money_fail`); err != nil {
		t.Fatal(err)
	}
	c, err := apply(1, 5000, 50000, "competitive", "2026-10-27")
	if err != nil || c.Awarded != 1000 || c.Capped != 4000 {
		t.Fatalf("partial award %+v %v", c, err)
	}
	if _, err = apply(1, 5000, 50000, "competitive", "2026-10-27"); !errors.Is(err, ErrMatchSettlementAlreadyApplied) {
		t.Fatalf("replay %v", err)
	}
	for i := uint32(2); i < 12; i++ {
		c, err = apply(i, 5000, 50000, "adventure", "2026-10-27")
		if err != nil || c.Awarded != 5000 {
			t.Fatalf("adventure independent %+v %v", c, err)
		}
	}
	c, err = apply(12, 5000, 50000, "adventure", "2026-10-27")
	if err != nil || c.Awarded != 0 || c.Capped != 5000 {
		t.Fatalf("adventure daily cap %+v %v", c, err)
	}
	c, err = apply(13, 800, 50000, "adventure", "2026-10-28")
	if err != nil || c.Awarded != 800 {
		t.Fatalf("new day %+v %v", c, err)
	}
	c, err = apply(14, 500, 0, "competitive", "2026-10-28")
	if err != nil || c.Awarded != 0 {
		t.Fatalf("zero cap is closed %+v %v", c, err)
	}
	p, err = s.Load(t.Context(), 1)
	if err != nil || p.GameInfo.Money != 51800 {
		t.Fatalf("wallet %d %v", p.GameInfo.Money, err)
	}
}
