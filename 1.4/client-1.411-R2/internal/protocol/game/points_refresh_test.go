package game

import (
	"encoding/binary"
	"testing"
)

func TestPointsRefreshCarriesAbsoluteBalancesInNativeSchemaOrder(t *testing.T) {
	n := PointsRefreshNotification{UIN: 1, Time: 2,
		GameInfo: GameInfo{WinNum: 3, LossNum: 4, EqualNum: 5, OrgID: 6,
			Point: 7, PetID: 8, Money: 9, ExtWinNum: 11, ExtLossNum: 12,
			ExtEqualNum: 13, ExtPoint: 14}, Identity: 10, Honor: 15,
		Patterns: []PatternPoint{{GameMode: PatternGameModeMatch, PatternPoint: 17, PatternLevel: 2, LevelValue: 2000}}}
	body, err := n.MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	if len(body) != 72 || body[60] != 1 || body[61] != byte(PatternGameModeMatch) {
		t.Fatalf("native counted payload = %x", body)
	}
	for i := 0; i < 15; i++ {
		if got := binary.BigEndian.Uint32(body[4*i : 4*i+4]); got != uint32(i+1) {
			t.Fatalf("native field %d = %d", i, got)
		}
	}
	// A depleted balance is zero, never a two's-complement deduction.
	n.GameInfo.Point, n.GameInfo.ExtPoint = 0, 0
	body, err = n.MarshalNetworkBinary()
	if err != nil || binary.BigEndian.Uint32(body[24:28]) != 0 || binary.BigEndian.Uint32(body[52:56]) != 0 {
		t.Fatalf("zero balances = %x, %v", body, err)
	}
}

func TestPointsRefreshPushUsesProfileRouteFromAnActiveGameTemplate(t *testing.T) {
	if PointsRefreshNotifyCommand != 0x009B {
		t.Fatal("balance refresh must use native ID_SMC_NOTIFYPOINTSREFRESH, not REQUEST_ADVISE")
	}
	plain := make([]byte, localInnerHeaderSize)
	binary.BigEndian.PutUint16(plain[:2], GameEventRequestCommand)
	binary.BigEndian.PutUint32(plain[2:6], 0x20000)
	binary.BigEndian.PutUint16(plain[6:8], 9)
	binary.BigEndian.PutUint16(plain[8:10], 3)
	binary.BigEndian.PutUint16(plain[12:14], 88)
	template := makeLocalPacketForTest(t, plain)
	packet, err := BuildLocalPointsRefreshNotification(template, PointsRefreshNotification{
		UIN: 1_000_001, GameInfo: GameInfo{Point: 12, ExtPoint: 34}})
	if err != nil {
		t.Fatal(err)
	}
	got, err := InspectLocalPacket(packet)
	if err != nil {
		t.Fatal(err)
	}
	if got.Command != PointsRefreshNotifyCommand || got.Route != 2 || got.SectionID != 1 ||
		got.RouteSequence != 0 || got.InnerSequence != 0 || got.InnerUnknown != 0 || len(got.Payload) != 61 {
		t.Fatalf("profile push = %+v", got)
	}
}

func TestPointsRefreshRejectsInvalidAccountAndPatternCapacity(t *testing.T) {
	if _, err := (PointsRefreshNotification{}).MarshalNetworkBinary(); err == nil {
		t.Fatal("zero account accepted")
	}
	if _, err := (PointsRefreshNotification{UIN: 1, Patterns: make([]PatternPoint, 16)}).MarshalNetworkBinary(); err == nil {
		t.Fatal("too many mode ranks accepted")
	}
}
