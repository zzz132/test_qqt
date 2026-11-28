//go:build qqt_lease_time_integration

package probe

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"testing"
	"time"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

// Opt-in, ordinary Go domain/UDP control. No probe.New/Start, player store,
// installed resources, TCP read loop, native consumer or password exchange.
// Authentication grants use synthetic keys; all identity/topology changes use
// the production login, room and departure methods. net.Pipe peers only drain
// server notifications and never send TCP input during the measured interval.
func TestOrdinaryLeaseWallclockUDPActivity(t *testing.T) {
	for _, name := range []string{"type1_and_type2", "type2_only_expired_lease_live_owner", "departed_expired_lease_fresh_grant_rebuild"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := leaseClockSetup(t)
			initial := f.peek(f.owner.UIN)
			if !initial.found || initial.security != f.owner.adventureSecurity.Load() || initial.attached != 1 || !initial.expires.After(initial.at) {
				t.Fatal("FIXTURE_ERROR: initial live-owner lease/security is incomplete")
			}
			oldOwner, oldSecurity := f.owner, initial.security
			uin, actor, roomID := f.owner.UIN, f.owner.routingPlayerID(), f.owner.RoomID
			if name == "departed_expired_lease_fresh_grant_rebuild" {
				f.server.stopTCP(oldOwner.connection)
				oldOwner.mu.Lock()
				f.server.handleConnectionDeparture(oldOwner, oldOwner.connectionID)
				oldOwner.mu.Unlock()
				f.server.unregisterLiveSession(oldOwner.connection)
				initial = f.peek(uin) // Neutral map read, not authenticatedSession.
				if !initial.found || initial.attached != 0 || oldOwner.adventureSecurity.Load() != nil || f.ownerCount(uin) != 0 {
					t.Fatal("FIXTURE_ERROR: real departure did not leave a detached short lease")
				}
				if _, _, ok := f.server.worldState().PlayerRoom(uin); ok {
					t.Fatal("DEPARTURE_RETAINED_ROOM: real cleanup retained the old member")
				}
			}
			// Initial expiry is immutable test evidence. No fake clock or expiry
			// mutation, and no lease lookup/touch/remember/TCP dispatch below.
			f.measuring = true
			start := time.Now()
			setupType1, setupType2, setupIngress, setupReads := f.type1Count, f.type2Count, f.ingressCount, f.targetReads
			checkpoints := 0
			target := initial.expires.Add(2 * time.Second)
			f.log(t, "interval_begin", start, initial, map[string]any{"initial_expires_utc": initial.expires.UTC(), "target_utc": target.UTC()})
			end := time.NewTimer(time.Until(target))
			tick := time.NewTicker(3 * time.Second)
			defer end.Stop()
			defer tick.Stop()
			if name != "departed_expired_lease_fresh_grant_rebuild" {
				f.type2(t)
			}
		wait:
			for {
				select {
				case tickAt := <-tick.C:
					checkpoints++
					if tickAt.Before(start.Add(time.Duration(checkpoints) * 3 * time.Second)) {
						t.Fatal("FIXTURE_ERROR: checkpoint did not originate at a real three-second ticker boundary")
					}
					if name == "type1_and_type2" {
						f.presence(t, f.owner, f.ownerUDP)
					}
					if name != "departed_expired_lease_fresh_grant_rebuild" {
						before := f.peek(uin)
						f.type2(t)
						after := f.peek(uin)
						if before.found != after.found || !before.expires.Equal(after.expires) {
							t.Fatal("TYPE2_RENEWED_PROFILE_LEASE: UDP-only control was contaminated")
						}
					}
					f.log(t, "interval_checkpoint", start, f.peek(uin), map[string]any{"checkpoint": checkpoints, "ticker_utc": tickAt.UTC()})
				case <-end.C:
					break wait
				case <-t.Context().Done():
					t.Fatal("FIXTURE_ERROR: context canceled before real expiry boundary")
				}
			}
			final := f.peek(uin)
			if final.at.Before(target) || time.Since(start) < target.Sub(start) {
				t.Fatal("WALLCLOCK_BOUNDARY_NOT_REACHED: timer firing alone is insufficient")
			}
			f.measuring = false
			measuredType1, measuredType2 := f.type1Count-setupType1, f.type2Count-setupType2
			measuredIngress, measuredReads := f.ingressCount-setupIngress, f.targetReads-setupReads
			if name != "departed_expired_lease_fresh_grant_rebuild" && (checkpoints < 4 || measuredType2 != checkpoints+1) {
				t.Fatal("FIXTURE_ERROR: fewer than four real activity checkpoints or missing measured Type2 inputs")
			}
			if name == "type1_and_type2" && measuredType1 != checkpoints || name != "type1_and_type2" && measuredType1 != 0 {
				t.Fatal("FIXTURE_ERROR: measured Type1 activity does not match the selected control")
			}
			f.log(t, "real_expiry_plus_2s", start, final, map[string]any{"initial_expires_utc": initial.expires.UTC(), "target_utc": target.UTC()})
			switch name {
			case "type1_and_type2":
				if !final.found || !final.expires.After(initial.expires) || !final.expires.After(final.at) {
					t.Fatal("TYPE1_DID_NOT_KEEP_LEASE: real production Type1 failed to renew")
				}
				f.assertLive(t, oldOwner, oldSecurity, actor, roomID)
				f.type2(t)
			case "type2_only_expired_lease_live_owner":
				if !final.found || !final.expires.Equal(initial.expires) || final.at.Before(final.expires) {
					t.Fatal("TYPE2_ONLY_EXPIRY_CONTROL_INVALID: lease was unexpectedly renewed or replaced")
				}
				f.server.authMu.Lock()
				f.server.pruneAuthenticatedSessionsLocked(time.Now())
				f.server.authMu.Unlock()
				if f.peek(uin).found {
					t.Fatal("EXPIRED_PROFILE_LEASE_NOT_PRUNED")
				}
				f.assertLive(t, oldOwner, oldSecurity, actor, roomID)
				f.type2(t) // Real packet after expiry and prune, not merely a map assertion.
			case "departed_expired_lease_fresh_grant_rebuild":
				if !final.found || !final.expires.Equal(initial.expires) || final.at.Before(final.expires) {
					t.Fatal("DETACHED_EXPIRY_CONTROL_INVALID: no-activity lease did not naturally age")
				}
				denied := f.connection(t, "expired-lease-only")
				denied.mu.Lock()
				resumed := f.server.claimLiveUINFromLease(denied, denied.remoteAddress, uin)
				denied.mu.Unlock()
				if resumed || denied.liveUIN.Load() != 0 || denied.liveRoomID.Load() != 0 || f.ownerCount(uin) != 0 || f.peek(uin).found {
					t.Fatal("EXPIRED_LEASE_AUTHENTICATED: no new authority was supplied")
				}
				if _, _, ok := f.server.worldState().PlayerRoom(uin); ok {
					t.Fatal("EXPIRED_LEASE_RECREATED_RETIRED_ROOM")
				}
				// 15s is not the 5min grant/security or 12h navigation deadline.
				// Both initial pending grants were actually consumed by login;
				// this control never creates a district navigation capability.
				f.server.authMu.Lock()
				grantCount, navigationCount := len(f.server.pendingAuth), len(f.server.navigationAuth)
				f.server.authMu.Unlock()
				if grantCount != 0 || navigationCount != 0 {
					t.Fatal("FIXTURE_ERROR: other authentication capability contaminated lease-only rejection")
				}
				next := f.connection(t, "fresh-authorized-owner")
				f.login(t, next, uin, 0x6a) // New synthetic grant, not a bypass of the expired lease.
				if next.adventureSecurity.Load() == oldSecurity || next.adventureSecurity.Load() == nil || next.RoomID != 0 || next.liveRoomID.Load() != 0 {
					t.Fatal("FRESH_LOGIN_REUSED_STALE_TOPOLOGY_OR_KEY")
				}
				if _, _, ok := f.server.worldState().PlayerRoom(uin); ok {
					t.Fatal("FRESH_LOGIN_MANUFACTURED_ROOM_BEFORE_ENTER_REQUEST")
				}
				section, err := f.server.worldState().Section(next.Profile.SectionID)
				if err != nil {
					t.Fatal("FRESH_LOGIN_MISSING_LOBBY:", err)
				}
				lobbyMatches := 0
				for _, presence := range section.Snapshot(0).Players {
					if presence.UIN == uin && presence.PlayerID == next.routingPlayerID() && presence.RoomID == 0 {
						lobbyMatches++
					}
				}
				if lobbyMatches != 1 {
					t.Fatal("FRESH_LOGIN_MISSING_EXACT_LOBBY_PRESENCE")
				}
				f.enterRoom(t, next, roomID)
				f.owner = next
				f.ownerUDP = f.udp(t) // Own replacement endpoint, registered through real Type1.
				f.presence(t, next, f.ownerUDP)
				f.assertLive(t, next, next.adventureSecurity.Load(), next.routingPlayerID(), roomID)
				f.type2(t)
			}
			f.noExtra(t, f.peerUDP)
			if f.ingressCount != f.type1Count+f.type2Count || f.targetReads != f.type2Count || f.type2Count == 0 {
				t.Fatal("DATAGRAM_ACCOUNTING_INCOMPLETE: no empty control or unaccounted ingress allowed")
			}
			f.log(t, "summary", start, f.peek(uin), map[string]any{"controls_completed": 1, "checkpoints": checkpoints, "setup_type1": setupType1, "setup_type2": setupType2, "setup_ingress": setupIngress, "setup_target_reads": setupReads, "measured_type1": measuredType1, "measured_type2": measuredType2, "measured_ingress": measuredIngress, "measured_target_reads": measuredReads, "post_interval_type1": f.type1Count - setupType1 - measuredType1, "post_interval_type2": f.type2Count - setupType2 - measuredType2, "type1_requests": f.type1Count, "type2_requests": f.type2Count, "ingress_datagrams": f.ingressCount, "type2_target_reads": f.targetReads, "native_or_real_matches": 0, "tcp_read_deadline_tested": false})
		})
	}
}

