package probe

// Ordinary QQTPPP rendezvous only: real loopback UDP ingress and egress, with
// independently allocated sockets for every directed human peer pair. These
// tests do not start a game process or exercise protected native/gameplay code.

import (
	"bytes"
	"fmt"
	"io"
	"net"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

type qqt2Mode0PairFixture struct {
	server   *Server
	listener *net.UDPConn
	players  []*connectionSession
	sockets  map[[2]int]*net.UDPConn
	extra    []*net.UDPConn
}

func qqt2NewMode0PairFixture(t *testing.T, count int, shared bool) *qqt2Mode0PairFixture {
	t.Helper()
	s, actor, peer := newRoomPeerUDPTestServer(t)
	f := &qqt2Mode0PairFixture{server: s, listener: qqt2Mode0Socket(t, "127.0.0.1"),
		players: []*connectionSession{actor, peer}, sockets: make(map[[2]int]*net.UDPConn)}
	for i := 2; i < count; i++ {
		conn, client := net.Pipe()
		t.Cleanup(func() { conn.Close(); client.Close() })
		go io.Copy(io.Discard, client)
		profile := game.DefaultPlayerProfile()
		profile.PlayerID = uint16(i + 1)
		p := &connectionSession{UIN: uint32(1_000_001 + i), Profile: profile, connection: conn, remoteAddress: "127.0.0.1:41000"}
		if err := s.worldState().EnterLobby(p.UIN, profile); err != nil {
			t.Fatal(err)
		}
		if _, err := s.worldState().JoinRoom(p.UIN, profile, 7, profile.GameInfo.RoleID, 1); err != nil {
			t.Fatal(err)
		}
		p.setUIN(p.UIN)
		p.setRoomID(7)
		p.worldUIN = p.UIN
		s.liveSessions[conn] = p
		f.players = append(f.players, p)
	}
	for i := range f.players {
		var same *net.UDPConn
		for j := range f.players {
			if i == j {
				continue
			}
			if same == nil || !shared {
				same = qqt2Mode0Socket(t, "127.0.0.1")
			}
			f.sockets[[2]int{i, j}] = same
		}
	}
	return f
}

func qqt2Mode0Socket(t *testing.T, ip string) *net.UDPConn {
	t.Helper()
	socket, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.ParseIP(ip)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { socket.Close() })
	return socket
}

func (f *qqt2Mode0PairFixture) dispatch(t *testing.T, source *net.UDPConn, data []byte) {
	t.Helper()
	if _, err := source.WriteToUDP(data, f.listener.LocalAddr().(*net.UDPAddr)); err != nil {
		t.Fatal(err)
	}
	if err := f.listener.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	buffer := make([]byte, 65535)
	n, remote, err := f.listener.ReadFromUDP(buffer)
	if err != nil || !bytes.Equal(data, buffer[:n]) || remote.String() != source.LocalAddr().String() {
		t.Fatalf("real UDP ingress got=%x source=%v error=%v, want=%x source=%s", buffer[:n], remote, err, data, source.LocalAddr())
	}
	if !f.server.handleLegacyUDPControl(f.listener, "pair-test", "pair-actual-udp", f.listener.LocalAddr().String(), remote, buffer[:n]) {
		t.Fatal("ordinary mode-0 datagram was not dispatched")
	}
}

func (f *qqt2Mode0PairFixture) collect(t *testing.T) map[*net.UDPConn][][]byte {
	t.Helper()
	got := make(map[*net.UDPConn][][]byte)
	seen := make(map[*net.UDPConn]bool)
	sockets := append([]*net.UDPConn(nil), f.extra...)
	for _, socket := range f.sockets {
		sockets = append(sockets, socket)
	}
	for _, socket := range sockets {
		if seen[socket] {
			continue
		}
		seen[socket] = true
		for {
			if err := socket.SetReadDeadline(time.Now().Add(8 * time.Millisecond)); err != nil {
				t.Fatal(err)
			}
			buffer := make([]byte, 65535)
			n, from, err := socket.ReadFromUDP(buffer)
			if err != nil {
				if ne, ok := err.(net.Error); !ok || !ne.Timeout() {
					t.Fatal(err)
				}
				break
			}
			if from.String() != f.listener.LocalAddr().String() {
				t.Fatalf("unexpected egress source=%s", from)
			}
			got[socket] = append(got[socket], append([]byte(nil), buffer[:n]...))
		}
	}
	return got
}

