package game

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"math/big"
	"testing"
)

func TestAdventureFortyLevelsRetainOriginalAndExtendCourageIncrements(t *testing.T) {
	original := []int64{0, 573, 1289, 2447, 4481, 7952, 20000, 36100, 60000, 96000,
		154000, 231000, 323401, 431858, 565350, 790000, 1040000, 1430000, 1880000,
		2420000, 3010000, 5322310, 9070163, 15066729, 24661235, 40012444, 64574378,
		103873473, 166752024, 267357707, 428326799}
	ranks := AdventureRanks()
	for level, points := range original {
		if ranks[level].MinPoints != points || AdventureClientPoints(points) != uint32(points) {
			t.Fatalf("original level %d changed: %+v", level, ranks[level])
		}
	}
	increment := new(big.Rat).SetInt64(160969092)
	cumulative := new(big.Rat).SetInt64(428326799)
	for level := 31; level <= 40; level++ {
		increment.Mul(increment, big.NewRat(8, 5))
		cumulative.Add(cumulative, increment)
		numerator := new(big.Int).Add(new(big.Int).Mul(cumulative.Num(), big.NewInt(2)), cumulative.Denom())
		denominator := new(big.Int).Mul(cumulative.Denom(), big.NewInt(2))
		want := new(big.Int).Quo(numerator, denominator).Int64()
		if ranks[level].MinPoints != want {
			t.Fatalf("level %d does not continue the 1.6x increment", level)
		}
		before := ranks[level].MinPoints - 1
		info, change := ApplyAdventureExperience(GameInfo{ExtPoint: before}, 1)
		if info.ExtPoint != before+1 || !change.LeveledUp || change.CurrentLevel != uint16(level) || change.AppliedPoints != 1 {
			t.Fatalf("level %d one-point boundary overflowed: %+v / %+v", level, info, change)
		}
	}
	if ranks[40].MinPoints != 47_195_712_785 || ranks[34].MinPoints <= math.MaxInt32 || ranks[35].MinPoints <= math.MaxUint32 {
		t.Fatal("numeric-limit audit no longer matches the progression table")
	}
	// Only the positive lifetime cap was raised; the level-40 threshold stays
	// the last reviewed row and the debt floor keeps its old magnitude.
	if MaxAdventureExperience != 10_000_000_000_000 || ranks[40].MaxPoints != MaxAdventureExperience ||
		FinalAdventureLevelPoints != 47_195_712_785 || MinAdventureExperience != -47_195_712_785 {
		t.Fatalf("cap/threshold/floor decoupled wrong: max=%d rank40=%+v floor=%d", MaxAdventureExperience, ranks[40], MinAdventureExperience)
	}
	for level := 1; level <= 40; level++ {
		if ranks[level].MinPoints != adventurePointThresholds[level] {
			t.Fatalf("level %d threshold moved", level)
		}
	}
}

func TestAdventureProjectionRetainsLevelAndProgressBelowSignedLimit(t *testing.T) {
	for level := 30; level < 40; level++ {
		rank := AdventureRanks()[level]
		width := rank.MaxPoints - rank.MinPoints + 1
		wireStart := uint32(428_326_799 + (level-30)*100_000_000)
		for _, sample := range []struct {
			points int64
			want   uint32
		}{
			{rank.MinPoints, wireStart},
			{rank.MinPoints + width/2, wireStart + uint32(width/2*100_000_000/width)},
			{rank.MaxPoints, wireStart + 99_999_999},
		} {
			if got := AdventureClientPoints(sample.points); got != sample.want || got > math.MaxInt32 {
				t.Fatalf("level %d points %d projection = %d want %d", level, sample.points, got, sample.want)
			}
		}
	}
	for _, points := range []int64{MaxAdventureExperience, 5_000_000_000_000, math.MaxInt64} {
		if AdventureClientPoints(points) != 1_428_326_799 {
			t.Fatalf("40-level projection wrapped at %d", points)
		}
	}
	// The level-40 boundary itself is unchanged: 47195712784 still projects as
	// the last level-39 step, and the review threshold starts the fixed 40 cap.
	if got, want := AdventureClientPoints(FinalAdventureLevelPoints-1), uint32(1_328_326_799+99_999_999); got != want {
		t.Fatalf("level 39 ceiling projection = %d want %d", got, want)
	}
	if got := AdventureClientPoints(FinalAdventureLevelPoints); got != 1_428_326_799 {
		t.Fatalf("level 40 threshold projection = %d", got)
	}
}

func TestExtendedCourageDoesNotChangeLegacyPacketGeometryOrOtherBalances(t *testing.T) {
	info := GameInfo{Point: MaxPlayerExperience, Money: 850, Degree: 180, ExtPoint: MaxAdventureExperience}
	wire := info.AppendNetworkBinary(nil)
	if len(wire) != GameInfoNetworkBinarySize || binary.BigEndian.Uint32(wire[GameInfoOffsetExtPoint:]) != 1_428_326_799 {
		t.Fatalf("GAME_INFO geometry/projection = %x", wire)
	}
	parsed, err := ParseGameInfoNetwork(wire)
	if err != nil || parsed.Point != info.Point || parsed.Money != 850 || parsed.Degree != 180 || info.ExtPoint != 10_000_000_000_000 {
		t.Fatalf("serialization changed unrelated statistics or authoritative courage: %+v / %v", parsed, err)
	}
	refresh, err := (PointsRefreshNotification{UIN: 1000001, GameInfo: info}).MarshalNetworkBinary()
	if err != nil || binary.BigEndian.Uint32(refresh[52:56]) != 1_428_326_799 {
		t.Fatalf("points refresh is not using the same courage projection: %x / %v", refresh, err)
	}
}

func TestExactCourageNotificationUsesAuthenticatedServerSource(t *testing.T) {
	template := makeLocalPacketForTest(t, buildInnerHeaderForTest(SectionChatCommand))
	packet, err := BuildLocalAdventureProgressNotification(template, 1000002, MaxAdventureExperience)
	if err != nil {
		t.Fatal(err)
	}
	wire, err := InspectLocalPacket(packet)
	if err != nil || wire.Command != SectionChatNotifyCommand || binary.BigEndian.Uint32(wire.Payload[len(wire.Payload)-24:]) != 0 {
		t.Fatalf("private progress has a player source: %+v / %v", wire, err)
	}
	want := fmt.Sprintf("%s1000002|10000000000000|1428326799|40|47195712785|10000000000000", AdventureProgressPrefix)
	if !bytes.Contains(wire.Payload, []byte(want)) {
		t.Fatalf("exact 64-bit balance missing: %x", wire.Payload)
	}
	for _, tc := range []struct {
		uin    uint32
		points int64
	}{{0, 1}, {1, MaxAdventureExperience + 1}, {1, MinAdventureExperience - 1}} {
		if _, err := BuildLocalAdventureProgressNotification(template, tc.uin, tc.points); err == nil {
			t.Fatal("invalid progress accepted")
		}
	}
}