type leaseClockView struct {
	at, expires, securityExpires time.Time
	found                        bool
	security                     *adventureLoginSecurity
	attached                     int
}

type leaseClockFixture struct {
	server                                                              *Server
	owner, peer                                                         *connectionSession
	relay, ownerUDP, peerUDP                                            *net.UDPConn
	sequence                                                            map[uint32]uint32
	measuring                                                           bool
	connectionSerial, type1Count, type2Count, ingressCount, targetReads int
}

func leaseClockSetup(t *testing.T) *leaseClockFixture {
	t.Helper()
	s := &Server{authenticationState: newAuthenticationState(), liveSessions: make(map[net.Conn]*connectionSession), logWriter: io.Discard}
	s.adventureSecurity = make(map[accountAuthGrant]*adventureLoginSecurity)
	f := &leaseClockFixture{server: s, sequence: make(map[uint32]uint32)}
	t.Cleanup(func() {
		s.roomReadyTimeouts.close()
		s.roomActors.close()
		done := make(chan struct{})
		go func() { s.wg.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Error("FIXTURE_ERROR: own TCP senders did not exit")
		}
		s.closeAdventureSecurity()
	})
	f.owner, f.peer = f.connection(t, "initial-owner"), f.connection(t, "initial-peer")
	f.login(t, f.owner, 1_000_081, 0x51)
	f.login(t, f.peer, 1_000_082, 0x52)
	f.owner.mu.Lock()
	err := s.createSessionRoom(f.owner, 7, byte(roomstate.GameTypeAdventure))
	f.owner.mu.Unlock()
	if err != nil {
		t.Fatal("FIXTURE_ERROR: ordinary create room:", err)
	}
	f.enterRoom(t, f.peer, 7)
	// This explicit initialization remember is before both registration and the
	// immutable timer baseline. No helper calls remember during the interval.
	for _, p := range []*connectionSession{f.owner, f.peer} {
		f.rememberOutsideInterval(t, p)
	}
	f.relay, f.ownerUDP, f.peerUDP = f.udp(t), f.udp(t), f.udp(t)
	f.presence(t, f.owner, f.ownerUDP)
	f.presence(t, f.peer, f.peerUDP)
	return f
}

