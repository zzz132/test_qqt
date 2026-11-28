package activities

// PrizeForDraw keeps the stored pool and historical receipts unchanged. Only
// Lucky Star's current 30-day outfits receive the ten-draw 180-day term.
func PrizeForDraw(activityID string, quantity uint32, prize Prize) Prize {
	if activityID == LuckyStarID && quantity == 10 && prize.DurationDays == 30 {
		prize.DurationDays = 180
	}
	return prize
}

func LotteryForDraw(activityID string, quantity uint32, lottery LotteryRule) LotteryRule {
	lottery.Prizes = append([]Prize(nil), lottery.Prizes...)
	for i := range lottery.Prizes {
		lottery.Prizes[i] = PrizeForDraw(activityID, quantity, lottery.Prizes[i])
	}
	return lottery
}
