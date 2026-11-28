package probe

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"strings"
	"testing"

	"qqtang/internal/protocol/game"
)

func TestMemoryAccountReplacementRevokesKeyAndQueuesOnlyOldOwnerNotice(t *testing.T) {
	f, _ := integrity15MonitorFixture(t)
	wire := recordMatchStartDelivery(t, f.server, f.owner)
	peerWire := recordMatchStartDelivery(t, f.server, f.peer)
	f.peer.notePacket(ownerButtonPacket(t, f.peer, "/qqt integrity15 ready"))
	integrity15Ready(t, f, f.owner)
	old := f.owner.adventureSecurity.Load()
	if err := f.server.grantSecureAccountAuth(f.owner, f.owner.remoteAddress, f.owner.UIN, bytes.Repeat([]byte{0x61}, 32)); err != nil {
		t.Fatal(err)
	}
	if _, err := old.replay.SignIntegrity15Notice(old.identity, "cannot revive"); err == nil {
		t.Fatal("notification delayed or bypassed old-key revocation")
	}
	want := fmt.Sprintf("QQT_I15|%d|REVOKED|account_replaced", f.owner.UIN)
	mac, err := game.Integrity15NoticeMAC(bytes.Repeat([]byte{0x51}, 32), old.identity, want)
	if err != nil { t.Fatal(err) }
	found := false
	for _, packet := range matchStartDeliveredPackets(t, f.server, f.owner, wire) {
		if packet.Command != game.SectionChatNotifyCommand || len(packet.Payload) < 6 { continue }
		n := int(binary.BigEndian.Uint16(packet.Payload[4:6]))
		if n > len(packet.Payload)-6 { t.Fatal("truncated revoke notice") }
		if string(packet.Payload[6:6+n]) == want+"|"+mac { found = true }
	}
	if !found { t.Fatal("old owning socket did not receive the signed best-effort notice") }
	for _, packet := range matchStartDeliveredPackets(t, f.server, f.peer, peerWire) {
		if bytes.Contains(packet.Payload, []byte("|REVOKED|")) { t.Fatal("another account received the revoke notice") }
	}
	_, rejected := integrity15Dispatch(t, f, f.owner, fmt.Sprintf("/qqt integrity15 scope %d %s", f.owner.UIN, strings.Repeat("a", 32)))
	if rejected.result != "qqt_integrity15_rejected" || rejected.postResponse != nil { t.Fatal("old key/scope was revived", rejected.result) }
	integrity15NoBan(t, f)
}

func TestMemoryRevocationNoticeCannotTargetReboundSessionOrClosedKey(t *testing.T) {
	f, _ := integrity15MonitorFixture(t)
	wire := recordMatchStartDelivery(t, f.server, f.owner)
	integrity15Ready(t, f, f.owner)
	old := f.owner.adventureSecurity.Load()
	notice, ok := prepareIntegrity15Revocation(f.owner.UIN, old, "account_replaced")
	if !ok { t.Fatal("live old key could not prepare the notice") }
	// Avoid automatically queueing the valid old-owner notification in this
	// deliberately delayed-notice fixture; test the sender's current predicate.
	f.server.config.EnableIntegrity15Monitor = false
	if err := f.server.grantSecureAccountAuth(f.owner, f.owner.remoteAddress, f.owner.UIN, bytes.Repeat([]byte{0x61}, 32)); err != nil { t.Fatal(err) }
	if !f.server.bindAdventureSecurity(f.owner, f.owner.remoteAddress, f.owner.UIN, nil) { t.Fatal("new key not bound") }
	f.server.enqueueIntegrity15Revocations([]integrity15Revocation{notice})
	for _, packet := range matchStartDeliveredPackets(t, f.server, f.owner, wire) {
		if bytes.Contains(packet.Payload, []byte("|REVOKED|")) { t.Fatal("old notice targeted a rebound key") }
	}
	if _, ok := prepareIntegrity15Revocation(f.owner.UIN, old, "account_replaced"); ok { t.Fatal("closed key signed a new revoke") }
	if _, ok := prepareIntegrity15Revocation(f.owner.UIN, f.owner.adventureSecurity.Load(), "district_logout"); ok { t.Fatal("district navigation was treated as password sign-out") }
}
