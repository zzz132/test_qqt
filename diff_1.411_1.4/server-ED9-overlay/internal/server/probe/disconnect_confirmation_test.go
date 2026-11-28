package probe

import (
	"bytes"
	"encoding/hex"
	"net"
	"qqtang/internal/disconnectconfirm"
	"qqtang/internal/protocol/game"
	"testing"
	"time"
)

func TestDisconnectConfirmationRealTCPQueriesDoNotTakeOverOwner(t *testing.T) {
	s, address, _ := districtTestServer(t)
	client := districtTestLogin(t, address, "", districtTestUIN)
	owner := districtTestSession(t, s, client)
	owner.mu.Lock()
	result := s.handleDisconnectReady(owner, nil, []string{"disconnect", "ready", "01010101010101010101010101010101"})
	owner.mu.Unlock()
	if result.result != "disconnect_armed" {
		t.Fatal(result.result)
	}
	var entry *disconnectState
	for _, v := range s.disconnectStates {
		entry = v
	}
	r := disconnectconfirm.Request{UIN: entry.arm.UIN, Identity: entry.arm.Identity, Generation: entry.arm.Generation, Nonce: [16]byte{8}}
	query := func(want byte) {
		c := districtTestDial(t, address, "")
		defer c.Close()
		b, _ := disconnectconfirm.EncodeRequest(entry.key, r)
		if _, err := c.Write(b); err != nil {
			t.Fatal(err)
		}
		reply, err := districtTestReadFrame(c)
		if err != nil {
			t.Fatal(err)
		}
		state, err := disconnectconfirm.DecodeResponse(entry.key, reply, r)
		if err != nil || state.State != want {
			t.Fatal("state", state.State, err)
		}
	}
	query(disconnectconfirm.Alive)
	if owner.liveUIN.Load() != districtTestUIN || owner.transportClosed.Load() {
		t.Fatal("query took over primary")
	}
	if err := client.(*net.TCPConn).SetLinger(0); err != nil {
		t.Fatal(err)
	}
	client.Close()
	select {
	case <-owner.cleanupDone:
	case <-time.After(3 * time.Second):
		t.Fatal("RST not cleaned")
	}
	r.Nonce[0]++
	query(disconnectconfirm.Closed)
}

func TestDisconnectConfirmationOwnershipGenerationAndRevocation(t *testing.T) {
	s, owner, _, _, _ := disconnectFixture(t)
	challenge := bytes.Repeat([]byte{9}, 16)
	result := s.handleDisconnectReady(owner, nil, []string{"disconnect", "ready", hex.EncodeToString(challenge)})
	if result.result != "disconnect_armed" {
		t.Fatal(result.result)
	}
	var entry *disconnectState
	for _, v := range s.disconnectStates {
		entry = v
	}
	key := append([]byte(nil), entry.key...)
	parsed, e := disconnectconfirm.ParseArm(key, disconnectconfirm.ArmText(key, entry.arm))
	if e != nil || parsed.Challenge != entry.arm.Challenge {
		t.Fatal(e)
	}
	r := disconnectconfirm.Request{UIN: entry.arm.UIN, Identity: entry.arm.Identity, Generation: entry.arm.Generation, Nonce: [16]byte{6}}
	query := func(want byte) {
		b, _ := disconnectconfirm.EncodeRequest(key, r)
		v := s.disconnectQuery(b)
		reply, e := disconnectconfirm.DecodeResponse(key, v, r)
		if e != nil || reply.State != want {
			t.Fatalf("state=%d want=%d err=%v", reply.State, want, e)
		}
	}
	query(disconnectconfirm.Alive)
	if s.handleDisconnectReady(owner, nil, []string{"disconnect", "ready", hex.EncodeToString(challenge)}).result != "disconnect_armed" || len(s.disconnectStates) != 1 {
		t.Fatal("ready not idempotent")
	}
	b, _ := disconnectconfirm.EncodeRequest(key, r)
	b[len(b)-1] ^= 1
	if s.disconnectQuery(b) != nil {
		t.Fatal("bad signature exposed status")
	}
	other := r
	other.UIN++
	b, _ = disconnectconfirm.EncodeRequest(key, other)
	if s.disconnectQuery(b) != nil {
		t.Fatal("queried another account")
	}
	other = r
	other.Generation[0]++
	b, _ = disconnectconfirm.EncodeRequest(key, other)
	if s.disconnectQuery(b) != nil {
		t.Fatal("queried another generation")
	}
	// Losing identity ownership without a confirmed close cannot claim closed.
	owner.liveUIN.Store(0)
	query(disconnectconfirm.Unknown)
	owner.liveUIN.Store(r.UIN)
	owner.closeTransport()
	query(disconnectconfirm.Unknown) // source-only socket has no completed departure
	owner.moderationKicked.Store(true)
	query(disconnectconfirm.Closed)
	entry.arm.Expires = time.Now().Add(-time.Second).Unix()
	b, _ = disconnectconfirm.EncodeRequest(key, r)
	if s.disconnectQuery(b) != nil {
		t.Fatal("expired credential")
	}
}

