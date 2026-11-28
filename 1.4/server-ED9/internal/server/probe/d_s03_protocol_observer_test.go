package probe

// D's independent extension uses the existing S01 fixture and public wire/audit
// contracts. It never reads or sets memoryWindow*, integrity15* or a private
// health budget/clock field. Normal authentication fixture plumbing is reused.
import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"testing"

	"qqtang/internal/protocol/game"
)

const dS03Window = "QQT_MW1"
const dS03I15 = "QQT_I15"

type dS03WireObserver struct {
	f       matchStartDeliveryFixture
	written *roundDispatchWrittenConn
	seen    int
}

type dS03ReadyNotice struct {
	kind, challenge      string
	uin, gameID, stageID uint32
}

type dS03WireReply struct {
	result  string
	notices [][]string
}

func dS03Observe(t *testing.T, f matchStartDeliveryFixture) *dS03WireObserver {
	t.Helper()
	return &dS03WireObserver{f: f, written: recordMatchStartDelivery(t, f.server, f.owner)}
}

func (o *dS03WireObserver) notices(t *testing.T) [][]string {
	t.Helper()
	packets := matchStartDeliveredPackets(t, o.f.server, o.f.owner, o.written)
	if len(packets) < o.seen {
		t.Fatal("fixture wire buffer moved backwards")
	}
	var result [][]string
	for _, packet := range packets[o.seen:] {
		if packet.Command != game.SectionChatNotifyCommand || len(packet.Payload) < 6 {
			continue
		}
		n := int(binary.BigEndian.Uint16(packet.Payload[4:6]))
		if n > len(packet.Payload)-6 {
			t.Fatal("short system-control packet")
		}
		content := string(packet.Payload[6 : 6+n])
		fields := strings.Split(content, "|")
		if len(fields) < 4 || (fields[0] != dS03Window && fields[0] != dS03I15) {
			continue
		}
		if fields[1] != fmt.Sprint(o.f.owner.UIN) {
			t.Fatal("private control addressed to a different account")
		}
		security := o.f.owner.adventureSecurity.Load()
		if security == nil {
			t.Fatal("wire observer lost the authenticated synthetic grant")
		}
		unsigned := strings.Join(fields[:len(fields)-1], "|")
		key := bytes.Repeat([]byte{0x51}, 32) // The existing synthetic owner's fixture key.
		var want string
		var err error
		if fields[0] == dS03Window {
			want, err = game.MemoryWindowNoticeMAC(key, security.identity, unsigned)
		} else {
			want, err = game.Integrity15NoticeMAC(key, security.identity, unsigned)
		}
		if err != nil || fields[len(fields)-1] != want {
			t.Fatal("control is not authenticated by the synthetic login key/domain", err)
		}
		result = append(result, fields)
	}
	o.seen = len(packets)
	return result
}

func (o *dS03WireObserver) send(t *testing.T, kind, text string) dS03WireReply {
	t.Helper()
	var request []byte
	var outcome tcpDispatchOutcome
	if kind == dS03Window {
		request, outcome = windowDispatch(t, o.f, o.f.owner, text)
	} else if kind == dS03I15 {
		request, outcome = integrity15Dispatch(t, o.f, o.f.owner, text)
	} else {
		t.Fatal("unsupported fixture protocol")
	}
	// This runs the real ordered sender. The observer checks actual signed
	// packets; a nonnil callback alone is not treated as a delivered ACK.
	deliverReadyReentry(t, o.f, o.f.owner, request, outcome)
	return dS03WireReply{result: outcome.result, notices: o.notices(t)}
}

func (o *dS03WireObserver) ready(t *testing.T, kind, producer string) dS03ReadyNotice {
	t.Helper()
	text := windowReadyText(o.f.owner, producer)
	wantResult, wantLength := "qqt_memorywindow_ready", 11
	if kind == dS03I15 {
		text = integrity15ReadyCommand(o.f.owner, producer)
		wantResult, wantLength = "qqt_integrity15_ready", 10
	}
	r := o.send(t, kind, text)
	if r.result != wantResult {
		t.Fatal("READY fixture prerequisite", r.result)
	}
	var found []string
	for _, fields := range r.notices {
		if fields[0] == kind && fields[2] == "READY" {
			if found != nil {
				t.Fatal("multiple READY replies")
			}
			found = fields
		}
	}
	if len(found) != wantLength {
		t.Fatal("actual signed READY missing or has a different protocol shape", found)
	}
	raw, err := hex.DecodeString(found[3])
	if err != nil || len(raw) != 16 || hex.EncodeToString(raw) != found[3] {
		t.Fatal("invalid challenge in actual READY", err)
	}
	parse := func(s string) uint32 {
		n, e := strconv.ParseUint(s, 10, 32)
		if e != nil {
			t.Fatal(e)
		}
		return uint32(n)
	}
	return dS03ReadyNotice{kind: kind, challenge: found[3], uin: parse(found[1]), gameID: parse(found[4]), stageID: parse(found[5])}
}