func (f *qqt2Mode0PairFixture) assertEgress(t *testing.T, expected map[*net.UDPConn][]byte) {
	t.Helper()
	got := f.collect(t)
	for socket, packets := range got {
		want, allowed := expected[socket]
		if !allowed || len(packets) != 1 || !bytes.Equal(packets[0], want) {
			t.Errorf("wrong pair socket=%s packets=%x want=%x allowed=%v", socket.LocalAddr(), packets, want, allowed)
		}
	}
	for socket, want := range expected {
		if packets := got[socket]; len(packets) != 1 {
			t.Errorf("missing pair socket=%s got=%x want=%x", socket.LocalAddr(), packets, want)
		}
	}
	if t.Failed() {
		for pair, socket := range f.sockets {
			t.Logf("pair=%d->%d UIN=%d->%d actual_socket=%s", pair[0], pair[1], f.players[pair[0]].UIN, f.players[pair[1]].UIN, socket.LocalAddr())
		}
	}
}

func (f *qqt2Mode0PairFixture) type3(t *testing.T, from, to int) []byte {
	t.Helper()
	return encodeRoomPeerUDPTest(t, f.players[from], f.players[to], 12345)
}

func (f *qqt2Mode0PairFixture) routedType3(t *testing.T, from, to int) []byte {
	t.Helper()
	packet, err := game.DecodeLegacyUDPControlPacket(f.type3(t, from, to))
	if err != nil {
		t.Fatal(err)
	}
	packet.RoomPeer.Endpoint, err = observedLegacyUDPEndpoint(f.sockets[[2]int{from, to}].LocalAddr().(*net.UDPAddr))
	if err != nil {
		t.Fatal(err)
	}
	wire, err := packet.Encode()
	if err != nil {
		t.Fatal(err)
	}
	return wire
}

func (f *qqt2Mode0PairFixture) seed(t *testing.T) {
	t.Helper()
	for i := range f.players {
		for j := range f.players {
			if i != j {
				f.dispatch(t, f.sockets[[2]int{i, j}], f.type3(t, i, j))
			}
		}
	}
	// Drain candidate traffic; subsequent independent expectations verify the
	// destination and exact candidate bytes after every registration exists.
	f.collect(t)
}

func qqt2Mode0Compact(t *testing.T, sender *connectionSession, flags byte) []byte {
	t.Helper()
	wire, err := (game.LegacyUDPPeerHandshake{Flags: flags, UIN: sender.UIN,
		Endpoint: game.LegacyUDPEndpoint{IPv4: [4]byte{192, 0, 2, 99}, Port: 12345}}).Encode()
	if err != nil {
		t.Fatal(err)
	}
	return wire
}

func TestQQT2Mode0PairIndependentSocketsType3ActualUDP(t *testing.T) {
	f := qqt2NewMode0PairFixture(t, 3, false)
	f.seed(t)
	for i := range f.players {
		for j := range f.players {
			if i == j {
				continue
			}
			t.Run(fmt.Sprintf("%d_to_%d", i, j), func(t *testing.T) {
				f.dispatch(t, f.sockets[[2]int{i, j}], f.type3(t, i, j))
				f.assertEgress(t, map[*net.UDPConn][]byte{f.sockets[[2]int{j, i}]: f.routedType3(t, i, j)})
			})
		}
	}
}

