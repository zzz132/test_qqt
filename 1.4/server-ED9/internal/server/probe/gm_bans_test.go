package probe

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"qqtang/internal/game/equipment"
	"qqtang/internal/protocol/game"
	gmserver "qqtang/internal/server/gm"
	"qqtang/internal/server/persistence"
)

func TestGMAccountBanClosesPrimaryShopAndContinuation(t *testing.T) {
	store := openStaffMuteStore(t)
	const uin uint32 = 1000001
	profile := game.DefaultPlayerProfile()
	profile.PlayerID = 23
	if err := store.Save(t.Context(), uin, profile); err != nil {
		t.Fatal(err)
	}
	server := &Server{playerStore: store, logWriter: io.Discard, authenticationState: newAuthenticationState(), liveSessions: make(map[net.Conn]*connectionSession)}
	newSocket := func(remote string) (*connectionSession, net.Conn) {
		connection, peer := net.Pipe()
		t.Cleanup(func() { connection.Close(); peer.Close() })
		session := &connectionSession{Profile: profile, connection: connection, remoteAddress: remote}
		server.liveSessions[connection] = session
		return session, peer
	}
	primary, primaryPeer := newSocket("203.0.113.7:12000")
	primary.setUIN(uin)
	shop, shopPeer := newSocket("203.0.113.7:12001")
	if err := server.bindAuxiliaryShopConnection(shop, uin); err != nil {
		t.Fatal(err)
	}
	continuation, continuationPeer := newSocket("203.0.113.7:12002")
	if err := server.bindSessionContinuation(continuation, uin); err != nil {
		t.Fatal(err)
	}
	if shop.liveUIN.Load() != 0 || continuation.liveUIN.Load() != 0 {
		t.Fatal("non-owning sockets became duplicate owners")
	}
	other, otherPeer := newSocket("203.0.113.8:12000")
	other.setUIN(1000002)
	key := accountAuthGrant{RemoteHost: "203.0.113.7", UIN: uin}
	server.pendingAuth[key] = time.Now().Add(time.Minute)
	server.navigationAuth[key] = time.Now().Add(time.Minute)
	server.rememberAuthenticatedSession(primary, primary.remoteAddress)
	server.roomPeerUDPPresence = map[uint32]roomPeerUDPEndpoint{uin: {Session: primary}}
	catalog, _ := equipment.NewCatalog(nil)
	gm, err := gmserver.New(store, nil, catalog, t.TempDir(), func(uint32) game.PlayerProfile { return profile }, gmserver.WithBanEnforcement(server.gmAccountBanned, server.gmIPBanChanged))
	if err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	gm.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodPut, "http://127.0.0.1/gm/api/penalties", strings.NewReader(`{"uin":1000001,"kind":"ban","permanent":true,"reason":"测试"}`)))
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"kicked":3`) {
		t.Fatalf("GM response=%d %s", response.Code, response.Body.String())
	}
	for _, peer := range []net.Conn{primaryPeer, shopPeer, continuationPeer} {
		peer.SetReadDeadline(time.Now().Add(time.Second))
		if _, err := peer.Read(make([]byte, 1)); err != io.EOF {
			t.Fatalf("banned socket still readable: %v", err)
		}
	}
	if other.moderationKicked.Load() {
		t.Fatal("different account was kicked")
	}
	otherPeer.SetReadDeadline(time.Now().Add(30 * time.Millisecond))
	if _, err := otherPeer.Read(make([]byte, 1)); err == io.EOF {
		t.Fatal("different account was disconnected")
	}
	if len(server.pendingAuth) != 0 || len(server.navigationAuth) != 0 || len(server.authenticatedSessions) != 0 || len(server.roomPeerUDPPresence) != 0 {
		t.Fatal("ban retained authentication or UDP state")
	}
	// An in-flight dispatcher defer may run after revocation; it must not
	// restore a resumable authenticated lease for the closed account.
	server.rememberAuthenticatedSession(primary, primary.remoteAddress)
	server.rememberAuthenticatedSession(shop, shop.remoteAddress)
	if len(server.authenticatedSessions) != 0 {
		t.Fatal("closed session recreated a lease")
	}
	if _, err = server.validateLegacyUDPSender(game.LegacyUDPControlHeader{UIN: uin, PlayerID: 23}, &net.UDPAddr{IP: net.ParseIP("203.0.113.7"), Port: 5000}); err == nil {
		t.Fatal("banned primary retained UDP sender authority")
	}
	late, _ := newSocket("203.0.113.7:12003")
	if err = server.bindAuxiliaryShopConnection(late, uin); err == nil {
		t.Fatal("late shop bind bypassed durable account block")
	}
	stored, _ := store.Load(t.Context(), uin)
	if !server.rejectBannedLogin("test-ban", uin, stored) {
		t.Fatal("banned account could relogin")
	}
	response = httptest.NewRecorder()
	gm.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodDelete, "http://127.0.0.1/gm/api/penalties", strings.NewReader(`{"uin":1000001,"kind":"ban"}`)))
	stored, _ = store.Load(t.Context(), uin)
	if response.Code != http.StatusOK || server.rejectBannedLogin("test-unban", uin, stored) {
		t.Fatal("unban did not permit a new login")
	}
}

func TestGMIPBanReloadAndLiveUDPEnforcement(t *testing.T) {
	store := openStaffMuteStore(t)
	server := &Server{playerStore: store, logWriter: io.Discard, authenticationState: newAuthenticationState(), config: Config{MaxPacketSize: 4096}}
	if _, err := store.SetIPBan(t.Context(), persistence.IPBan{IP: "::ffff:203.0.113.7", Permanent: true}, "test-gm", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := server.loadIPBans(); err != nil {
		t.Fatal(err)
	}
	if !server.ipBanActive("203.0.113.7:1234", time.Now()) || !server.ipBanActive("[::ffff:203.0.113.7]:5678", time.Now()) || server.ipBanActive("203.0.113.8:1234", time.Now()) {
		t.Fatal("startup/mapped IP lookup mismatch")
	}
	connection, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	server.wg.Add(1)
	go server.serveUDP(ctx, connection, ListenerConfig{Name: "test-gm-ip", Response: ResponseConfig{EchoAfterReceive: true}})
	t.Cleanup(func() { cancel(); connection.Close(); server.wg.Wait() })
	client, err := net.DialUDP("udp", nil, connection.LocalAddr().(*net.UDPAddr))
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	echo := func(message string, allowed bool) {
		t.Helper()
		client.SetDeadline(time.Now().Add(150 * time.Millisecond))
		if _, err := client.Write([]byte(message)); err != nil {
			t.Fatal(err)
		}
		buffer := make([]byte, 64)
		n, err := client.Read(buffer)
		if allowed && (err != nil || string(buffer[:n]) != message) {
			t.Fatalf("echo %q=%q %v", message, buffer[:n], err)
		}
		if !allowed && err == nil {
			t.Fatalf("blocked UDP forwarded %q", buffer[:n])
		}
	}
	echo("before-ban", true)
	catalog, _ := equipment.NewCatalog(nil)
	gm, err := gmserver.New(store, nil, catalog, t.TempDir(), func(uint32) game.PlayerProfile { return game.DefaultPlayerProfile() }, gmserver.WithBanEnforcement(server.gmAccountBanned, server.gmIPBanChanged))
	if err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	gm.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodPut, "http://127.0.0.1/gm/api/ip-bans", strings.NewReader(`{"ip":"127.0.0.1","permanent":true}`)))
	if response.Code != http.StatusOK {
		t.Fatalf("GM IP PUT=%d %s", response.Code, response.Body.String())
	}
	echo("during-ban", false)
	blockedConn, blockedPeer := net.Pipe()
	defer blockedConn.Close()
	defer blockedPeer.Close()
	if server.registerLiveSession(&connectionSession{}, blockedConn, "test-ip", "127.0.0.1:1", "127.0.0.1:2") {
		t.Fatal("banned IP established a TCP session")
	}
	response = httptest.NewRecorder()
	gm.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodDelete, "http://127.0.0.1/gm/api/ip-bans", strings.NewReader(`{"ip":"::ffff:127.0.0.1"}`)))
	if response.Code != http.StatusOK {
		t.Fatalf("GM IP DELETE=%d %s", response.Code, response.Body.String())
	}
	echo("after-unban", true)
	until := time.Now().Add(time.Hour).Unix()
	server.gmIPBanChanged(persistence.IPBan{IP: "127.0.0.1", Until: until})
	if server.ipBanActive("127.0.0.1:2", time.Unix(until, 0)) {
		t.Fatal("expired cached IP still blocked")
	}
}
