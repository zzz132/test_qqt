package probe

import (
	"context"
	"io"
	"net"
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
	"qqtang/internal/server/application"
	"qqtang/internal/server/persistence"
)

func TestGMCollectionResetDrainsAllSocketsBeforeClear(t *testing.T) {
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	const target, other uint32 = 1000001, 1000002
	profile := game.DefaultPlayerProfile()
	profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(22, 1)}
	if err = store.Save(t.Context(), target, profile); err != nil {
		t.Fatal(err)
	}
	players, err := application.NewPlayerService(store, nil)
	if err != nil {
		t.Fatal(err)
	}
	server := &Server{playerStore: store, playerService: players, logWriter: io.Discard, authenticationState: newAuthenticationState(), liveSessions: map[net.Conn]*connectionSession{}}
	newSocket := func() *connectionSession {
		conn, peer := net.Pipe()
		t.Cleanup(func() { conn.Close(); peer.Close() })
		session := &connectionSession{connection: conn, cleanupDone: make(chan struct{}), transportDone: make(chan struct{}), remoteAddress: "203.0.113.7:12000"}
		server.liveSessions[conn] = session
		return session
	}
	primary, shop, navigation, proof, untouched := newSocket(), newSocket(), newSocket(), newSocket(), newSocket()
	primary.setUIN(target)
	shop.boundUIN.Store(target)
	navigation.authNavigationUIN.Store(target)
	proof.authProofUIN.Store(target)
	untouched.setUIN(other)
	key := accountAuthGrant{RemoteHost: "203.0.113.7", UIN: target}
	server.pendingAuth[key] = time.Now().Add(time.Minute)
	server.navigationAuth[key] = time.Now().Add(time.Minute)
	server.authenticatedSessions[key] = authenticatedSessionLease{Expires: time.Now().Add(time.Minute)}
	server.roomPeerUDPPresence = map[uint32]roomPeerUDPEndpoint{target: {Session: primary}}
	writeFinished := make(chan struct{})
	result := make(chan error, 1)
	go func() {
		result <- server.gmCollectionReset(t.Context(), target, func(ctx context.Context) error {
			select {
			case <-writeFinished:
			default:
				t.Error("clear overtook the old writer")
			}
			late := &connectionSession{}
			if err := server.bindAuxiliaryShopConnection(late, target); err == nil {
				t.Error("shop rebound during reset")
			}
			if server.accountOnlineForGM(target) {
				t.Error("target still has an authenticated owner or lease")
			}
			return players.ResetPlayerCollections(ctx, target, persistence.CollectionResetAudit{Actor: "test-gm", CodexScope: "all"}, server.accountOnlineForGM)
		})
	}()
	for _, session := range []*connectionSession{primary, shop, navigation, proof} {
		select {
		case <-session.transportDone:
		case <-time.After(2 * time.Second):
			t.Fatal("target socket was not closed")
		}
		if !session.moderationKicked.Load() {
			t.Fatal("target can still restore a lease")
		}
	}
	select {
	case err := <-result:
		t.Fatalf("clear did not wait for cleanup: %v", err)
	default:
	}
	// Reproduce a final old-session write after EOF but before cleanup completes.
	if err = players.UpdateStoredProfile(t.Context(), target, func(profile *game.PlayerProfile) error {
		profile.Inventory = append(profile.Inventory, game.NewPermanentItemInfo(31, 9))
		profile.GameInfo.Money = 888
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	close(writeFinished)
	server.liveMu.Lock()
	for _, session := range []*connectionSession{primary, shop, navigation, proof} {
		delete(server.liveSessions, session.connection)
		close(session.cleanupDone)
	}
	server.liveMu.Unlock()
	if err = <-result; err != nil {
		t.Fatal(err)
	}
	profile, err = store.Load(t.Context(), target)
	if err != nil || len(profile.Inventory) != 0 || profile.GameInfo.Money != 888 || profile.BanActive(time.Now()) {
		t.Fatalf("reset/last settlement/account ban state: %+v %v", profile, err)
	}
	if untouched.transportClosed.Load() || untouched.moderationKicked.Load() {
		t.Fatal("another player sharing the IP was kicked")
	}
	if err = server.checkBindingAccountBan(target); err != nil {
		t.Fatalf("reset left a permanent binding block: %v", err)
	}
	if len(server.pendingAuth) != 0 || len(server.navigationAuth) != 0 || len(server.authenticatedSessions) != 0 || len(server.roomPeerUDPPresence) != 0 {
		t.Fatal("stale grants/UDP authority survived reset")
	}
	logs, err := store.ListCollectionResetHistory(t.Context(), target)
	if err != nil || len(logs) != 1 || logs[0].InventoryKinds != 2 {
		t.Fatalf("clear log did not reflect last write: %v %v", logs, err)
	}
}

func TestGMCollectionResetCleanupTimeoutDoesNotMutate(t *testing.T) {
	server := &Server{logWriter: io.Discard, authenticationState: newAuthenticationState(), liveSessions: map[net.Conn]*connectionSession{}}
	conn, peer := net.Pipe()
	defer conn.Close()
	defer peer.Close()
	session := &connectionSession{connection: conn, cleanupDone: make(chan struct{}), transportDone: make(chan struct{})}
	session.setUIN(1)
	server.liveSessions[conn] = session
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	mutated := false
	if err := server.gmCollectionReset(ctx, 1, func(context.Context) error { mutated = true; return nil }); err == nil {
		t.Fatal("unfinished cleanup was ignored")
	}
	if mutated {
		t.Fatal("timed-out cleanup cleared storage")
	}
	if _, ok := server.gmCollectionResetting.Load(uint32(1)); ok {
		t.Fatal("timeout left the account gate active")
	}
	slot := server.districtLoginSlot(1)
	select {
	case slot <- struct{}{}:
		<-slot
	default:
		t.Fatal("timeout retained admission stripe")
	}
}