func TestQQT2Mode0PairIndependentSocketsCompactActualUDP(t *testing.T) {
	for _, flags := range []byte{game.LegacyUDPPeerHandshakeRequest, game.LegacyUDPPeerHandshakeResponse} {
		t.Run(fmt.Sprintf("flags_%02x", flags), func(t *testing.T) {
			f := qqt2NewMode0PairFixture(t, 3, false)
			f.seed(t)
			for i := range f.players {
				for j := range f.players {
					if i == j {
						continue
					}
					wire := qqt2Mode0Compact(t, f.players[i], flags)
					f.dispatch(t, f.sockets[[2]int{i, j}], wire)
					f.assertEgress(t, map[*net.UDPConn][]byte{f.sockets[[2]int{j, i}]: wire})
				}
			}
		})
	}
}

func TestQQT2Mode0PairSharedSocketAndTwoPlayerCompatibility(t *testing.T) {
	for _, count := range []int{2, 3} {
		t.Run(fmt.Sprintf("%dp", count), func(t *testing.T) {
			f := qqt2NewMode0PairFixture(t, count, true)
			f.seed(t)
			for i := range f.players {
				wire := qqt2Mode0Compact(t, f.players[i], game.LegacyUDPPeerHandshakeRequest)
				expected := make(map[*net.UDPConn][]byte)
				var source *net.UDPConn
				for j := range f.players {
					if i != j {
						source = f.sockets[[2]int{i, j}]
						expected[f.sockets[[2]int{j, i}]] = wire
					}
				}
				f.dispatch(t, source, wire)
				f.assertEgress(t, expected)
			}
		})
	}
}

func TestQQT2Mode0PairPortChangeIsLocalToOnePeer(t *testing.T) {
	f := qqt2NewMode0PairFixture(t, 3, false)
	f.seed(t)
	old := f.sockets[[2]int{0, 1}]
	f.extra = append(f.extra, old)
	f.sockets[[2]int{0, 1}] = qqt2Mode0Socket(t, "127.0.0.1")
	f.dispatch(t, f.sockets[[2]int{0, 1}], f.type3(t, 0, 1))
	f.assertEgress(t, map[*net.UDPConn][]byte{f.sockets[[2]int{1, 0}]: f.routedType3(t, 0, 1)})

	wire := qqt2Mode0Compact(t, f.players[0], game.LegacyUDPPeerHandshakeRequest)
	f.dispatch(t, old, wire)
	f.assertEgress(t, nil)
	for _, target := range []int{1, 2} {
		f.dispatch(t, f.sockets[[2]int{0, target}], wire)
		f.assertEgress(t, map[*net.UDPConn][]byte{f.sockets[[2]int{target, 0}]: wire})
	}
	reply := qqt2Mode0Compact(t, f.players[1], game.LegacyUDPPeerHandshakeResponse)
	f.dispatch(t, f.sockets[[2]int{1, 0}], reply)
	f.assertEgress(t, map[*net.UDPConn][]byte{f.sockets[[2]int{0, 1}]: reply})
}

func TestQQT2Mode0PairOnlyRegisteredSharedSocketTargets(t *testing.T) {
	f := qqt2NewMode0PairFixture(t, 3, true)
	for _, pair := range [][2]int{{1, 0}, {2, 0}, {0, 1}} {
		f.dispatch(t, f.sockets[pair], f.type3(t, pair[0], pair[1]))
	}
	f.collect(t)
	wire := qqt2Mode0Compact(t, f.players[0], game.LegacyUDPPeerHandshakeRequest)
	f.dispatch(t, f.sockets[[2]int{0, 1}], wire)
	f.assertEgress(t, map[*net.UDPConn][]byte{f.sockets[[2]int{1, 0}]: wire})
}

