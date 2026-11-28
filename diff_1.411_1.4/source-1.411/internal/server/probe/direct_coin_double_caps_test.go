package probe

import (
	"qqtang/internal/game/match"
	"testing"
)

func TestCompetitiveDoubledDirectCapDoesNotDoubleOrdinaryRewards(t *testing.T) {
	s, players, _, _, _, _ := retryCompetitiveFixtureWithRule(t, match.CompetitiveRuleConfig{TeamCoinsDirect: true, TeamCoinPool: 12000}, 4)
	for _, c := range []struct {
		boss, forfeit           bool
		personal, total, direct uint32
	}{
		{false, false, 50, 6050, 6000}, {true, false, 50, 3950, 3900}, {true, false, 3000, 2000, 0}, {true, true, 50, 0, 0},
	} {
		total, direct := s.finalCompetitiveMoney(players[0], competitiveSettlementCommit{BossRound: c.boss, ForfeitRewards: c.forfeit}, 0, c.personal)
		if total != c.total || direct != c.direct {
			t.Fatalf("%+v total/direct %d/%d", c, total, direct)
		}
	}
}