func (f *leaseClockFixture) connection(t *testing.T, name string) *connectionSession {
	t.Helper()
	left, right := net.Pipe()
	f.connectionSerial++
	p := &connectionSession{}
	if !f.server.registerLiveSession(p, left, name, "127.0.0.1:18000", fmt.Sprintf("127.0.0.1:%d", 41000+f.connectionSerial)) {
		left.Close()
		right.Close()
		t.Fatal("FIXTURE_ERROR: own net.Pipe registration rejected")
	}
	drained := make(chan struct{})
	go func() { defer close(drained); _, _ = io.Copy(io.Discard, right) }()
	t.Cleanup(func() {
		f.server.unregisterLiveSession(left)
		f.server.detachAdventureSecurity(p)
		left.Close()
		right.Close()
		select {
		case <-drained:
		case <-time.After(time.Second):
			t.Error("FIXTURE_ERROR: own net.Pipe drain did not exit")
		}
	})
	return p
}

func (f *leaseClockFixture) login(t *testing.T, p *connectionSession, uin uint32, keyByte byte) {
	t.Helper()
	if f.measuring {
		t.Fatal("FIXTURE_ERROR: login attempted during UDP-only interval")
	}
	if err := f.server.grantSecureAccountAuth(p, p.remoteAddress, uin, bytes.Repeat([]byte{keyByte}, 32)); err != nil {
		t.Fatal("FIXTURE_ERROR: synthetic ordinary grant:", err)
	}
	packet := welcomeLoginRequestPacket(t, uin)
	p.mu.Lock()
	result := f.server.handleLoginRequest(p, p.connectionID, p.remoteAddress, packet)
	p.mu.Unlock()
	if !result.handled || !result.keepConnection || len(result.response) == 0 || welcomeLoginResponse(t, result.response).ResultID != 0 || p.liveUIN.Load() != uin || f.ownerCount(uin) != 1 {
		t.Fatal("LOGIN_BUSINESS_REJECTED: synthetic valid grant did not create exactly one owner")
	}
	if result.postResponse != nil {
		result.postResponse()
	}
	f.rememberOutsideInterval(t, p)
}

