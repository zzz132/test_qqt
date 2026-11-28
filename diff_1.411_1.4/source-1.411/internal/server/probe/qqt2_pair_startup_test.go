package probe

// Overlay-only diagnostics for HEAD 19b27d9. No endpoint table is seeded.
// Login keys are synthetic, but production grant/bind and UDP handlers run.
import (
	"bytes"
	"fmt"
	"net"
	"testing"
	"time"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

type pairStartupChain struct {
	f          *qqt2Mode0PairFixture
	mode1      [2]*net.UDPConn
	keys       [2][]byte
	identities [2][16]byte
	log        bytes.Buffer
}

func pairNewStartupChain(t *testing.T, split bool) *pairStartupChain {
	t.Helper()
	r := &pairStartupChain{f: qqt2NewMode0PairFixture(t, 2, false)}
	s := r.f.server
	s.logWriter = &r.log
	s.adventureSecurity = make(map[accountAuthGrant]*adventureLoginSecurity)
	s.pendingAuth = make(map[accountAuthGrant]time.Time)
	s.navigationAuth = make(map[accountAuthGrant]time.Time)
	s.authenticatedSessions = make(map[accountAuthGrant]authenticatedSessionLease)
	for i, p := range r.f.players {
		ip := "127.0.0.1"
		if split {
			ip = fmt.Sprintf("127.0.0.%d", i+2)
		}
		r.mode1[i] = qqt2Mode0Socket(t, ip)
		r.f.extra = append(r.f.extra, r.mode1[i])
		r.keys[i] = bytes.Repeat([]byte{byte(i + 31)}, 32)
		if err := s.grantSecureAccountAuth(p, p.remoteAddress, p.UIN, r.keys[i]); err != nil {
			t.Fatal(err)
		}
		if !s.bindAdventureSecurity(p, p.remoteAddress, p.UIN, nil) {
			t.Fatal("synthetic login did not bind")
		}
		r.identities[i] = p.adventureSecurity.Load().identity
	}
	if len(s.roomPeerUDPPresence) != 0 || len(s.roomPeerUDPEndpoints) != 0 {
		t.Fatal("startup table was prefilled")
	}
	return r
}

func (r *pairStartupChain) type1(t *testing.T, index int, source *net.UDPConn, wantAck bool) {
	t.Helper()
	p := r.f.players[index]
	request := game.LegacyUDPControlPacket{Header: game.LegacyUDPControlHeader{Type: 1, UIN: p.UIN, PlayerID: p.routingPlayerID(), PacketNumber: 1}, Presence: &game.LegacyUDPEndpoint{Port: 12345}}
	wire, err := request.Encode()
	if err != nil {
		t.Fatal(err)
	}
	r.f.dispatch(t, source, wire)
	got := r.f.collect(t)
	if !wantAck {
		if len(got) != 0 {
			t.Fatalf("unexpected Type1 acknowledgement %v", got)
		}
		return
	}
	if len(got) != 1 || len(got[source]) != 1 {
		t.Fatalf("missing Type1 ack at %s: %v", source.LocalAddr(), got)
	}
	ack, err := game.DecodeLegacyUDPControlPacket(got[source][0])
	if err != nil || ack.Presence == nil {
		t.Fatalf("bad Type1 ack: %v", err)
	}
	observed, _ := observedLegacyUDPEndpoint(source.LocalAddr().(*net.UDPAddr))
	if *ack.Presence != observed {
		t.Fatalf("wrong Type1 observed endpoint: %+v", ack.Presence)
	}
}

func (r *pairStartupChain) qurProbe(t *testing.T, index int, source *net.UDPConn, counter uint64, epoch byte) []byte {
	t.Helper()
	p := r.f.players[index]
	packet := game.UDPRecoveryPacket{Kind: game.UDPRecoveryProbe, Identity: r.identities[index], UIN: p.UIN, PlayerID: p.routingPlayerID(), Counter: counter, Nonce: [16]byte{7: epoch}}
	wire, err := game.SealUDPRecovery(packet, r.keys[index])
	if err != nil {
		t.Fatal(err)
	}
	r.f.dispatch(t, source, wire)
	challenge, err := game.OpenUDPRecovery(recoveryTestRead(t, source), r.keys[index])
	if err != nil || challenge.Kind != game.UDPRecoveryChallenge {
		t.Fatalf("no QUR challenge: %v", err)
	}
	challenge.Kind = game.UDPRecoveryConfirm
	confirm, err := game.SealUDPRecovery(challenge, r.keys[index])
	if err != nil {
		t.Fatal(err)
	}
	return confirm
}

func (r *pairStartupChain) qurConfirm(t *testing.T, index int, source *net.UDPConn, confirm []byte) {
	t.Helper()
	r.f.dispatch(t, source, confirm)
	ack, err := game.OpenUDPRecovery(recoveryTestRead(t, source), r.keys[index])
	if err != nil || ack.Kind != game.UDPRecoveryAck {
		t.Fatalf("no QUR ack: %v", err)
	}
}

func (r *pairStartupChain) qur(t *testing.T, index int, source *net.UDPConn, counter uint64, epoch byte) {
	t.Helper()
	confirm := r.qurProbe(t, index, source, counter, epoch)
	r.qurConfirm(t, index, source, confirm)
}

func (r *pairStartupChain) type2(t *testing.T, from int, source *net.UDPConn, expected *net.UDPConn) {
	t.Helper()
	a, b := r.f.players[from], r.f.players[1-from]
	packet := game.LegacyUDPControlPacket{Header: game.LegacyUDPControlHeader{Type: 2, UIN: a.UIN, PlayerID: a.routingPlayerID(), PacketNumber: 7}, Multicast: &game.LegacyUDPMulticastPayload{Targets: []game.LegacyUDPMulticastTarget{{UIN: b.UIN, PlayerID: b.routingPlayerID()}}, Data: []byte{1, 2, 3, 4}}}
	wire, err := packet.Encode()
	if err != nil {
		t.Fatal(err)
	}
	r.f.dispatch(t, source, wire)
	got := r.f.collect(t)
	if expected == nil {
		if len(got) != 0 {
			t.Fatalf("Type2 unexpectedly forwarded: %v", got)
		}
		return
	}
	if len(got) != 1 || len(got[expected]) != 1 {
		t.Fatalf("Type2 missing at %s: %v", expected.LocalAddr(), got)
	}
	received, err := game.DecodeLegacyUDPControlPacket(got[expected][0])
	if err != nil || received.Multicast == nil || !bytes.Equal(received.Multicast.Data, packet.Multicast.Data) || received.Header.UIN != a.UIN {
		t.Fatalf("Type2 bytes changed: %+v %v", received, err)
	}
}

func TestPairStartupEmptyTablesSameEgress(t *testing.T) {
	r := pairNewStartupChain(t, false)
	for i := 0; i < 2; i++ {
		r.type1(t, i, r.mode1[i], true)
	}
	for i := 0; i < 2; i++ {
		r.type2(t, i, r.mode1[i], r.mode1[1-i])
	}
	t.Log("CONTROL: empty tables + ordinary Type1 on TCP IP establishes both Type2 directions without QUR/QRV")
}

func TestPairStartupEmptyTablesSplitEgressQRVDoesNotSupplyMode1(t *testing.T) {
	r := pairNewStartupChain(t, true)
	for i := 0; i < 2; i++ {
		r.type1(t, i, r.mode1[i], false)
	}
	for i := 0; i < 2; i++ {
		r.f.sockets[[2]int{i, 1 - i}] = qqt2Mode0Socket(t, "127.0.0.4")
	}
	for i := 0; i < 2; i++ {
		rendezvousUDPTestExchange(t, r.f.server, r.f.listener, r.f.sockets[[2]int{i, 1 - i}], r.f.players[i], r.f.players[1-i], r.keys[i], r.identities[i])
	}
	for i := 0; i < 2; i++ {
		r.f.dispatch(t, r.f.sockets[[2]int{i, 1 - i}], r.f.type3(t, i, 1-i))
		r.f.assertEgress(t, map[*net.UDPConn][]byte{r.f.sockets[[2]int{1 - i, i}]: r.f.routedType3(t, i, 1-i)})
	}
	if len(r.f.server.roomPeerUDPPresence) != 0 {
		t.Fatal("QRV unexpectedly established mode1")
	}
	for i := 0; i < 2; i++ {
		r.type2(t, i, r.mode1[i], nil)
	}
	t.Log("DISTINGUISHER: both QRV and Type3 directions work, but split-egress Type1/Type2 fail while mode1 table is empty")
	confirm := r.qurProbe(t, 0, r.mode1[0], 1, 1)
	if len(r.f.server.roomPeerUDPPresence) != 0 {
		t.Fatal("unconfirmed QUR established mode1")
	}
	r.type2(t, 0, r.mode1[0], nil)
	r.qurConfirm(t, 0, r.mode1[0], confirm)
	r.type2(t, 0, r.mode1[0], nil) // Sender proved; target still absent.
	r.type2(t, 1, r.mode1[1], nil)
	t.Log("DISTINGUISHER: QUR challenge alone and one-sided confirmation still do not establish a two-way route")
	r.qur(t, 1, r.mode1[1], 1, 1)
	for i := 0; i < 2; i++ {
		r.type1(t, i, r.mode1[i], true)
		r.type2(t, i, r.mode1[i], r.mode1[1-i])
	}
	t.Log("CONTROL: exact same packets pass both directions after both mode1 confirmations; no table prefill, NAT/IP trust relaxation or pair-copy fallback")
	t.Log(r.log.String())
}

func TestPairStartupRoomRejoinKeepsMode1ButReplacedSocketRequiresQUR(t *testing.T) {
	r := pairNewStartupChain(t, true)
	for i := 0; i < 2; i++ {
		r.qur(t, i, r.mode1[i], 1, 1)
	}
	r.type2(t, 0, r.mode1[0], r.mode1[1])
	p := r.f.players[1]
	if _, err := r.f.server.leaveSessionRoom(p, roomstate.LeaveVoluntary); err != nil {
		t.Fatal(err)
	}
	if _, err := r.f.server.worldState().JoinRoom(p.UIN, p.Profile, 7, p.Profile.GameInfo.RoleID, 2); err != nil {
		t.Fatal(err)
	}
	p.setRoomID(7)
	p.worldUIN = p.UIN
	r.type2(t, 0, r.mode1[0], r.mode1[1])
	t.Log("CONTROL: actual leave/rejoin same room keeps unchanged mode1 route")
	replacement := qqt2Mode0Socket(t, "127.0.0.3")
	r.f.extra = append(r.f.extra, replacement)
	r.type1(t, 1, replacement, false)
	r.type2(t, 1, replacement, nil)
	r.type2(t, 0, r.mode1[0], r.mode1[1])
	t.Log("DISTINGUISHER: changed mode1 port with plain Type1 is rejected; reverse traffic still reaches old socket until current QUR commits")
	time.Sleep(1010 * time.Millisecond)
	r.qur(t, 1, replacement, 2, 2)
	r.type2(t, 1, replacement, r.mode1[0])
	r.type2(t, 0, r.mode1[0], replacement)
	r.type2(t, 1, r.mode1[1], nil)
	t.Log("CONTROL: signed socket epoch commits replacement; both directions recover and old source is rejected")
}

func TestPairStartupFreshPasswordRevokesSplitEgressUntilNewProof(t *testing.T) {
	r := pairNewStartupChain(t, true)
	for i := 0; i < 2; i++ {
		r.qur(t, i, r.mode1[i], 1, 1)
	}
	r.type2(t, 0, r.mode1[0], r.mode1[1])
	p := r.f.players[0]
	newKey := bytes.Repeat([]byte{99}, 32)
	if err := r.f.server.grantSecureAccountAuth(p, p.remoteAddress, p.UIN, newKey); err != nil {
		t.Fatal(err)
	}
	r.type2(t, 0, r.mode1[0], nil)
	if !r.f.server.bindAdventureSecurity(p, p.remoteAddress, p.UIN, nil) {
		t.Fatal("fresh login key did not bind")
	}
	r.type1(t, 0, r.mode1[0], false)
	r.type2(t, 0, r.mode1[0], nil)
	r.keys[0], r.identities[0] = newKey, p.adventureSecurity.Load().identity
	r.qur(t, 0, r.mode1[0], 1, 1)
	r.type2(t, 0, r.mode1[0], r.mode1[1])
	r.type2(t, 1, r.mode1[1], r.mode1[0])
	t.Log("CONTROL: actual fresh password grant revokes old split-egress proof; same source/role resumes only with fresh identity QUR")
}