func TestQQT2Mode0PairExpiryAndIdentityCleanup(t *testing.T) {
	for _, scenario := range []string{"source expired", "reverse expired", "clear source", "clear target"} {
		t.Run(scenario, func(t *testing.T) {
			f := qqt2NewMode0PairFixture(t, 3, false)
			f.seed(t)
			switch scenario {
			case "source expired", "reverse expired":
				from, to := 0, 1
				if scenario == "reverse expired" {
					from, to = to, from
				}
				key := roomPeerUDPKey{RoomID: 7, UIN: f.players[from].UIN, TargetUIN: f.players[to].UIN}
				f.server.roomPeerUDPMu.Lock()
				endpoint := f.server.roomPeerUDPEndpoints[key]
				endpoint.LastUpdated = time.Now().Add(-roomPeerUDPMode0EndpointLifetime - time.Second)
				f.server.roomPeerUDPEndpoints[key] = endpoint
				f.server.roomPeerUDPMu.Unlock()
			case "clear source":
				f.server.clearRoomPeerUDPIdentity(f.players[0].UIN)
			case "clear target":
				f.server.clearRoomPeerUDPIdentity(f.players[1].UIN)
			}
			wire := qqt2Mode0Compact(t, f.players[0], game.LegacyUDPPeerHandshakeRequest)
			f.dispatch(t, f.sockets[[2]int{0, 1}], wire)
			f.assertEgress(t, nil)
			// Clearing one identity removes both directions, leaving unrelated
			// pairs alive. Expiry removes only the aged directed registration.
			from, to := 0, 2
			if scenario == "clear source" {
				from, to = 1, 2
			}
			wire = qqt2Mode0Compact(t, f.players[from], game.LegacyUDPPeerHandshakeResponse)
			f.dispatch(t, f.sockets[[2]int{from, to}], wire)
			f.assertEgress(t, map[*net.UDPConn][]byte{f.sockets[[2]int{to, from}]: wire})
			if scenario == "clear source" || scenario == "clear target" {
				cleared := f.players[0].UIN
				if scenario == "clear target" {
					cleared = f.players[1].UIN
				}
				for key := range f.server.roomPeerUDPEndpoints {
					if key.UIN == cleared || key.TargetUIN == cleared {
						t.Fatalf("identity clear retained directed pair %+v", key)
					}
				}
			}
		})
	}
}

func TestQQT2Mode0PairStaleOwnersMembershipAndRoleRejected(t *testing.T) {
	for _, scenario := range []string{"source owner", "target owner", "source player", "target player", "source closed", "target closed", "source kicked", "target kicked", "left room", "missing member", "cross room", "source rejoined same room", "target rejoined same room"} {
		t.Run(scenario, func(t *testing.T) {
			f := qqt2NewMode0PairFixture(t, 3, false)
			f.seed(t)
			wire := qqt2Mode0Compact(t, f.players[0], game.LegacyUDPPeerHandshakeRequest)
			switch scenario {
			case "source owner", "target owner":
				i := 0
				if scenario == "target owner" {
					i = 1
				}
				previous := f.players[i]
				current := &connectionSession{UIN: previous.UIN, Profile: previous.Profile, connection: previous.connection, remoteAddress: previous.remoteAddress}
				current.setUIN(current.UIN)
				current.setRoomID(7)
				current.worldUIN = current.UIN
				f.server.liveMu.Lock()
				f.server.liveSessions[current.connection] = current
				f.server.liveMu.Unlock()
				f.players[i] = current
			case "source player":
				f.players[0].livePlayerID.Store(42)
			case "target player":
				f.players[1].livePlayerID.Store(42)
			case "source closed":
				f.players[0].transportClosed.Store(true)
			case "target closed":
				f.players[1].transportClosed.Store(true)
			case "source kicked":
				f.players[0].moderationKicked.Store(true)
			case "target kicked":
				f.players[1].moderationKicked.Store(true)
			case "missing member":
				if _, err := f.server.worldState().LeaveRoom(f.players[1].UIN, roomstate.LeaveVoluntary); err != nil {
					t.Fatal(err)
				}
			case "left room":
				if _, err := f.server.leaveSessionRoom(f.players[1], roomstate.LeaveVoluntary); err != nil {
					t.Fatal(err)
				}
			case "cross room":
				f.players[1].setRoomID(8)
			case "source rejoined same room", "target rejoined same room":
				i := 0
				if scenario == "target rejoined same room" {
					i = 1
				}
				p := f.players[i]
				if _, err := f.server.leaveSessionRoom(p, roomstate.LeaveVoluntary); err != nil {
					t.Fatal(err)
				}
				if _, err := f.server.worldState().JoinRoom(p.UIN, p.Profile, 7, p.Profile.GameInfo.RoleID, 1); err != nil {
					t.Fatal(err)
				}
				p.setRoomID(7)
				p.worldUIN = p.UIN
			}
			f.dispatch(t, f.sockets[[2]int{0, 1}], wire)
			f.assertEgress(t, nil)
			// A new Type-3 cannot route into the reverse endpoint owned by a
			// previous login, a departed member or a reused player number.
			f.dispatch(t, f.sockets[[2]int{0, 1}], f.type3(t, 0, 1))
			f.assertEgress(t, nil)
		})
	}
}