func (f *leaseClockFixture) enterRoom(t *testing.T, p *connectionSession, roomID uint16) {
	t.Helper()
	if f.measuring {
		t.Fatal("FIXTURE_ERROR: room entry attempted during UDP-only interval")
	}
	body := make([]byte, 27)
	binary.BigEndian.PutUint32(body[:4], p.UIN)
	binary.BigEndian.PutUint16(body[8:10], roomID)
	body[10] = p.selectedRoleID()
	packet := testLocalRoutedPacketWithPayload(t, game.EnterRoomCommand, 2, 0xffff, p.Profile.SectionID, p.UIN, body)
	if _, err := game.DecodeLocalEnterRoomRequest(packet); err != nil {
		t.Fatal("FIXTURE_ERROR: enter wire:", err)
	}
	p.mu.Lock()
	r := f.server.handleLobbyMessage(ListenerConfig{Response: ResponseConfig{QQTRoomList: true}}, p, p.connectionID, packet)
	p.mu.Unlock()
	if !r.handled || len(r.response) == 0 || p.RoomID != roomID || p.liveRoomID.Load() != uint32(roomID) {
		t.Fatal("ENTER_BUSINESS_REJECTED: decoded entry did not establish current room")
	}
	if r.postResponse != nil {
		r.postResponse()
	}
	f.rememberOutsideInterval(t, p)
	member, _, ok := f.server.worldState().PlayerRoom(p.UIN)
	if !ok || member.PlayerID != p.routingPlayerID() || member.RoomID != roomID {
		t.Fatal("ENTER_BUSINESS_WRONG_ACTOR: no exact authoritative member")
	}
}

// Mirror handleTCPMessage's common remember defer only for setup/rebuild
// business calls made directly above. This does not assign owner/room/actor;
// those must already have been established by the decoded production handler.
// It is prohibited throughout the immutable measured interval.
func (f *leaseClockFixture) rememberOutsideInterval(t *testing.T, p *connectionSession) {
	t.Helper()
	if f.measuring {
		t.Fatal("FIXTURE_ERROR: remember attempted during UDP-only interval")
	}
	p.mu.Lock()
	f.server.rememberAuthenticatedSession(p, p.remoteAddress)
	p.mu.Unlock()
}

