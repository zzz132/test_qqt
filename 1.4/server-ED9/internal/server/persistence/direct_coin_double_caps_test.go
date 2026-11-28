package persistence

import (
	"qqtang/internal/protocol/game"
	"testing"
)

func TestDoubledDirectMoneyRetainsDailyWalletAndAttributionLimits(t *testing.T) {
	for _, c := range []struct {
		name, bucket                                      string
		request, direct, balance, daily, want, wantDirect uint32
	}{
		{"adventure_maximum", "adventure", 8000, 8000, 0, 50000, 8000, 8000},
		{"adventure_daily", "adventure", 8000, 8000, 0, 5000, 5000, 5000},
		{"adventure_wallet", "adventure", 8000, 8000, game.MaxGameMoney - 3, 50000, 3, 3},
		{"competitive_wallet_base_first", "competitive", 200, 150, game.MaxGameMoney - 80, 50000, 80, 30},
		{"competitive_wallet_only_base", "competitive", 200, 150, game.MaxGameMoney - 40, 50000, 40, 0},
		{"competitive_daily_base_first", "competitive", 200, 150, 0, 80, 80, 30},
		{"ordinary_unchanged", "competitive", 50, 0, 0, 50000, 50, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := newRankingTestStore(t)
			saveRankingTestProfile(t, s, 1, 0, 0)
			p, err := s.Load(t.Context(), 1)
			if err != nil {
				t.Fatal(err)
			}
			p.GameInfo.Money = c.balance
			if err = s.Save(t.Context(), 1, p); err != nil {
				t.Fatal(err)
			}
			a := MoneyAward{Bucket: c.bucket, Day: "2026-11-24", DailyLimit: c.daily, Requested: c.request, DirectRequested: c.direct}
			if c.bucket == "adventure" {
				if err = ValidateAdventureTeamMoneyAward(&a); err != nil {
					t.Fatal("largest doubled request rejected", err)
				}
			}
			tx, err := s.db.BeginTx(t.Context(), nil)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback()
			updated, credit, err := capMoneyRewardTx(t.Context(), tx, 1, p, a)
			if err != nil || credit.Awarded != c.want || credit.DirectAwarded != c.wantDirect || updated.GameInfo.Money != c.balance+c.want {
				t.Fatal(credit, updated.GameInfo.Money, err)
			}
		})
	}
}