func TestDisconnectConfirmationRealPromotionKeepsGenerationAlive(t *testing.T) {
	s, owner, _, _, _ := disconnectFixture(t)
	result := s.handleDisconnectReady(owner, nil, []string{"disconnect", "ready", "01010101010101010101010101010101"})
	if result.result != "disconnect_armed" {
		t.Fatal(result.result)
	}
	var entry *disconnectState
	for _, v := range s.disconnectStates {
		entry = v
	}
	r := disconnectconfirm.Request{UIN: entry.arm.UIN, Identity: entry.arm.Identity, Generation: entry.arm.Generation, Nonce: [16]byte{9}}
	next, _ := secureTestSocket(t, s, "192.0.2.10:40009")
	if err := s.bindSessionContinuation(next, owner.UIN); err != nil {
		t.Fatal(err)
	}
	owner.transportClosed.Store(true)
	b, _ := disconnectconfirm.EncodeRequest(entry.key, r)
	reply, err := disconnectconfirm.DecodeResponse(entry.key, s.disconnectQuery(b), r)
	if err != nil || reply.State != disconnectconfirm.Unknown {
		t.Fatal("premature decision before departure", reply, err)
	}
	if !s.promoteSessionContinuation(owner, "old-generation") {
		t.Fatal("promotion failed")
	}
	reply, err = disconnectconfirm.DecodeResponse(entry.key, s.disconnectQuery(b), r)
	if err != nil || reply.State != disconnectconfirm.Alive || entry.session != next {
		t.Fatal("successful continuation declared closed", reply, err)
	}
}

func disconnectFixture(t *testing.T) (*Server, *connectionSession, *connectionSession, []byte, []byte) {
	s := adventureSecurityTestServer(t)
	if err := s.playerStore.CreateAccount(t.Context(), 1000001, game.DefaultPlayerProfile(), "secure88"); err != nil {
		t.Fatal(err)
	}
	owner, _ := secureTestSocket(t, s, "192.0.2.10:40000")
	key := bytes.Repeat([]byte{0x61}, 32)
	if err := s.grantSecureAccountAuth(owner, owner.remoteAddress, 1000001, key); err != nil {
		t.Fatal(err)
	}
	if !s.bindAdventureSecurity(owner, owner.remoteAddress, 1000001, nil) {
		t.Fatal("bind")
	}
	owner.UIN = 1000001
	owner.liveUIN.Store(owner.UIN)
	return s, owner, nil, key, nil
}
func TestDisconnectConfirmationTombstoneBoundary(t *testing.T) {
	c := &connectionSession{}
	v := &disconnectState{session: c, arm: disconnectconfirm.Arm{Expires: 9999}}
	c.disconnectClosedUnix.Store(100)
	if disconnectExpired(v, 699) {
		t.Fatal("expired before 600s")
	}
	if !disconnectExpired(v, 700) {
		t.Fatal("not expired at 600s")
	}
}