func (f *leaseClockFixture) udp(t *testing.T) *net.UDPConn {
	t.Helper()
	c := listenRoomPeerUDPTest(t)
	t.Cleanup(func() { c.Close() })
	return c
}

func (f *leaseClockFixture) dispatch(t *testing.T, from *net.UDPConn, data []byte) {
	t.Helper()
	if n, err := from.WriteToUDP(data, f.relay.LocalAddr().(*net.UDPAddr)); err != nil || n != len(data) {
		t.Fatalf("FIXTURE_ERROR: own UDP input write n=%d err=%v", n, err)
	}
	if err := f.relay.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	buffer := make([]byte, game.LegacyUDPMaxDatagramSize)
	n, source, err := f.relay.ReadFromUDP(buffer)
	if err != nil || !bytes.Equal(buffer[:n], data) || source == nil || source.String() != from.LocalAddr().String() {
		t.Fatalf("FIXTURE_ERROR: own UDP ingress changed or missing n=%d err=%v source=%v", n, err, source)
	}
	f.ingressCount++
	if !f.server.handleLegacyUDPControl(f.relay, "lease-clock-own-udp", "lease-clock", f.relay.LocalAddr().String(), source, buffer[:n]) {
		t.Fatal("UDP_DISPATCH_UNHANDLED: genuine ordinary control framing was not recognized")
	}
}

func (f *leaseClockFixture) presence(t *testing.T, p *connectionSession, socket *net.UDPConn) {
	t.Helper()
	f.sequence[p.UIN]++
	packet := game.LegacyUDPControlPacket{Header: game.LegacyUDPControlHeader{PlayerID: p.routingPlayerID(), UIN: p.UIN, Type: game.LegacyUDPPresenceType, PacketNumber: f.sequence[p.UIN]}, Presence: &game.LegacyUDPEndpoint{IPv4: [4]byte{127, 0, 0, 1}, Port: uint16(socket.LocalAddr().(*net.UDPAddr).Port)}}
	data, err := packet.Encode()
	if err != nil {
		t.Fatal("FIXTURE_ERROR: Type1 encode:", err)
	}
	f.dispatch(t, socket, data)
	expectLegacyUDPPresenceObserved(t, socket, f.relay, packet)
	f.type1Count++
}

func (f *leaseClockFixture) type2(t *testing.T) {
	t.Helper()
	uin := f.owner.UIN
	f.sequence[uin]++
	// Public ordinary codec produces a complete count-zero ACK envelope. This
	// proves live outer routing; it does not claim gameplay-consumer acceptance,
	// movement/damage, or an active native match. No protected consumer runs.
	payload := firstAckHeader(t, byte(f.sequence[uin]))
	if !game.IsQQTPPPExactAck(payload) {
		t.Fatal("FIXTURE_ERROR: Type2 inner control is not an exact ACK")
	}
	packet := game.LegacyUDPControlPacket{Header: game.LegacyUDPControlHeader{PlayerID: f.owner.routingPlayerID(), UIN: uin, Type: game.LegacyUDPMulticastType, PacketNumber: f.sequence[uin]}, Multicast: &game.LegacyUDPMulticastPayload{Targets: []game.LegacyUDPMulticastTarget{{PlayerID: f.peer.routingPlayerID(), UIN: f.peer.UIN}}, Data: payload}}
	data, err := packet.Encode()
	if err != nil {
		t.Fatal("FIXTURE_ERROR: Type2 encode:", err)
	}
	f.dispatch(t, f.ownerUDP, data)
	if err := f.peerUDP.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	buffer := make([]byte, game.LegacyUDPMaxDatagramSize)
	n, source, err := f.peerUDP.ReadFromUDP(buffer)
	if err != nil || source == nil || source.String() != f.relay.LocalAddr().String() || !bytes.Equal(buffer[:n], data) {
		t.Fatalf("TYPE2_RELAY_CHANGED_OR_MISSING: n=%d err=%v source=%v expected_seq=%d", n, err, source, f.sequence[uin])
	}
	f.type2Count++
	f.targetReads++
}

