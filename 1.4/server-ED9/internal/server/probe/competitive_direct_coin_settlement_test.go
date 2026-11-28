package probe

import (
	"testing"

	"qqtang/internal/game/match"
)

// Compare the same competitive win/loss with and without a shared pool. This
// checks the actual wallet and receipt independently of normal result bonuses.
func TestCompetitiveDirectCoinSettlementCreditsFourWalletsOnce(t *testing.T) {
	const pool = 300
	const players = 4
	var original [players]uint32
	for _, test := range []struct {
		name string
		pool uint32
	}{{"ordinary", 0}, {"with_pool", pool}} {
		t.Run(test.name, func(t *testing.T) {
			s, members, battle, db, delivery, packet := retryCompetitiveFixtureWithRule(t, match.CompetitiveRuleConfig{
				TeamCoinsDirect: true, TeamCoinPool: test.pool,
			}, players)
			var before [players]uint32
			for i, p := range members {
				// DefaultPlayerProfile starts at the client's wallet ceiling.
				p.Profile.GameInfo.Money = 100
				if err := s.playerStore.Save(t.Context(), p.UIN, p.Profile); err != nil {
					t.Fatal(err)
				}
				profile, err := s.playerStore.Load(t.Context(), p.UIN)
				if err != nil {
					t.Fatal(err)
				}
				before[i] = profile.GameInfo.Money
				if got := battle.DirectCoinShare(uint16(i+1), p.UIN); got != test.pool*2/players {
					t.Fatalf("slot %d has share %d, want %d", i+1, got, test.pool*2/players)
				}
			}
			for attempt := 0; attempt < 2; attempt++ {
				handled, ok := s.deliverCompletedRoomGameOver(delivery, packet, "team-coins-test")
				if attempt == 0 && (!handled || !ok) {
					t.Fatalf("original conclusion failed: %t/%t", handled, ok)
				}
				s.competitiveCompletionWG.Wait()
				for i, p := range members {
					var count int
					var awarded, requested uint32
					err := db.QueryRow("SELECT COUNT(*), COALESCE(SUM(requested),0), COALESCE(SUM(awarded),0) FROM match_money_receipts WHERE uin=? AND bucket='competitive'", p.UIN).Scan(&count, &requested, &awarded)
					if err != nil || count != 1 || awarded != requested {
						t.Fatalf("attempt %d slot %d receipts=%d requested=%d awarded=%d err=%v", attempt, i+1, count, requested, awarded, err)
					}
					profile, err := s.playerStore.Load(t.Context(), p.UIN)
					if err != nil || profile.GameInfo.Money != before[i]+awarded {
						t.Fatalf("attempt %d slot %d wallet %d, want %d: %v", attempt, i+1, profile.GameInfo.Money, before[i]+awarded, err)
					}
					if test.pool == 0 && attempt == 0 {
						original[i] = awarded
					}
					if want := original[i] + test.pool*2/players; awarded != want {
						t.Fatalf("attempt %d slot %d awarded %d, want %d", attempt, i+1, awarded, want)
					}
				}
			}
		})
	}
}
