package game

import (
	"encoding/binary"
	"fmt"
)

// PointsRefreshNotification is NOTIFY_POINTS_REFRESH (schema 0x0427,
// ID_SMC_NOTIFYPOINTSREFRESH command 0x009B). The adjacent 0x009A command is
// client-to-server REQUEST_ADVISE, not a balance notification.
// QQTMsgData.bin defines fifteen DWORDs followed by PATTERN_POINTS. The native
// QQTSection handler copies Point and ExtPoint into its own profile; they are
// absolute balances, so decreases must never be encoded as unsigned rewards.
type PointsRefreshNotification struct {
	UIN, Time       uint32
	GameInfo        GameInfo
	Identity, Honor uint32
	Patterns        []PatternPoint
}

func (notification PointsRefreshNotification) MarshalNetworkBinary() ([]byte, error) {
	if notification.UIN == 0 {
		return nil, fmt.Errorf("NOTIFY_POINTS_REFRESH requires an account")
	}
	info := notification.GameInfo
	values := [...]uint32{notification.UIN, notification.Time, info.WinNum, info.LossNum,
		info.EqualNum, info.OrgID, info.Point, info.PetID, info.Money,
		notification.Identity, info.ExtWinNum, info.ExtLossNum, info.ExtEqualNum,
		AdventureClientPoints(info.ExtPoint), notification.Honor}
	body := make([]byte, 0, 61+len(notification.Patterns)*patternPointNetworkSize)
	for _, value := range values {
		body = binary.BigEndian.AppendUint32(body, value)
	}
	return appendPatternPoints(body, notification.Patterns)
}

func BuildLocalPointsRefreshNotification(template []byte, notification PointsRefreshNotification) ([]byte, error) {
	decoded, err := decodeLocalPacket(template)
	if err != nil {
		return nil, err
	}
	body, err := notification.MarshalNetworkBinary()
	if err != nil {
		return nil, err
	}
	return buildLocalNotificationFromRequestWithRoute(template, decoded,
		PointsRefreshNotifyCommand, body,
		localMessageRoute{Route: localPlayerProfileRoute, SectionID: localPlayerProfileSectionID}, nil)
}