func (f *leaseClockFixture) noExtra(t *testing.T, socket *net.UDPConn) {
	t.Helper()
	if err := socket.SetReadDeadline(time.Now().Add(20 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	var buffer [65536]byte
	if n, _, err := socket.ReadFromUDP(buffer[:]); err == nil || n != 0 {
		t.Fatal("DUPLICATE_OR_EXTRA_TARGET_DATAGRAM: expected an empty own queue")
	} else if e, ok := err.(net.Error); !ok || !e.Timeout() {
		t.Fatal("FIXTURE_ERROR: empty-queue control:", err)
	}
}

func (f *leaseClockFixture) peek(uin uint32) leaseClockView {
	f.server.authMu.Lock()
	defer f.server.authMu.Unlock()
	v := leaseClockView{at: time.Now()}
	lease, ok := f.server.authenticatedSessions[accountAuthGrant{RemoteHost: "127.0.0.1", UIN: uin}]
	v.found, v.expires = ok, lease.Expires
	v.security = f.server.adventureSecurity[accountAuthGrant{RemoteHost: "127.0.0.1", UIN: uin}]
	if v.security != nil {
		v.attached, v.securityExpires = v.security.attached, v.security.expires
	}
	return v
}

func (f *leaseClockFixture) ownerCount(uin uint32) int {
	f.server.liveMu.RLock()
	defer f.server.liveMu.RUnlock()
	n := 0
	for _, p := range f.server.liveSessions {
		if p.liveUIN.Load() == uin {
			n++
		}
	}
	return n
}

func (f *leaseClockFixture) assertLive(t *testing.T, p *connectionSession, security *adventureLoginSecurity, actor, roomID uint16) {
	t.Helper()
	member, _, ok := f.server.worldState().PlayerRoom(p.UIN)
	if f.ownerCount(p.UIN) != 1 || p.transportClosed.Load() || p.moderationKicked.Load() || p.adventureSecurity.Load() != security || p.routingPlayerID() != actor || p.liveRoomID.Load() != uint32(roomID) || !ok || member.PlayerID != actor || member.RoomID != roomID || f.peek(p.UIN).attached != 1 {
		t.Fatal("ACTIVE_OWNER_ROOM_ACTOR_LOST: lease expiry must not retire current attached owner")
	}
	f.server.roomPeerUDPMu.Lock()
	presence, found := f.server.roomPeerUDPPresence[p.UIN]
	f.server.roomPeerUDPMu.Unlock()
	if !found || presence.Session != p || presence.PlayerID != actor || presence.Address == nil || presence.Address.String() != f.ownerUDP.LocalAddr().String() {
		t.Fatal("MODE1_PRESENCE_LOST_OR_REBOUND")
	}
}

func (f *leaseClockFixture) log(t *testing.T, kind string, start time.Time, v leaseClockView, extra map[string]any) {
	t.Helper()
	event := map[string]any{"kind": kind, "case": t.Name(), "sample_utc": v.at.UTC(), "elapsed_ns": time.Since(start).Nanoseconds(), "profile_lease_found": v.found, "profile_expires_utc": v.expires.UTC(), "security_attached": v.attached, "security_expires_utc": v.securityExpires.UTC(), "owner_count": f.ownerCount(f.owner.UIN), "owner_actor": f.owner.routingPlayerID(), "owner_room": f.owner.liveRoomID.Load(), "relay_port": f.relay.LocalAddr().(*net.UDPAddr).Port, "owner_udp_port": f.ownerUDP.LocalAddr().(*net.UDPAddr).Port, "peer_udp_port": f.peerUDP.LocalAddr().(*net.UDPAddr).Port}
	for k, value := range extra {
		event[k] = value
	}
	b, err := json.Marshal(event)
	if err != nil {
		t.Fatal("FIXTURE_ERROR: diagnostic JSON:", err)
	}
	t.Logf("LEASE_WALLCLOCK_EVENT %s", b)
}