func TestQQT2Mode0PairKeepsVirtualLegacyKeySeparate(t *testing.T) {
	f := qqt2NewMode0PairFixture(t, 3, false)
	virtualSocket := qqt2Mode0Socket(t, "127.0.0.1")
	key := roomPeerUDPKey{RoomID: 7, UIN: f.players[0].UIN}
	legacy := roomPeerUDPEndpoint{PlayerID: f.players[0].routingPlayerID(), Address: virtualSocket.LocalAddr().(*net.UDPAddr), Connection: f.listener, LastUpdated: time.Now()}
	f.server.roomPeerUDPEndpoints[key] = legacy
	f.seed(t)
	if got := f.server.roomPeerUDPEndpoints[key]; got.Address != legacy.Address || got.LastUpdated != legacy.LastUpdated {
		t.Fatalf("ordinary human registration overwrote virtual legacy endpoint: %+v", got)
	}
	wire := qqt2Mode0Compact(t, f.players[0], game.LegacyUDPPeerHandshakeRequest)
	for _, j := range []int{1, 2} {
		f.dispatch(t, f.sockets[[2]int{0, j}], wire)
		f.assertEgress(t, map[*net.UDPConn][]byte{f.sockets[[2]int{j, 0}]: wire})
	}
}

func TestQQT2Mode0PairUnprovedIPPortAndIdentityRejected(t *testing.T) {
	for _, scenario := range []string{"third IP", "unregistered port", "other UIN", "other player"} {
		t.Run(scenario, func(t *testing.T) {
			f := qqt2NewMode0PairFixture(t, 3, false)
			f.seed(t)
			source := f.sockets[[2]int{0, 1}]
			wire := qqt2Mode0Compact(t, f.players[0], game.LegacyUDPPeerHandshakeRequest)
			switch scenario {
			case "third IP":
				source = qqt2Mode0Socket(t, "127.0.0.3")
				f.extra = append(f.extra, source)
				f.dispatch(t, source, f.type3(t, 0, 1))
				f.assertEgress(t, nil)
			case "unregistered port":
				source = qqt2Mode0Socket(t, "127.0.0.1")
				f.extra = append(f.extra, source)
			case "other UIN":
				wire = qqt2Mode0Compact(t, f.players[2], game.LegacyUDPPeerHandshakeRequest)
			case "other player":
				packet, err := game.DecodeLegacyUDPControlPacket(f.type3(t, 0, 1))
				if err != nil {
					t.Fatal(err)
				}
				packet.Header.PlayerID = f.players[2].routingPlayerID()
				bad, err := packet.Encode()
				if err != nil {
					t.Fatal(err)
				}
				f.dispatch(t, source, bad)
				f.assertEgress(t, nil)
				return
			}
			f.dispatch(t, source, wire)
			f.assertEgress(t, nil)
		})
	}
}

