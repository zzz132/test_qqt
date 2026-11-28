package probe

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"strings"
	"testing"

	"qqtang/internal/game/memorywindowv2"
	"qqtang/internal/protocol/game"
)

// These tests use the existing TempDir/net.Pipe fixture. They are source-only
// candidates here; no actual Go test or live server execution is claimed.
func TestS03WindowV2OnlyScopeCapabilityIsSignedWithoutArmingLegacy(t *testing.T) {
	f, _ := windowV2Fixture(t)
	wire := recordMatchStartDelivery(t, f.server, f.owner)
	nonce := strings.Repeat("6d", 16)
	request := memoryScopeSectionPacket(t, f.owner, nonce)
	result := dispatchReadyReentry(t, f, f.owner, request)
	if result.result != "qqt_integrity15_scope" {
		t.Fatal("v2-only configuration did not bootstrap scope", result.result)
	}
	deliverReadyReentry(t, f, f.owner, request, result)
	scope, ok := f.server.currentIntegrity15Scope(f.owner)
	if !ok { t.Fatal("current authoritative scope unavailable") }
	want := fmt.Sprintf("QQT_I15|%d|SCOPE|%s|%d|%d|%d|1500|room|8", scope.UIN, nonce, scope.RoomID, scope.GameID, scope.StageID)
	tag, err := game.Integrity15NoticeMAC(bytes.Repeat([]byte{0x51}, 32), scope.Security.identity, want)
	if err != nil { t.Fatal(err) }
	found := false
	for _, packet := range matchStartDeliveredPackets(t, f.server, f.owner, wire) {
		if packet.Command != game.SectionChatNotifyCommand || len(packet.Payload) < 6 { continue }
		n := int(binary.BigEndian.Uint16(packet.Payload[4:6]))
		if n > len(packet.Payload)-6 { t.Fatal("truncated scope notification") }
		if string(packet.Payload[6:6+n]) == want+"|"+tag { found = true }
	}
	if !found || f.owner.integrity15 != nil || f.owner.memoryWindow != nil || f.owner.memoryWindowV2 != nil {
		t.Fatal("signed capability 8 missing, or scope request armed an observation binding")
	}
	assertMonitorAccountsUntouched(t, f)
}

func windowV2SectionPacket(t *testing.T, actor *connectionSession, text string) []byte {
	t.Helper()
	tag, err := game.MemoryWindowV2CommandMAC(bytes.Repeat([]byte{0x51}, 32), actor.adventureSecurity.Load().identity, strings.TrimPrefix(text, "/qqt "))
	if err != nil { t.Fatal(err) }
	text += " " + tag
	if len(text) > 500 { t.Fatal("test command exceeds transport contract") }
	body := make([]byte, game.SectionChatRequestSize)
	binary.BigEndian.PutUint32(body, actor.UIN)
	binary.BigEndian.PutUint32(body[4:], game.SectionChatPublicUIN)
	binary.BigEndian.PutUint16(body[8:], game.SectionChatBroadcastPlayerID)
	binary.BigEndian.PutUint16(body[14:], uint16(len(text)))
	copy(body[game.SectionChatHeaderSize:], text)
	return testLocalRoutedPacketWithPayload(t, game.SectionChatCommand, 3, 0xffff, actor.Profile.SectionID, actor.UIN, body)
}

func TestS03WindowV2SectionControlWhileInRoomStaysPrivate(t *testing.T) {
	f, _ := windowV2Fixture(t)
	wire := recordMatchStartDelivery(t, f.server, f.owner)
	peerWire := recordMatchStartDelivery(t, f.server, f.peer)
	windowV2PreparePeerDeliveryTemplate(t, f)
	request := windowV2SectionPacket(t, f.owner, windowV2ReadyText(f.owner, strings.Repeat("a", 32), strings.Repeat("c", 64)))
	result := dispatchReadyReentry(t, f, f.owner, request)
	if result.result != "qqt_memorywindow_v2_ready" { t.Fatal("section READY was not privately routed", result.result) }
	deliverReadyReentry(t, f, f.owner, request, result)
	request = windowV2SectionPacket(t, f.owner, windowV2ReportText(f.owner, 1, "ok", "1ffff", "00"+memorywindowv2.BaselineHex[2:]))
	result = dispatchReadyReentry(t, f, f.owner, request)
	if result.result != "qqt_memorywindow_v2_monitor_recorded" { t.Fatal("section REPORT was not privately routed", result.result) }
	deliverReadyReentry(t, f, f.owner, request, result)
	found := false
	for _, packet := range matchStartDeliveredPackets(t, f.server, f.owner, wire) {
		if bytes.Contains(packet.Payload, []byte("|ACK|")) && bytes.Contains(packet.Payload, []byte("QQT_MW2|")) { found = true }
	}
	if !found { t.Fatal("section route produced no owner-only ACK") }
	for _, packet := range matchStartDeliveredPackets(t, f.server, f.peer, peerWire) {
		if bytes.Contains(packet.Payload, []byte("QQT_MW2|")) || bytes.Contains(packet.Payload, []byte("memorywindow v2")) {
			t.Fatal("section control or evidence leaked to a different account")
		}
	}
	assertMonitorAccountsUntouched(t, f)
}

func TestS03WindowV2OnlyAccountReplacementClosesKeyAndNotifiesOldOwner(t *testing.T) {
	f, _ := windowV2Fixture(t)
	wire := recordMatchStartDelivery(t, f.server, f.owner)
	peerWire := recordMatchStartDelivery(t, f.server, f.peer)
	windowV2PreparePeerDeliveryTemplate(t, f)
	windowV2Ready(t, f, strings.Repeat("c", 64))
	old := f.owner.adventureSecurity.Load()
	if err := f.server.grantSecureAccountAuth(f.owner, f.owner.remoteAddress, f.owner.UIN, bytes.Repeat([]byte{0x61}, 32)); err != nil { t.Fatal(err) }
	if _, err := old.replay.SignMemoryWindowV2Notice(old.identity, "closed v2 key"); err == nil { t.Fatal("password replacement did not close v2 MAC key") }
	want := fmt.Sprintf("QQT_I15|%d|REVOKED|account_replaced", f.owner.UIN)
	tag, err := game.Integrity15NoticeMAC(bytes.Repeat([]byte{0x51}, 32), old.identity, want)
	if err != nil { t.Fatal(err) }
	found := false
	for _, packet := range matchStartDeliveredPackets(t, f.server, f.owner, wire) {
		if packet.Command != game.SectionChatNotifyCommand || len(packet.Payload) < 6 { continue }
		n := int(binary.BigEndian.Uint16(packet.Payload[4:6]))
		if n > len(packet.Payload)-6 { t.Fatal("truncated revoke notification") }
		if string(packet.Payload[6:6+n]) == want+"|"+tag { found = true }
	}
	if !found { t.Fatal("v2-only configuration omitted old-owner signed revoke") }
	for _, packet := range matchStartDeliveredPackets(t, f.server, f.peer, peerWire) {
		if bytes.Contains(packet.Payload, []byte("|REVOKED|")) { t.Fatal("revoke leaked to another account") }
	}
	_, rejected := windowV2Dispatch(t, f, f.owner, windowV2ReadyText(f.owner, strings.Repeat("b", 32), strings.Repeat("c", 64)))
	if rejected.result != "qqt_memorywindow_v2_rejected" || rejected.postResponse != nil { t.Fatal("replaced key regained v2 authority", rejected.result) }
	assertMonitorAccountsUntouched(t, f)
}
