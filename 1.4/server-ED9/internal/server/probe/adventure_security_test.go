package probe

import (
	"bytes"
	"io"
	"net"
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/accountauth"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/launchercompat"
	"qqtang/internal/protocol/capture"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func adventureSecurityTestServer(t *testing.T) *Server {
	t.Helper()
	store := openStaffMuteStore(t)
	captures, err := capture.Open(filepath.Join(t.TempDir(), "capture.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { captures.Close() })
	server := &Server{playerStore: store, capture: captures, logWriter: io.Discard,
		authenticationState: newAuthenticationState(), liveSessions: make(map[net.Conn]*connectionSession)}
	server.adventureSecurity = make(map[accountAuthGrant]*adventureLoginSecurity)
	t.Cleanup(server.closeAdventureSecurity)
	return server
}

func secureTestSocket(t *testing.T, server *Server, remote string) (*connectionSession, net.Conn) {
	t.Helper()
	connection, peer := net.Pipe()
	t.Cleanup(func() { connection.Close(); peer.Close() })
	session := &connectionSession{connection: connection, remoteAddress: remote, Profile: game.DefaultPlayerProfile()}
	server.liveSessions[connection] = session
	return session, peer
}

func secureTestContext(session *connectionSession) game.SecureNextMapContext {
	return game.SecureNextMapContext{SessionID: session.adventureSecurity.Load().identity,
		UIN: session.UIN, ClientTag: 42, RoomID: session.RoomID, GameID: session.CurrentGameID,
		StageGameID: session.CurrentStageGameID, MapID: session.CurrentMapID}
}

func secureTestEvent(t *testing.T, session *connectionSession, key []byte, sequence uint64) game.GameEvent {
	t.Helper()
	event, err := game.SealSecureNextMap(secureTestContext(session), sequence,
		game.GameNextMapRequest{PlayerID: session.Profile.PlayerID, ClientTime: 12345, ContinueID: 3, NextMapID: 901}, key)
	if err != nil {
		t.Fatal(err)
	}
	return event
}

func secureTestInspection(session *connectionSession) game.LocalPacketInspection {
	return game.LocalPacketInspection{Command: game.GameEventRequestCommand, Route: 3, SectionID: session.RoomID, EnvelopeUIN: session.UIN}
}

func TestAdventureSecurityPasswordProofAndRealGameLogin(t *testing.T) {
	server := adventureSecurityTestServer(t)
	const uin uint32 = 1000001
	const password = "secure88"
	profile := game.DefaultPlayerProfile()
	profile.Nickname = "安全登录测试"
	verifier, err := accountauth.NewVerifierWithReader(password, bytes.NewReader(bytes.Repeat([]byte{0x61}, accountauth.SaltSize)))
	if err != nil {
		t.Fatal(err)
	}
	if err := server.playerStore.CreateAccountWithVerifier(t.Context(), uin, profile, verifier); err != nil {
		t.Fatal(err)
	}
	auth, client := secureTestSocket(t, server, "127.0.0.1:40000")
	exchange := func(message accountauth.Message) accountauth.Message {
		t.Helper()
		done := make(chan bool, 1)
		go func() {
			done <- server.handleAccountAuthMessage(auth.connection, auth, "secure-test", "local", auth.remoteAddress, mustAuthFrame(t, message))
		}()
		client.SetReadDeadline(time.Now().Add(3 * time.Second))
		response := readAuthTestMessage(t, client)
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Fatal("authentication did not complete")
		}
		return response
	}
	if accepted, _ := server.launcherCompatibility(2); accepted {
		t.Fatal("configured minimum zero bypassed mandatory security version")
	}
	if accepted, _ := server.launcherCompatibility(4); accepted {
		t.Fatal("old courage reader bypassed paired client requirement")
	}
	challenge := exchange(accountauth.Message{Type: accountauth.MessageHello, UIN: uin, LauncherVersion: launchercompat.CurrentVersion})
	if challenge.Type != accountauth.MessageChallenge {
		t.Fatalf("challenge=%+v", challenge)
	}
	proof, key, err := accountauth.ClientProofWithSessionKey([]byte(password), challenge.Salt, challenge.Iterations, challenge.Nonce, uin)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(key)
	if response := exchange(accountauth.Message{Type: accountauth.MessageProof, UIN: uin, Proof: proof}); !response.Accepted {
		t.Fatalf("proof rejected: %+v", response)
	}
	if len(auth.authNonce) != 0 || auth.authProofUIN.Load() != 0 {
		t.Fatal("proof retained its challenge")
	}
	directory, _ := secureTestSocket(t, server, "127.0.0.1:40001")
	if !server.attachAccountAuthNavigation(directory, directory.remoteAddress, uin) {
		t.Fatal("proof grant did not bind directory navigation")
	}
	owner, _ := secureTestSocket(t, server, "127.0.0.1:40002")
	login := server.handleLoginRequest(owner, "secure-login", owner.remoteAddress, welcomeLoginRequestPacket(t, uin))
	if !login.handled || !login.keepConnection || len(login.response) == 0 || owner.adventureSecurity.Load() != directory.adventureSecurity.Load() {
		t.Fatalf("real game login failed or replaced replay object: %+v", login)
	}
	owner.RoomID, owner.CurrentGameID, owner.CurrentStageGameID, owner.CurrentMapID = 5, 10, 10, 900
	inspection := secureTestInspection(owner)
	event := secureTestEvent(t, owner, key, 1)
	if request, err := server.openAuthenticatedNextMap(owner, inspection, event); err != nil || request.ClientTime != 12345 {
		t.Fatalf("client/server proof-derived key mismatch: request=%+v err=%v", request, err)
	}
	if _, err := server.openAuthenticatedNextMap(owner, inspection, event); err == nil {
		t.Fatal("same login accepted replayed counter")
	}
	owner.CurrentStageGameID, owner.CurrentMapID = 11, 901
	if _, err := server.openAuthenticatedNextMap(owner, inspection, event); err == nil {
		t.Fatal("old-stage payload accepted after transition")
	}
	newStage := secureTestEvent(t, owner, key, 2)
	wrongRoute := inspection
	wrongRoute.SectionID++
	if _, err := server.openAuthenticatedNextMap(owner, wrongRoute, newStage); err == nil {
		t.Fatal("wrong room route accepted")
	}
	forged := newStage
	forged.Body = append([]byte(nil), newStage.Body...)
	forged.Body[len(forged.Body)-1] ^= 1
	if _, err := server.openAuthenticatedNextMap(owner, inspection, forged); err == nil {
		t.Fatal("tampered authenticated body accepted")
	}
	if _, err := server.openAuthenticatedNextMap(owner, inspection, newStage); err != nil {
		t.Fatalf("invalid traffic consumed the legitimate replay counter: %v", err)
	}
	if _, err := server.openAuthenticatedNextMap(owner, inspection, game.GameEvent{Schema: game.RequestGameNextMap}); err == nil {
		t.Fatal("production accepted legacy plaintext downgrade")
	}
}

func TestAdventureSecurityContinuationLeaseAndLoginRotation(t *testing.T) {
	server := adventureSecurityTestServer(t)
	key := bytes.Repeat([]byte{0x51}, 32)
	const uin uint32 = 1000001
	auth := &connectionSession{}
	remote := "203.0.113.7:1234"
	if err := server.grantSecureAccountAuth(auth, remote, uin, key); err != nil {
		t.Fatal(err)
	}
	primary, _ := secureTestSocket(t, server, remote)
	primary.setUIN(uin)
	primary.Profile.PlayerID = 23
	// Keep the original security/replay assertions in a real authoritative
	// room. A cached RoomID alone is not resumable membership.
	world := server.worldState()
	if err := world.EnterLobby(uin, primary.Profile); err != nil {
		t.Fatal(err)
	}
	if _, err := world.CreateRoomWithID(uin, primary.Profile, 5, roomstate.MatchSettings{
		Map: roomstate.FixedMapSelection(900), GameType: roomstate.GameTypeAdventure,
	}, roomstate.Properties{}); err != nil {
		t.Fatal(err)
	}
	state, ok := world.Room(5)
	if !ok {
		t.Fatal("security fixture room was not created")
	}
	if _, err := state.StartMatch(10); err != nil {
		t.Fatal(err)
	}
	primary.setRoomID(5)
	primary.CurrentGameID, primary.CurrentStageGameID, primary.CurrentMapID = 10, 10, 900
	if !server.bindAdventureSecurity(primary, remote, uin, nil) {
		t.Fatal("could not bind verified key")
	}
	security := primary.adventureSecurity.Load()
	if err := server.playerStore.Save(t.Context(), uin, primary.Profile); err != nil {
		t.Fatal(err)
	}
	server.rememberAuthenticatedSession(primary, remote)
	event := secureTestEvent(t, primary, key, 1)
	if _, err := server.openAuthenticatedNextMap(primary, secureTestInspection(primary), event); err != nil {
		t.Fatal(err)
	}
	shop, _ := secureTestSocket(t, server, "203.0.113.7:1235")
	if err := server.bindAuxiliaryShopConnection(shop, uin); err != nil || shop.adventureSecurity.Load() != security {
		t.Fatalf("shop lost login lifetime: %v", err)
	}
	continuation, _ := secureTestSocket(t, server, "203.0.113.7:1236")
	if err := server.bindSessionContinuation(continuation, uin); err != nil || continuation.adventureSecurity.Load() != security {
		t.Fatalf("continuation lost login lifetime: %v", err)
	}
	if !server.promoteSessionContinuation(primary, "test") {
		t.Fatal("continuation did not become the one owner")
	}
	server.detachAdventureSecurity(primary)
	if _, err := server.openAuthenticatedNextMap(continuation, secureTestInspection(continuation), event); err == nil {
		t.Fatal("socket handoff reset replay counter")
	}
	server.rememberAuthenticatedSession(continuation, continuation.remoteAddress)
	server.detachAdventureSecurity(continuation)
	continuation.liveUIN.Store(0)
	resumed, _ := secureTestSocket(t, server, "203.0.113.7:1237")
	if !server.claimLiveUINFromLease(resumed, resumed.remoteAddress, uin) || resumed.adventureSecurity.Load() != security {
		t.Fatal("short reconnect recreated login key")
	}
	if _, err := server.openAuthenticatedNextMap(resumed, secureTestInspection(resumed), event); err == nil {
		t.Fatal("profile lease reset replay counter")
	}
	oldContext := secureTestContext(resumed)
	if err := server.grantSecureAccountAuth(auth, remote, uin, bytes.Repeat([]byte{0x52}, 32)); err != nil {
		t.Fatal(err)
	}
	if _, err := security.replay.Open(oldContext, secureTestEvent(t, resumed, key, 2)); err == nil {
		t.Fatal("new password proof left old key usable")
	}
	server.rememberAuthenticatedSession(resumed, resumed.remoteAddress)
	if len(server.authenticatedSessions) != 0 {
		t.Fatal("replaced socket recreated old profile lease")
	}
}

func TestAdventureSecurityExpiryAndModerationEraseKeys(t *testing.T) {
	for _, action := range []string{"expiry", "account-ban", "ip-ban"} {
		t.Run(action, func(t *testing.T) {
			server := adventureSecurityTestServer(t)
			const uin uint32 = 1000001
			remote := "203.0.113.9:5000"
			key := bytes.Repeat([]byte{0x45}, 32)
			if err := server.grantSecureAccountAuth(&connectionSession{}, remote, uin, key); err != nil {
				t.Fatal(err)
			}
			owner, _ := secureTestSocket(t, server, remote)
			owner.setUIN(uin)
			owner.Profile.PlayerID = 23
			owner.RoomID, owner.CurrentGameID, owner.CurrentStageGameID, owner.CurrentMapID = 5, 10, 10, 900
			if !server.bindAdventureSecurity(owner, remote, uin, nil) {
				t.Fatal("bind failed")
			}
			security := owner.adventureSecurity.Load()
			context, event := secureTestContext(owner), secureTestEvent(t, owner, key, 1)
			switch action {
			case "expiry":
				server.authMu.Lock()
				security.expires = time.Now().Add(-time.Second)
				server.pruneAdventureSecurityLocked(time.Now())
				if len(server.adventureSecurity) == 0 {
					t.Fatal("active socket expired with a profile lease")
				}
				server.authMu.Unlock()
				server.detachAdventureSecurity(owner)
				server.authMu.Lock()
				server.pruneAdventureSecurityLocked(time.Now().Add(time.Minute))
				server.authMu.Unlock()
			case "account-ban":
				server.gmAccountBanned(uin)
			case "ip-ban":
				server.gmIPBanChanged(persistence.IPBan{IP: "203.0.113.9", Permanent: true})
			}
			if len(server.adventureSecurity) != 0 {
				t.Fatal("expired/revoked login retained key registry")
			}
			if _, err := security.replay.Open(context, event); err == nil {
				t.Fatal("expired/revoked replay object remained usable")
			}
		})
	}
}

func TestNewServerAlwaysEnablesAdventureSecurity(t *testing.T) {
	server, err := New(Config{CaptureRoot: t.TempDir(), MaxPacketSize: 64, IdleTimeoutMS: 2000,
		Listeners: []ListenerConfig{{Name: "test", Network: "tcp", Address: "127.0.0.1:0"}}})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	if server.adventureSecurity == nil || server.config.ClientCompatibility.MinimumLauncherVersion < 3 {
		t.Fatal("production constructor allowed a plaintext-only launcher")
	}
}
