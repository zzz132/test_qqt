package game

import (
	"bytes"
	"encoding/binary"
	"strings"
	"testing"
)

func TestSystemNoticeDoesNotLeakStackTail(t *testing.T) {
	template := makeLocalPacketForTest(t, append(buildInnerHeaderForTest(PlayerListCommand), make([]byte, 8)...))
	for _, text := range []string{"放生成功，宠物未满4级，本次不会增加图鉴属性；已有加成不受影响。", "放生成功", strings.Repeat("a", SystemMessageContentMaximum)} {
		packet, err := BuildLocalSystemMessageNotification(template, text)
		if err != nil {
			t.Fatal(err)
		}
		decoded, err := InspectLocalPacket(packet)
		if err != nil {
			t.Fatal(err)
		}
		wire := decoded.Payload[3:]
		buffer := bytes.Repeat([]byte{0x58}, 1024)
		copy(buffer, wire)
		end := bytes.IndexByte(buffer, 0)
		if end < 0 || len(wire) > len(buffer) {
			t.Fatal("native notice read past 1024-byte buffer")
		}
		got, err := decodeLegacyGBKSlot(buffer[:end])
		if err != nil || got != text {
			t.Fatalf("notice tail leaked: %q / %v", got, err)
		}
	}
}

func TestBuildLocalSystemMessageNotificationUsesNativeSystemSchema(t *testing.T) {
	template := makeLocalPacketForTest(t, append(buildInnerHeaderForTest(PlayerListCommand), make([]byte, 8)...))
	packet, err := BuildLocalSystemMessageNotification(template, "【系统公告】维护通知")
	if err != nil {
		t.Fatal(err)
	}
	inspection, err := InspectLocalPacket(packet)
	if err != nil {
		t.Fatal(err)
	}
	if inspection.Command != SystemMessageNotifyCommand || inspection.RouteSequence != 0 || inspection.InnerSequence != 0 {
		t.Fatalf("system notification routing = command 0x%04X, sequences %d/%d", inspection.Command, inspection.RouteSequence, inspection.InnerSequence)
	}
	if len(inspection.Payload) < 4 || inspection.Payload[0] != SystemMessageTypeGlobal {
		t.Fatalf("system notification payload = %x", inspection.Payload)
	}
	length := int(binary.BigEndian.Uint16(inspection.Payload[1:3]))
	if length != len(inspection.Payload)-3 {
		t.Fatalf("system notification length = %d, payload bytes = %d", length, len(inspection.Payload)-3)
	}
	if inspection.Payload[len(inspection.Payload)-1] != 0 {
		t.Fatal("native system message is not NUL terminated")
	}
	decoded, err := decodeLegacyGBKSlot(inspection.Payload[3:])
	if err != nil || decoded != "【系统公告】维护通知" {
		t.Fatalf("system notification content = %q, %v", decoded, err)
	}
}

func TestBuildLocalSystemMessageNotificationRejectsUnsafeContent(t *testing.T) {
	template := makeLocalPacketForTest(t, append(buildInnerHeaderForTest(PlayerListCommand), make([]byte, 8)...))
	if _, err := BuildLocalSystemMessageNotification(template, ""); err == nil {
		t.Fatal("empty system message unexpectedly accepted")
	}
	if _, err := BuildLocalSystemMessageNotification(template, strings.Repeat("a", SystemMessageContentMaximum+1)); err == nil {
		t.Fatal("oversized system message unexpectedly accepted")
	}
}
