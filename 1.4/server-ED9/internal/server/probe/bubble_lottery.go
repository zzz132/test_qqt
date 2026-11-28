package probe

import (
	"time"

	"qqtang/internal/game/activities"
)

func cardLotteryEntryRows(kind string, configs []activities.Config, at time.Time) []string {
	var current *activities.Config
	for i := range configs {
		c := &configs[i]
		if c.Kind == kind && c.Visible(at) &&
			(current == nil || c.StartsAt.After(current.StartsAt)) {
			current = c
		}
	}
	if current == nil {
		return []string{activityRow("result", 0, "暂无开放的奖池", 0, 0)}
	}
	return []string{activityRow("activity", current.ID, current.Revision, current.Title, "")}
}

func bubbleLotteryStateRows(cfg activities.Config, s activities.State, at time.Time) []string {
	bubble := s.BubbleLottery
	if bubble == nil {
		return nil
	}
	cards := s.Inventory[activities.CardLotteryItemID(cfg.Kind)]
	open := cfg.Visible(at) && cfg.ClaimOpen(at) && bubble.TotalWeight > 0
	rows := []string{activityRow("bubble", cards, cfg.Lottery.FirstRarePity, min(bubble.RoundDraws, uint64(cfg.Lottery.FirstRarePity)),
		flag(bubble.HasS), flag(bubble.Guaranteed), flag(open), s.LotteryRound)}
	won := map[string]bool{}
	for _, id := range s.RoundPrizes {
		won[id] = true
	}
	for _, grade := range []string{"S", "A", "B", "C", "D"} {
		for _, p := range cfg.Lottery.Prizes {
			if p.Grade != grade {
				continue
			}
			id := p.Reward.Items[0].ItemID
			excluded := 0
			if bubble.Permanent[id] {
				excluded = 2
			} else if won[p.ID] {
				excluded = 1
			}
			rows = append(rows, activityRow("bubble-prize", id, p.Title, grade, p.DurationDays, flag(p.UniquePerRound),
				bubble.Weights[p.ID], bubble.TotalWeight, excluded))
		}
	}
	return rows
}

func bubbleLotteryReceiptRows(award activities.Result) []string {
	var rows []string
	for i, d := range award.Draws {
		id, _ := activityRewardFirst(d.Reward)
		rows = append(rows, activityRow("bubble-award", i, id, d.Title, d.Grade, d.DurationDays, flag(d.Guaranteed)))
	}
	return rows
}
