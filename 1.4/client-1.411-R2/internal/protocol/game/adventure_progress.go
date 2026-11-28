package game

import "fmt"

// AdventureProgressPrefix is carried only by an authenticated server source
// (SourceUIN 0) in a private TCP notification. The legacy GAME_INFO DWORD
// carries a projection; this record supplies the exact account value.
const AdventureProgressPrefix = "QQT_ADVENTURE_PROGRESS|"

func BuildLocalAdventureProgressNotification(template []byte, uin uint32, points int64) ([]byte, error) {
	if uin == 0 || points < MinAdventureExperience || points > MaxAdventureExperience {
		return nil, fmt.Errorf("invalid adventure progress account/value %d/%d", uin, points)
	}
	rank := AdventureRankForPoints(points)
	message := fmt.Sprintf("%s%d|%d|%d|%d|%d|%d", AdventureProgressPrefix,
		uin, points, AdventureClientPoints(points), rank.Level, rank.MinPoints, rank.MaxPoints)
	// The native section-chat receive hook consumes this record before any
	// renderer. The caller sends it only to the requesting TCP connection.
	return BuildLocalRawSectionChatNotification(template, message)
}