func TestQQT2Mode0PairQueuedType3RevalidatesSignedEndpoint(t *testing.T) {
	f := qqt2NewMode0PairFixture(t, 2, false)
	actor, peer := f.players[0], f.players[1]
	actor.remoteAddress = "192.0.2.10:41001"
	key, identity := recoveryTestSecurity(t, actor)
	recoveryTestSecurity(t, peer)
	oldSource := f.sockets[[2]int{0, 1}]
	rendezvousUDPTestExchange(t, f.server, f.listener, oldSource, actor, peer, key, identity)
	// Establish the reverse ordinary endpoint, then drain its Type-3 candidate.
	f.dispatch(t, f.sockets[[2]int{1, 0}], f.type3(t, 1, 0))
	f.collect(t)

	mutex := f.server.roomPeerUDPSenderMutex(actor.UIN)
	mutex.Lock()
	locked := true
	defer func() {
		if locked {
			mutex.Unlock()
		}
	}()
	done := make(chan struct{})
	go func() {
		defer close(done)
		f.dispatch(t, oldSource, f.type3(t, 0, 1))
	}()
	// Observe the real handler waiting after its initial validation, rather
	// than using a sleep to guess whether it has copied the old signed proof.
	deadline := time.Now().Add(3 * time.Second)
	for {
		select {
		case <-done:
			t.Fatal("Type-3 committed while signed migration's sender lock was held")
		default:
		}
		stack := make([]byte, 64<<10)
		n := runtime.Stack(stack, true)
		for n == len(stack) {
			stack = make([]byte, len(stack)*2)
			n = runtime.Stack(stack, true)
		}
		blocked := false
		for _, goroutine := range strings.Split(string(stack[:n]), "\n\n") {
			if strings.Contains(goroutine, "handleLegacyUDPRoomPeer") &&
				strings.Contains(goroutine, "[sync.Mutex.Lock]:") &&
				!strings.Contains(goroutine, "roomPeerUDPSenderMutex(") {
				blocked = true
			}
		}
		if blocked {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("Type-3 did not wait for authenticated migration serialization")
		}
		runtime.Gosched()
	}
	// Model the atomic endpoint commit of a newer authenticated migration
	// while the sender lock is held. QRV1 crypto/return-path acceptance is
	// exercised by its independent real-socket tests; this fixes the ordering.
	newSource := qqt2Mode0Socket(t, "127.0.0.1")
	endpointKey := roomPeerUDPKey{RoomID: 7, UIN: actor.UIN, TargetUIN: peer.UIN}
	f.server.roomPeerUDPMu.Lock()
	newProof := f.server.roomPeerUDPEndpoints[endpointKey]
	newProof.Address = cloneUDPAddr(newSource.LocalAddr().(*net.UDPAddr))
	newProof.LastUpdated = time.Now()
	f.server.roomPeerUDPEndpoints[endpointKey] = newProof
	f.server.roomPeerUDPMu.Unlock()
	mutex.Unlock()
	locked = false
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("queued Type-3 did not complete")
	}
	f.assertEgress(t, nil)
	f.server.roomPeerUDPMu.Lock()
	got := f.server.roomPeerUDPEndpoints[endpointKey]
	f.server.roomPeerUDPMu.Unlock()
	if !roomPeerUDPEndpointAddressMatches(got, newSource.LocalAddr().(*net.UDPAddr)) || !got.LastUpdated.Equal(newProof.LastUpdated) {
		t.Fatalf("queued old Type-3 reinstated its prior signed endpoint: %+v", got)
	}
}

