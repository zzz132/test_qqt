package probe

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"qqtang/internal/accountauth"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/launchercompat"
	"qqtang/internal/protocol/game"
)

const districtTestUIN uint32 = 1000001
const districtTestPassword = "district88"

func districtTestServer(t *testing.T) (*Server, string, string) {
	t.Helper()
	return districtTestServerWithTimeouts(t, 60000, 0)
}

func districtTestServerWithTimeouts(t *testing.T, idleMS, frameMS int) (*Server, string, string) {
	t.Helper()
	root := t.TempDir()
	server, err := New(Config{
		CaptureRoot: root, DatabasePath: filepath.Join(root, "players.sqlite"), LogFile: filepath.Join(root, "server.jsonl"),
		MaxPacketSize: 65536, IdleTimeoutMS: idleMS, TCPFrameTimeoutMS: frameMS,
		Listeners: []ListenerConfig{
			{Name: "game", Network: "tcp", Address: "127.0.0.1:0", Response: ResponseConfig{QQTLoginSuccess: true}},
			{Name: "shop", Network: "tcp", Address: "127.0.0.1:0", Response: ResponseConfig{QQTLoginSuccess: true}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Exercise the native auxiliary transport without requiring the installed
	// commodity archive; no catalog/deal requests are made by these fixtures.
	server.config.Listeners[1].Response.QQTShopType2Session = true
	t.Cleanup(func() {
		if err := server.Close(); err != nil {
			t.Error(err)
		}
	})
	verifier, err := accountauth.NewVerifierWithReader(districtTestPassword, bytes.NewReader(bytes.Repeat([]byte{0x37}, accountauth.SaltSize)))
	if err != nil {
		t.Fatal(err)
	}
	for _, uin := range []uint32{districtTestUIN, districtTestUIN + 1} {
		profile := game.DefaultPlayerProfile()
		profile.Nickname = fmt.Sprintf("玩家%d", uin)
		profile.GameInfo.Money = 12345
		if err := server.playerStore.CreateAccountWithVerifier(t.Context(), uin, profile, verifier); err != nil {
			t.Fatal(err)
		}
	}
	if err := server.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	addresses := server.Addresses()
	return server, addresses[0].Address, addresses[1].Address
}

func districtTestDial(t *testing.T, address, host string) net.Conn {
	t.Helper()
	dialer := net.Dialer{Timeout: 2 * time.Second}
	if host != "" {
		dialer.LocalAddr = &net.TCPAddr{IP: net.ParseIP(host)}
	}
	connection, err := dialer.Dial("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { connection.Close() })
	connection.SetDeadline(time.Now().Add(10 * time.Second))
	return connection
}

func districtTestProof(t *testing.T, address, host string, uin uint32, password string) bool {
	t.Helper()
	connection := districtTestDial(t, address, host)
	defer connection.Close()
	connection.Write(mustAuthFrame(t, accountauth.Message{Type: accountauth.MessageHello, UIN: uin, LauncherVersion: launchercompat.CurrentVersion}))
	challenge := readAuthTestMessage(t, connection)
	if challenge.Type != accountauth.MessageChallenge {
		t.Fatalf("no password challenge: %+v", challenge)
	}
	proof, key, err := accountauth.ClientProofWithSessionKey([]byte(password), challenge.Salt, challenge.Iterations, challenge.Nonce, uin)
	if err != nil {
		t.Fatal(err)
	}
	clear(key)
	connection.Write(mustAuthFrame(t, accountauth.Message{Type: accountauth.MessageProof, UIN: uin, Proof: proof}))
	return readAuthTestMessage(t, connection).Accepted
}

func districtTestReadFrame(connection net.Conn) ([]byte, error) {
	var header [4]byte
	if _, err := io.ReadFull(connection, header[:]); err != nil {
		return nil, err
	}
	size := binary.BigEndian.Uint32(header[:])
	if size < 4 || size > 65536 {
		return nil, fmt.Errorf("invalid response length %d", size)
	}
	frame := make([]byte, size)
	copy(frame, header[:])
	_, err := io.ReadFull(connection, frame[4:])
	return frame, err
}

func districtTestLogin(t *testing.T, address, host string, uin uint32) net.Conn {
	t.Helper()
	if !districtTestProof(t, address, host, uin, districtTestPassword) {
		t.Fatal("password proof rejected")
	}
	connection := districtTestDial(t, address, host)
	if _, err := connection.Write(welcomeLoginRequestPacket(t, uin)); err != nil {
		t.Fatal(err)
	}
	packet, err := districtTestReadFrame(connection)
	if err != nil {
		t.Fatal(err)
	}
	response := welcomeLoginResponse(t, packet)
	if response.ResultID != 0 {
		t.Fatalf("login failed: %+v", response)
	}
	return connection
}

func districtTestSession(t *testing.T, server *Server, client net.Conn) *connectionSession {
	t.Helper()
	timeout := time.NewTimer(2 * time.Second)
	defer timeout.Stop()
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for {
		server.liveMu.RLock()
		var found *connectionSession
		for _, session := range server.liveSessions {
			if session.remoteAddress == client.LocalAddr().String() && session.localAddress == client.RemoteAddr().String() {
				found = session
				break
			}
		}
		server.liveMu.RUnlock()
		if found != nil {
			return found
		}
		select {
		case <-tick.C:
		case <-timeout.C:
			t.Fatal("TCP session not registered")
			return nil
		case <-t.Context().Done():
			t.Fatal("test cancelled before TCP registration")
			return nil
		}
	}
}

func districtTestClosed(t *testing.T, connection net.Conn) {
	t.Helper()
	connection.SetReadDeadline(time.Now().Add(2 * time.Second))
	var buffer [4096]byte
	for {
		_, err := connection.Read(buffer[:])
		if err != nil {
			if timeout, ok := err.(net.Error); ok && timeout.Timeout() {
				t.Fatal("previous client remained connected")
			}
			return
		}
	}
}

func TestDistrictLoginTakeoverAfterPasswordAndSelection(t *testing.T) {
	for _, host := range []string{"127.0.0.1", "127.0.0.2"} {
		t.Run(host, func(t *testing.T) {
			server, address, _ := districtTestServer(t)
			old := districtTestLogin(t, address, "", districtTestUIN)
			oldSession := districtTestSession(t, server, old)
			other := districtTestLogin(t, address, "", districtTestUIN+1)
			otherSession := districtTestSession(t, server, other)
			if !districtTestProof(t, address, host, districtTestUIN, districtTestPassword) {
				t.Fatal("second proof rejected")
			}
			if oldSession.transportClosed.Load() || oldSession.moderationKicked.Load() {
				t.Fatal("password screen evicted the owner before district selection")
			}
			newClient := districtTestDial(t, address, host)
			newClient.Write(welcomeLoginRequestPacket(t, districtTestUIN))
			packet, err := districtTestReadFrame(newClient)
			if err != nil {
				t.Fatal(err)
			}
			welcomeLoginResponse(t, packet)
			districtTestClosed(t, old)
			select {
			case <-oldSession.cleanupDone:
			default:
				t.Fatal("new login replied before old departure completed")
			}
			newSession := districtTestSession(t, server, newClient)
			if newSession.liveUIN.Load() != districtTestUIN || otherSession.transportClosed.Load() || otherSession.liveUIN.Load() != districtTestUIN+1 {
				t.Fatal("wrong account displaced or new owner missing")
			}
			section, _ := server.worldState().Section(1)
			if players := section.Snapshot(0).Players; len(players) != 2 {
				t.Fatalf("lobby retained ghost or lost new presence: %+v", players)
			}
			// Taking back the account is another normal login, not a GM ban.
			districtTestLogin(t, address, "", districtTestUIN)
			districtTestClosed(t, newClient)
		})
	}
}

func TestDistrictLoginInvalidAttemptsDoNotEvict(t *testing.T) {
	for _, invalid := range []string{"no_proof", "wrong_password", "wrong_section", "zero_role"} {
		t.Run(invalid, func(t *testing.T) {
			server, address, _ := districtTestServer(t)
			old := districtTestLogin(t, address, "", districtTestUIN)
			owner := districtTestSession(t, server, old)
			if invalid == "wrong_password" {
				if districtTestProof(t, address, "", districtTestUIN, "bad-password") {
					t.Fatal("incorrect password accepted")
				}
			} else if invalid != "no_proof" && !districtTestProof(t, address, "", districtTestUIN, districtTestPassword) {
				t.Fatal("password rejected")
			}
			packet := welcomeLoginRequestPacket(t, districtTestUIN)
			if invalid == "wrong_section" || invalid == "zero_role" {
				payload := make([]byte, 53)
				binary.BigEndian.PutUint32(payload, districtTestUIN)
				binary.BigEndian.PutUint16(payload[32:], 1)
				payload[38] = 1
				if invalid == "wrong_section" {
					binary.BigEndian.PutUint16(payload[32:], 2)
				} else {
					payload[38] = 0
				}
				packet = testLocalRoutedPacketWithPayload(t, game.LoginCommand, 2, 0xffff, 1, districtTestUIN, payload)
			}
			intruder := districtTestDial(t, address, "")
			intruder.Write(packet)
			districtTestClosed(t, intruder)
			if owner.moderationKicked.Load() || owner.transportClosed.Load() || owner.liveUIN.Load() != districtTestUIN {
				t.Fatal("invalid login displaced the authenticated owner")
			}
		})
	}
}

func TestDistrictLoginWaitsForRoomAndShopCleanup(t *testing.T) {
	server, address, shopAddress := districtTestServer(t)
	old := districtTestLogin(t, address, "", districtTestUIN)
	owner := districtTestSession(t, server, old)
	shop := districtTestDial(t, shopAddress, "")
	// The original native shop config request must bind without a fresh proof
	// and must never act as another district login.
	payload := make([]byte, 12)
	binary.BigEndian.PutUint32(payload, districtTestUIN)
	configPacket := testLocalRoutedPacketWithPayload(t, game.GetConfigFileCommand, 2, 0xffff, 1, districtTestUIN, payload)
	shop.Write(configPacket)
	if _, err := districtTestReadFrame(shop); err != nil {
		t.Fatal(err)
	}
	// Config fetches deliberately close after their response. Looking up that
	// socket raced unregisterLiveSession and did not model a persistent shop.
	districtTestClosed(t, shop)
	if owner.transportClosed.Load() {
		t.Fatal("closing the shop config socket displaced the hall owner")
	}
	shop = districtTestDial(t, shopAddress, "")
	shopSession := districtTestSession(t, server, shop)
	shopSession.mu.Lock()
	// Keep a real accepted auxiliary TCP socket alive for the cleanup test.
	// Config binding/closure was verified above; here no request may close it.
	if err := server.bindAuxiliaryShopConnection(shopSession, districtTestUIN); err != nil {
		shopSession.mu.Unlock()
		t.Fatal(err)
	}
	if !shopSession.auxiliary || owner.transportClosed.Load() {
		shopSession.mu.Unlock()
		t.Fatal("shop connection displaced the hall owner")
	}
	shopSession.mu.Unlock()
	owner.mu.Lock()
	if err := server.createSessionRoom(owner, 1, byte(roomstate.GameTypeAdventure)); err != nil {
		owner.mu.Unlock()
		t.Fatal(err)
	}
	roomID := owner.RoomID
	owner.mu.Unlock()
	if !districtTestProof(t, address, "", districtTestUIN, districtTestPassword) {
		t.Fatal("second password proof rejected")
	}
	// Hold the old dispatchers to model a last in-flight room/shop operation.
	owner.mu.Lock()
	shopSession.mu.Lock()
	var unlockOnce sync.Once
	unlock := func() { unlockOnce.Do(func() { shopSession.mu.Unlock(); owner.mu.Unlock() }) }
	defer unlock()
	newClient := districtTestDial(t, address, "")
	newClient.Write(welcomeLoginRequestPacket(t, districtTestUIN))
	for _, session := range []*connectionSession{owner, shopSession} {
		select {
		case <-session.done:
		case <-time.After(2 * time.Second):
			t.Fatal("old transport was not stopped")
		}
	}
	newClient.SetReadDeadline(time.Now().Add(80 * time.Millisecond))
	if _, err := districtTestReadFrame(newClient); err == nil {
		t.Fatal("new login completed before in-flight transactions")
	} else if timeout, ok := err.(net.Error); !ok || !timeout.Timeout() {
		t.Fatalf("new login closed instead of waiting: %v", err)
	}
	players, err := server.players()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := players.UpdateProfile(t.Context(), districtTestUIN, func(profile *game.PlayerProfile) error {
		profile.GameInfo.Money = 12045 // A final 300-sugar purchase commits.
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	unlock()
	newClient.SetReadDeadline(time.Now().Add(3 * time.Second))
	packet, err := districtTestReadFrame(newClient)
	if err != nil {
		t.Fatal(err)
	}
	response := welcomeLoginResponse(t, packet)
	if response.GameInfo.Money != 12045 {
		t.Fatalf("takeover restored stale wallet: %d", response.GameInfo.Money)
	}
	if _, exists := server.worldState().Room(roomID); exists {
		t.Fatal("empty room survived takeover")
	}
	newSession := districtTestSession(t, server, newClient)
	if newSession.liveRoomID.Load() != 0 {
		t.Fatal("new login inherited a stale room")
	}
	districtTestClosed(t, old)
	districtTestClosed(t, shop)
}

func TestDistrictLoginConcurrentRequestsHaveOneOwner(t *testing.T) {
	server, address, _ := districtTestServer(t)
	old := districtTestLogin(t, address, "", districtTestUIN)
	if !districtTestProof(t, address, "", districtTestUIN, districtTestPassword) {
		t.Fatal("second proof rejected")
	}
	const attempts = 8
	clients := make([]net.Conn, attempts)
	for i := range clients {
		clients[i] = districtTestDial(t, address, "")
	}
	packet := welcomeLoginRequestPacket(t, districtTestUIN)
	start := make(chan struct{})
	results := make(chan bool, attempts)
	for _, client := range clients {
		go func(connection net.Conn) {
			<-start
			connection.Write(packet)
			response, err := districtTestReadFrame(connection)
			results <- err == nil && len(response) > 0
		}(client)
	}
	close(start)
	succeeded := 0
	for range attempts {
		select {
		case ok := <-results:
			if ok {
				succeeded++
			}
		case <-time.After(4 * time.Second):
			t.Fatal("competing logins deadlocked")
		}
	}
	if succeeded != 1 {
		t.Fatalf("one password grant produced %d successful district logins", succeeded)
	}
	districtTestClosed(t, old)
	owners := 0
	server.liveMu.RLock()
	for _, session := range server.liveSessions {
		if session.liveUIN.Load() == districtTestUIN {
			owners++
		}
	}
	server.liveMu.RUnlock()
	if owners != 1 {
		t.Fatalf("live owners = %d", owners)
	}
}

func TestDistrictLoginTakeoverDuringAdventure(t *testing.T) {
	server, address, _ := districtTestServer(t)
	old := districtTestLogin(t, address, "", districtTestUIN)
	owner := districtTestSession(t, server, old)
	peerClient := districtTestLogin(t, address, "", districtTestUIN+1)
	peer := districtTestSession(t, server, peerClient)
	owner.mu.Lock()
	err := server.createSessionRoom(owner, 1, byte(roomstate.GameTypeAdventure))
	roomID := owner.RoomID
	owner.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	peer.mu.Lock()
	_, err = server.worldState().JoinRoom(peer.UIN, peer.Profile, roomID, peer.Profile.GameInfo.RoleID, 1)
	peer.setRoomID(roomID)
	peer.worldUIN = peer.UIN
	peerID := peer.Profile.PlayerID
	peer.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := server.worldState().SetReady(districtTestUIN+1, true); err != nil {
		t.Fatal(err)
	}
	const gameID uint32 = 88
	if _, err := server.worldState().StartMatchWithID(districtTestUIN, gameID); err != nil {
		t.Fatal(err)
	}
	owner.mu.Lock()
	participants, err := server.localAdventureParticipants(owner)
	ownerID := owner.Profile.PlayerID
	owner.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if err := server.replaceAdventureBattle(gameID, 1649, ownerID, participants); err != nil {
		t.Fatal(err)
	}
	server.projectRoomMatch(roomID, gameID, 1649)
	newClient := districtTestLogin(t, address, "", districtTestUIN)
	districtTestClosed(t, old)
	state, exists := server.worldState().Room(roomID)
	if !exists {
		t.Fatal("peer's room disappeared")
	}
	snapshot := state.Snapshot()
	if len(snapshot.Members) != 1 || snapshot.Members[0].PlayerID != peerID || snapshot.OwnerID != peerID {
		t.Fatalf("old actor retained or owner not transferred: %+v", snapshot)
	}
	newSession := districtTestSession(t, server, newClient)
	newSession.mu.Lock()
	retainedMatch := newSession.RoomID != 0 || newSession.CurrentGameID != 0 || newSession.CurrentMapID != 0
	newSession.mu.Unlock()
	if retainedMatch || peer.transportClosed.Load() || peer.liveUIN.Load() != districtTestUIN+1 {
		t.Fatal("takeover inherited old match or disconnected peer")
	}
}

func TestDistrictLoginRevokedContinuationCancelsQueuedAdmission(t *testing.T) {
	server, address, _ := districtTestServer(t)
	old := districtTestLogin(t, address, "", districtTestUIN)
	owner := districtTestSession(t, server, old)
	client := districtTestDial(t, address, "")
	client.Write(mustAuthFrame(t, accountauth.Message{Type: accountauth.MessageCompatibility, LauncherVersion: launchercompat.CurrentVersion}))
	if !readAuthTestMessage(t, client).Accepted {
		t.Fatal("compatibility rejected")
	}
	continuation := districtTestSession(t, server, client)
	if err := server.bindSessionContinuation(continuation, districtTestUIN); err != nil {
		t.Fatal(err)
	}
	// Another admission already owns the stripe. Closing a continuation which
	// is queued at that stripe must still let its TCP handler finish cleanup.
	slot := server.districtLoginSlot(districtTestUIN)
	slot <- struct{}{}
	defer func() { <-slot }()
	client.Write(welcomeLoginRequestPacket(t, districtTestUIN))
	finished := make(chan bool, 1)
	go func() {
		finished <- server.retirePreviousDistrictSessions(&connectionSession{}, districtTestUIN, owner.adventureSecurity.Load())
	}()
	select {
	case ok := <-finished:
		if !ok {
			t.Fatal("revoked queued continuation blocked takeover")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("queued login did not cancel when its transport closed")
	}
	districtTestClosed(t, old)
	districtTestClosed(t, client)
}
