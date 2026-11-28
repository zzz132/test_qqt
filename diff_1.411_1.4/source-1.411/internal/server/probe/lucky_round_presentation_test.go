package probe

import (
	"fmt"
	"qqtang/internal/game/activities"
	"strings"
	"testing"
)

func TestLuckyRoundViewExposesExclusionsAndRemainingWeights(t *testing.T) {
	f := activityWireServer(t)
	c, err := f.server.playerStore.GetActivityConfig(t.Context(), activities.LuckyStarID)
	if err != nil {
		t.Fatal(err)
	}
	c.Lottery.Prizes[3].UniquePerRound = true
	excluded := c.Lottery.Prizes[3]
	remainingWeight := c.Lottery.TotalWeight() - excluded.Weight
	state := activities.State{LotteryRound: 3, RoundPrizes: []string{c.Lottery.Prizes[3].ID}, Inventory: map[uint16]uint32{}, DailyCounts: map[string]uint32{}}
	// Use the exact player-facing encoder, including packet-size validation.
	rows := activityStateRows(c, state, c.StartsAt.Add(1), f.server.activityItemName)
	text := strings.Join(rows, "\n")
	expected := []string{"lottery-round\t3", fmt.Sprintf("prize-state\t%s\t1\t1\t0\t%d", excluded.ID, remainingWeight)}
	for _, prize := range c.Lottery.Prizes {
		if prize.ID == c.Lottery.RarePrizeID {
			expected = append(expected, fmt.Sprintf("prize-state\t%s\t0\t0\t%d\t%d", prize.ID, prize.Weight, remainingWeight))
		}
	}
	if len(expected) != 3 {
		t.Fatal("missing configured rare prize")
	}
	for _, want := range expected {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q: %s", want, text)
		}
	}
	if _, err = activityPackets(101, strings.Repeat("a", 32), text); err != nil {
		t.Fatal(err)
	}
	rules := ""
	for _, line := range activityRuleLines(c, f.server.activityItemName) {
		rules += line.text
	}
	for _, want := range []string{"唯一奖", "下一轮", "原权重", "不重置本期首次保底"} {
		if !strings.Contains(rules, want) {
			t.Fatal(want, rules)
		}
	}
}
