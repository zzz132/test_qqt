package probe

// Independent v2 request/wire helpers. No author v2 test helper or monitor
// binding/budget/clock field is read. Only the existing synthetic transport and
// authenticated fixture key/identity are reused.
import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"qqtang/internal/game/memorywindowv2"
	"qqtang/internal/protocol/game"
)

const dS03PublicV2 = "QQT_MW2"

// Builds one signed request; callers keep the returned bytes unchanged for
// exact retransmissions, rather than asking any producer helper to rebuild it.
func dS03PublicWindowRequest(t *testing.T, o *dS03WireObserver, kind, text string) []byte {
	t.Helper()
	actor := o.f.owner
	security := actor.adventureSecurity.Load()
	if security == nil {
		t.Fatal("synthetic authenticated owner is unavailable")
	}
	var tag string
	var err error
	key := bytes.Repeat([]byte{0x51}, 32)
	unsigned := strings.TrimPrefix(text, "/qqt ")
	switch kind {
	case dS03Window:
		tag, err = game.MemoryWindowCommandMAC(key, security.identity, unsigned)
	case dS03PublicV2:
		tag, err = game.MemoryWindowV2CommandMAC(key, security.identity, unsigned)
	default:
		t.Fatal("unsupported owned fixture protocol")
	}
	if err != nil {
		t.Fatal(err)
	}
	content := text + " " + tag
	if len(content) > 500 {
		t.Fatal("fixture request exceeds public chat contract")
	}
	if actor.RoomID != 0 {
		return ownerButtonPacket(t, actor, content)
	}
	body := make([]byte, game.SectionChatRequestSize)
	binary.BigEndian.PutUint32(body, actor.UIN)
	binary.BigEndian.PutUint16(body[8:], game.SectionChatBroadcastPlayerID)
	binary.BigEndian.PutUint16(body[14:], uint16(len(content)))
	copy(body[game.SectionChatHeaderSize:], content)
	return testLocalRoutedPacketWithPayload(t, game.SectionChatCommand, 3, 0xffff, actor.Profile.SectionID, actor.UIN, body)
}

func dS03PublicV2Notices(t *testing.T, o *dS03WireObserver) [][]string {
	t.Helper()
	packets := matchStartDeliveredPackets(t, o.f.server, o.f.owner, o.written)
	if len(packets) < o.seen {
		t.Fatal("owned FIFO buffer moved backwards")
	}
	var notices [][]string
	for _, packet := range packets[o.seen:] {
		if packet.Command != game.SectionChatNotifyCommand || len(packet.Payload) < 6 {
			continue
		}
		n := int(binary.BigEndian.Uint16(packet.Payload[4:6]))
		if n > len(packet.Payload)-6 {
			t.Fatal("short v2 system-control packet")
		}
		fields := strings.Split(string(packet.Payload[6:6+n]), "|")
		if len(fields) < 4 || fields[0] != dS03PublicV2 {
			continue
		}
		if fields[1] != fmt.Sprint(o.f.owner.UIN) {
			t.Fatal("v2 notification addressed to a different fixture account")
		}
		security := o.f.owner.adventureSecurity.Load()
		if security == nil {
			t.Fatal("fixture lost its trusted login before wire verification")
		}
		// Recompute the documented notice domain directly; do not call the
		// sender's SignMemoryWindowV2Notice as this observer's oracle.
		mac := hmac.New(sha256.New, bytes.Repeat([]byte{0x51}, 32))
		mac.Write([]byte("QQTang memorywindow notice v2\x00"))
		mac.Write(security.identity[:])
		mac.Write([]byte(strings.Join(fields[:len(fields)-1], "|")))
		want := hex.EncodeToString(mac.Sum(nil))
		if !hmac.Equal([]byte(fields[len(fields)-1]), []byte(want)) {
			t.Fatal("actual v2 notice has no valid fixture login MAC")
		}
		notices = append(notices, fields)
	}
	o.seen = len(packets)
	return notices
}

func dS03PublicWindowSendBytes(t *testing.T, o *dS03WireObserver, kind string, request []byte) dS03WireReply {
	t.Helper()
	saved := append([]byte(nil), request...)
	outcome := dispatchReadyReentry(t, o.f, o.f.owner, request)
	deliverReadyReentry(t, o.f, o.f.owner, request, outcome)
	if !bytes.Equal(request, saved) {
		t.Fatal("fixture dispatcher changed saved exact request bytes")
	}
	if kind == dS03Window {
		return dS03WireReply{result: outcome.result, notices: o.notices(t)}
	}
	if kind == dS03PublicV2 {
		return dS03WireReply{result: outcome.result, notices: dS03PublicV2Notices(t, o)}
	}
	t.Fatal("unsupported public fixture reply")
	return dS03WireReply{}
}

func dS03PublicV2Ready(t *testing.T, o *dS03WireObserver, producer, qualification string) dS03ReadyNotice {
	t.Helper()
	actor := o.f.owner
	text := fmt.Sprintf("/qqt memorywindow v2 ready %s %s %s %s %d %d %d", memorywindowv2.ManifestSHA256(), memorywindowv2.ProfileSHA256(), qualification, producer, actor.UIN, actor.CurrentGameID, actor.CurrentStageGameID)
	reply := dS03PublicWindowSendBytes(t, o, dS03PublicV2, dS03PublicWindowRequest(t, o, dS03PublicV2, text))
	if reply.result != "qqt_memorywindow_v2_ready" {
		t.Fatal("independent READY prerequisite", reply.result)
	}
	var found []string
	for _, fields := range reply.notices {
		if fields[2] == "READY" {
			if found != nil {
				t.Fatal("multiple actual v2 READY notices")
			}
			found = fields
		}
	}
	if len(found) != 12 || found[6] != memorywindowv2.ManifestSHA256() || found[7] != memorywindowv2.ProfileSHA256() || found[8] != qualification || found[9] != producer || found[10] != fmt.Sprint(actor.RoomID) {
		t.Fatal("actual v2 READY does not match requested public declaration", found)
	}
	challenge, err := hex.DecodeString(found[3])
	if err != nil || len(challenge) != 16 || hex.EncodeToString(challenge) != found[3] {
		t.Fatal("noncanonical challenge in actual signed READY")
	}
	parse := func(s string) uint32 {
		n, err := strconv.ParseUint(s, 10, 32)
		if err != nil || strconv.FormatUint(n, 10) != s {
			t.Fatal("noncanonical scope integer in v2 READY", s, err)
		}
		return uint32(n)
	}
	ready := dS03ReadyNotice{kind: dS03PublicV2, challenge: found[3], uin: parse(found[1]), gameID: parse(found[4]), stageID: parse(found[5])}
	if ready.uin != actor.UIN || ready.gameID != actor.CurrentGameID || ready.stageID != actor.CurrentStageGameID {
		t.Fatal("signed READY belongs to another public scope")
	}
	return ready
}

func dS03PublicV2Report(ready dS03ReadyNotice, sequence uint32, status, mask, values string) string {
	return fmt.Sprintf("/qqt memorywindow v2 report %s %d %d %d %d %s %s %s", ready.challenge, ready.uin, ready.gameID, ready.stageID, sequence, status, mask, values)
}
