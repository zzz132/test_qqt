package game

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"testing"
)

func TestSignedCourageAwardsRepayDebtWithoutChangingCompetitive(t *testing.T) {
	info := GameInfo{Point: 100000, Degree: CompetitiveRankForPoints(100000).Degree, Money: 999, ExtPoint: -1000}
	for _, step := range []struct {
		earned uint32
		want   int64
		level  byte
	}{{573, -427, 0}, {427, 0, 0}, {573, 573, 1}} {
		next, change := ApplyAdventureExperience(info, step.earned)
		if next.ExtPoint != step.want || change.PreviousPoints != info.ExtPoint || change.CurrentPoints != step.want ||
			change.AppliedPoints != step.earned || byte(change.CurrentLevel) != step.level || change.Capped ||
			next.Point != info.Point || next.Degree != info.Degree || next.Money != info.Money {
			t.Fatalf("award %d: %+v, %+v", step.earned, next, change)
		}
		info = next
	}
}

func TestSignedCourageBoundsLegacyWireAndMinimumCombat(t *testing.T) {
	for _, points := range []int64{MinAdventureExperience, -1, 0} {
		info := GameInfo{Point: 100000, Degree: 1, Money: 99, ExtPoint: points}
		if err := info.ValidateLocalClientBounds(); err != nil {
			t.Fatal(err)
		}
		encoded := info.AppendNetworkBinary(nil)
		if len(encoded) != GameInfoNetworkBinarySize ||
			binary.BigEndian.Uint32(encoded[GameInfoOffsetExtPoint:]) != 0 ||
			binary.BigEndian.Uint32(encoded[GameInfoOffsetPoint:]) != info.Point {
			t.Fatalf("wire at %d: %x", points, encoded)
		}
		level := byte(40)
		if AdventureRankForPoints(points).Level != 0 || AdventureCombatClientPoints(points, &level) != 0 || AdventureChatIcon(points) != AdventureChatIconBase {
			t.Fatalf("debt unlocked combat or rank: %d", points)
		}
		encodedJSON, err := json.Marshal(info)
		var decoded GameInfo
		if err != nil || json.Unmarshal(encodedJSON, &decoded) != nil || decoded.ExtPoint != points {
			t.Fatalf("signed JSON round trip at %d", points)
		}
	}
	for _, points := range []int64{MinAdventureExperience - 1, MaxAdventureExperience + 1} {
		if (GameInfo{ExtPoint: points}).ValidateLocalClientBounds() == nil {
			t.Fatalf("accepted out of range balance %d", points)
		}
	}
	info, change := ApplyAdventureExperience(GameInfo{ExtPoint: MaxAdventureExperience - 1}, 100)
	if info.ExtPoint != MaxAdventureExperience || change.AppliedPoints != 1 || !change.Capped {
		t.Fatal("positive cap changed")
	}
}

func TestSignedCourageExactPrivateNoticeKeepsSignedValue(t *testing.T) {
	// Template matches the existing authenticated local packet fixture.
	template := makeLocalPacketForTest(t, buildInnerHeaderForTest(SectionChatCommand))
	packet, err := BuildLocalAdventureProgressNotification(template, 1000001, -12345)
	if err != nil {
		t.Fatal(err)
	}
	view, err := InspectLocalPacket(packet)
	if err != nil || view.Command != SectionChatNotifyCommand || !bytes.Contains(view.Payload, []byte("QQT_ADVENTURE_PROGRESS|1000001|-12345|0|0|0|572")) {
		t.Fatalf("signed exact notice: %+v, %v", view, err)
	}
	if binary.BigEndian.Uint32(view.Payload[len(view.Payload)-24:]) != 0 {
		t.Fatal("exact notice is not server source")
	}
}