func dS03WindowReport(ready dS03ReadyNotice, sequence uint32, status, mask, values string) string {
	return fmt.Sprintf("/qqt memorywindow v1 report %s %d %d %d %d %s %s %s", ready.challenge, ready.uin, ready.gameID, ready.stageID, sequence, status, mask, values)
}

func dS03I15Report(ready dS03ReadyNotice, sequence uint32, values []byte) string {
	return fmt.Sprintf("/qqt integrity15 report %s %d %d %d %d 7fff %x", ready.challenge, ready.uin, ready.gameID, ready.stageID, sequence, values)
}

func dS03ACKs(reply dS03WireReply) [][]string {
	var result [][]string
	for _, fields := range reply.notices {
		if fields[2] == "ACK" {
			result = append(result, fields)
		}
	}
	return result
}

func dS03RequireACK(t *testing.T, reply dS03WireReply, ready dS03ReadyNotice, sequence uint32, status string) string {
	t.Helper()
	acks := dS03ACKs(reply)
	if len(acks) != 1 {
		t.Fatalf("expected one actual signed ACK: result=%s acks=%v", reply.result, acks)
	}
	f := acks[0]
	if len(f) != 8 || f[0] != ready.kind || f[1] != fmt.Sprint(ready.uin) || f[3] != ready.challenge || f[4] != fmt.Sprint(sequence) || f[5] != status {
		t.Fatal("ACK differs from the exact accepted request", f)
	}
	if status == "no_change" {
		if f[6] != "" {
			t.Fatal("baseline ACK invented an event ID", f)
		}
	} else {
		raw, err := hex.DecodeString(f[6])
		if err != nil || len(raw) != 32 || hex.EncodeToString(raw) != f[6] {
			t.Fatal("ACK has no canonical durable event ID", f)
		}
	}
	return f[6]
}

func dS03RequireNoACK(t *testing.T, reply dS03WireReply) {
	t.Helper()
	if acks := dS03ACKs(reply); len(acks) != 0 {
		t.Errorf("rejected/noncommitted evidence received actual authenticated ACK: result=%s acks=%v", reply.result, acks)
	}
}

func (o *dS03WireObserver) reconnectSameGrant(t *testing.T, id string) {
	t.Helper()
	old := o.f.owner
	security := old.adventureSecurity.Load()
	if security == nil {
		t.Fatal("same-grant fixture prerequisite")
	}
	identity, replay := security.identity, security.replay
	o.f.server.rememberAuthenticatedSession(old, old.remoteAddress)
	old.transportClosed.Store(true)
	old.liveUIN.Store(0)
	o.f.server.detachAdventureSecurity(old)
	o.f.server.liveMu.Lock()
	delete(o.f.server.liveSessions, old.connection)
	o.f.server.liveMu.Unlock()
	connection, peer := net.Pipe()
	t.Cleanup(func() { connection.Close(); peer.Close() })
	go io.Copy(io.Discard, peer) // Only our own in-memory transport is drained.
	resumed := &connectionSession{}
	host, _, err := net.SplitHostPort(old.remoteAddress)
	if err != nil {
		t.Fatal(err)
	}
	remote := net.JoinHostPort(host, "41999")
	if !o.f.server.registerLiveSession(resumed, connection, id, old.localAddress, remote) {
		t.Fatal("own inert transport registration failed")
	}
	resumed.mu.Lock()
	claimed := o.f.server.claimLiveUINFromLease(resumed, remote, old.UIN)
	resumed.mu.Unlock()
	if !claimed || resumed.adventureSecurity.Load() != security || security.identity != identity || security.replay != replay {
		t.Fatal("fixture did not reuse the trusted login grant/key identity")
	}
	o.f.owner = resumed
	o.written = recordMatchStartDelivery(t, o.f.server, resumed)
	o.seen = 0
	t.Log("same trusted grant, identity and replay retained; new owning socket/connectionID; no new password proof")
}
