package game

import (
	"encoding/binary"
	"fmt"
)

const (
	// SystemMessageNotifySchema is NOTIFY_SYS_MSG in QQTMsgData.bin.
	SystemMessageNotifySchema uint32 = 0x1F41

	// Type 1 is accepted in every client UI state. Other values are ignored
	// outside one lobby state by QQTSection's native notification handler.
	SystemMessageTypeGlobal byte = 1

	// QQTSection copies the decoded text into a 1024-byte local buffer.
	SystemMessageContentMaximum = 1023
)

// BuildLocalSystemMessageNotification creates the native colored system line
// consumed by NOTIFY_SYS_MSG. It is separate from section chat and bugles.
func BuildLocalSystemMessageNotification(recipientPacket []byte, content string) ([]byte, error) {
	encoded, err := encodeLegacyGBKText(content, SystemMessageContentMaximum)
	if err != nil {
		return nil, fmt.Errorf("system message content: %w", err)
	}
	if len(encoded) == 0 {
		return nil, fmt.Errorf("system message content is empty")
	}
	// The client's 1024-byte stack buffer is copied by length and rendered
	// as a C string. Include NUL so bytes from a prior message cannot leak.
	encoded = append(encoded, 0)

	payload := make([]byte, 3+len(encoded))
	payload[0] = SystemMessageTypeGlobal
	binary.BigEndian.PutUint16(payload[1:3], uint16(len(encoded)))
	copy(payload[3:], encoded)

	template, err := decodeLocalPacket(recipientPacket)
	if err != nil {
		return nil, err
	}
	return buildLocalNotificationFromRequest(recipientPacket, template, SystemMessageNotifyCommand, payload, nil)
}
