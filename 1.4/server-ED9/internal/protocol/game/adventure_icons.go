package game

// AdventureChatIconBase is a display-only marker above every valid competitive
// score and below INT32_MAX (the native renderer uses atoi). Never persist it
// in GameInfo, rankings, rewards, or client profile balances.
const AdventureChatIconBase uint32 = 1_700_000_000

func AdventureChatIcon(points int64) uint32 {
	return AdventureChatIconBase + uint32(AdventureRankForPoints(points).Level)
}