func TestQQT2Mode0PairSignedBindingCannotDowngrade(t *testing.T) {
	for _, scenario := range []string{"TCP IP", "mode1 IP", "expired TCP IP", "expired pruned TCP IP", "expired exact source"} {
		t.Run(scenario, func(t *testing.T) {
			f := qqt2NewMode0PairFixture(t, 2, false)
			actor, peer := f.players[0], f.players[1]
			legacy := f.sockets[[2]int{0, 1}]
			proved := qqt2Mode0Socket(t, "127.0.0.3")
			f.sockets[[2]int{0, 1}] = proved
			f.extra = append(f.extra, legacy)
			key, identity := recoveryTestSecurity(t, actor)
			recoveryTestSecurity(t, peer)
			mode1 := qqt2Mode0Socket(t, "127.0.0.2")
			recoveryTestExchange(t, f.server, f.listener, mode1, actor, key, identity, 1)
			rendezvousUDPTestExchange(t, f.server, f.listener, proved, actor, peer, key, identity)
			f.dispatch(t, f.sockets[[2]int{1, 0}], f.type3(t, 1, 0))
			f.collect(t)
			endpointKey := roomPeerUDPKey{RoomID: 7, UIN: actor.UIN, TargetUIN: peer.UIN}
			if strings.HasPrefix(scenario, "expired") {
				f.server.roomPeerUDPMu.Lock()
				endpoint := f.server.roomPeerUDPEndpoints[endpointKey]
				endpoint.LastUpdated = time.Now().Add(-roomPeerUDPMode0EndpointLifetime - time.Second)
				f.server.roomPeerUDPEndpoints[endpointKey] = endpoint
				if scenario == "expired pruned TCP IP" {
					f.server.pruneRoomPeerUDPEndpointsLocked(time.Now())
				}
				f.server.roomPeerUDPMu.Unlock()
			}
			before, found := f.server.roomPeerUDPEndpoints[endpointKey]
			if !found {
				t.Fatal("expiry removed signed binding and reopened legacy downgrade")
			}
			source := legacy
			if scenario == "mode1 IP" {
				source = mode1
			} else if scenario == "expired exact source" {
				source = proved
			}
			f.dispatch(t, source, f.type3(t, 0, 1))
			f.assertEgress(t, nil)
			if after := f.server.roomPeerUDPEndpoints[endpointKey]; !reflect.DeepEqual(before, after) {
				t.Fatalf("plain Type3 downgraded signed pair: before=%s security=%p after=%s security=%p", before.Address, before.RecoverySecurity, after.Address, after.RecoverySecurity)
			}
		})
	}
}

func TestQQT2Mode0PairSignedGenerationChangeAllowsFreshLegacy(t *testing.T) {
	for _, scenario := range []string{"sender rejoin", "target rejoin", "sender login", "target login", "unsigned legacy"} {
		t.Run(scenario, func(t *testing.T) {
			f := qqt2NewMode0PairFixture(t, 2, false)
			actor, peer := f.players[0], f.players[1]
			key, identity := recoveryTestSecurity(t, actor)
			recoveryTestSecurity(t, peer)
			if scenario != "unsigned legacy" {
				proved := qqt2Mode0Socket(t, "127.0.0.3")
				rendezvousUDPTestExchange(t, f.server, f.listener, proved, actor, peer, key, identity)
			}
			switch scenario {
			case "sender rejoin", "target rejoin":
				changed := actor
				if scenario == "target rejoin" {
					changed = peer
				}
				if _, err := f.server.leaveSessionRoom(changed, roomstate.LeaveVoluntary); err != nil {
					t.Fatal(err)
				}
				if _, err := f.server.worldState().JoinRoom(changed.UIN, changed.Profile, 7, changed.Profile.GameInfo.RoleID, 1); err != nil {
					t.Fatal(err)
				}
				changed.setRoomID(7)
				changed.worldUIN = changed.UIN
			case "sender login":
				recoveryTestSecurity(t, actor)
			case "target login":
				recoveryTestSecurity(t, peer)
			}
			f.dispatch(t, f.sockets[[2]int{1, 0}], f.type3(t, 1, 0))
			f.collect(t)
			f.dispatch(t, f.sockets[[2]int{0, 1}], f.type3(t, 0, 1))
			f.assertEgress(t, map[*net.UDPConn][]byte{f.sockets[[2]int{1, 0}]: f.routedType3(t, 0, 1)})
			endpointKey := roomPeerUDPKey{RoomID: 7, UIN: actor.UIN, TargetUIN: peer.UIN}
			endpoint := f.server.roomPeerUDPEndpoints[endpointKey]
			if endpoint.RecoverySecurity != nil || !roomPeerUDPEndpointAddressMatches(endpoint, f.sockets[[2]int{0, 1}].LocalAddr().(*net.UDPAddr)) {
				t.Fatal("fresh legacy generation inherited old signed endpoint")
			}
		})
	}
}

