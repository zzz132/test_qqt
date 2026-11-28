package game

import "testing"

func TestAdventureChatIconsUseEveryRealCourageBoundary(t *testing.T) {
	if AdventureChatIconBase <= MaxPlayerExperience || AdventureChatIconBase+40 > 0x7fffffff {
		t.Fatal("icon token overlaps points or native signed integer")
	}
	for _, rank := range AdventureRanks() {
		if got := AdventureChatIcon(rank.MinPoints); got != AdventureChatIconBase+uint32(rank.Level) {
			t.Fatalf("level %d minimum: %d", rank.Level, got)
		}
		if rank.Level > 0 && AdventureChatIcon(rank.MinPoints-1) != AdventureChatIconBase+uint32(rank.Level)-1 {
			t.Fatalf("level %d boundary", rank.Level)
		}
	}
	if AdventureChatIcon(int64(^uint64(0)>>1)) != AdventureChatIconBase+40 {
		t.Fatal("above cap")
	}
}