func TestQQT2Mode0PairSignedCompactRequiresExactListener(t *testing.T) {
	for _, flags := range []byte{game.LegacyUDPPeerHandshakeRequest, game.LegacyUDPPeerHandshakeResponse} {
		t.Run(fmt.Sprintf("flags_%02x", flags), func(t *testing.T) {
			f := qqt2NewMode0PairFixture(t, 2, false)
			actor, peer := f.players[0], f.players[1]
			key, identity := recoveryTestSecurity(t, actor)
			recoveryTestSecurity(t, peer)
			// The signed endpoint deliberately shares the TCP IP. An existing
			// compatibility rule must not override its explicit listener binding.
			rendezvousUDPTestExchange(t, f.server, f.listener, f.sockets[[2]int{0, 1}], actor, peer, key, identity)
			f.dispatch(t, f.sockets[[2]int{1, 0}], f.type3(t, 1, 0))
			f.collect(t)
			wire := qqt2Mode0Compact(t, actor, flags)
			other := *f
			other.listener = qqt2Mode0Socket(t, "127.0.0.1")
			other.dispatch(t, f.sockets[[2]int{0, 1}], wire)
			f.assertEgress(t, nil)
			f.dispatch(t, f.sockets[[2]int{0, 1}], wire)
			f.assertEgress(t, map[*net.UDPConn][]byte{f.sockets[[2]int{1, 0}]: wire})
		})
	}
}

func TestQQT2Mode0PairMixedSignedAndLegacyBidirectional(t *testing.T) {
	for _, signedCount := range []int{1, 2, 3} {
		t.Run(fmt.Sprintf("%d_signed_of_3", signedCount), func(t *testing.T) {
			f := qqt2NewMode0PairFixture(t, 3, false)
			keys := make([][]byte, 3)
			identities := make([][16]byte, 3)
			for i, player := range f.players {
				keys[i], identities[i] = recoveryTestSecurity(t, player)
			}
			f.seed(t)
			for i := 0; i < signedCount; i++ {
				for j := range f.players {
					if i != j {
						rendezvousUDPTestExchange(t, f.server, f.listener, f.sockets[[2]int{i, j}], f.players[i], f.players[j], keys[i], identities[i])
					}
				}
			}
			for i := range f.players {
				for j := range f.players {
					if i == j {
						continue
					}
					f.dispatch(t, f.sockets[[2]int{i, j}], f.type3(t, i, j))
					f.assertEgress(t, map[*net.UDPConn][]byte{f.sockets[[2]int{j, i}]: f.routedType3(t, i, j)})
					wire := qqt2Mode0Compact(t, f.players[i], game.LegacyUDPPeerHandshakeRequest)
					f.dispatch(t, f.sockets[[2]int{i, j}], wire)
					f.assertEgress(t, map[*net.UDPConn][]byte{f.sockets[[2]int{j, i}]: wire})
				}
			}
			// Revoking either login underlying the signed 0->1 proof invalidates
			// that route in both directions, including an unsigned reverse sender.
			f.players[1].adventureSecurity.Load().replay.Close()
			for _, pair := range [][2]int{{0, 1}, {1, 0}} {
				wire := qqt2Mode0Compact(t, f.players[pair[0]], game.LegacyUDPPeerHandshakeResponse)
				f.dispatch(t, f.sockets[pair], wire)
				f.assertEgress(t, nil)
			}
		})
	}
}
