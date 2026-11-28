package probe

import (
	"net"
	"sync"
	"testing"
	"time"
)

func districtReceiptFixture() (*Server, *connectionSession, accountAuthGrant, time.Time) {
	key := accountAuthGrant{RemoteHost: "127.0.0.1", UIN: districtTestUIN}
	security := &adventureLoginSecurity{attached: 1}
	expires := time.Now().Add(time.Minute)
	server := &Server{}
	server.pendingAuth = map[accountAuthGrant]time.Time{key: expires}
	server.navigationAuth = make(map[accountAuthGrant]time.Time)
	server.adventureSecurity = map[accountAuthGrant]*adventureLoginSecurity{key: security}
	session := &connectionSession{remoteAddress: "127.0.0.1:40001"}
	session.boundUIN.Store(key.UIN)
	session.adventureSecurity.Store(security)
	return server, session, key, expires
}

func TestDistrictReceiptRestoresExactExpiryOnce(t *testing.T) {
	for _, navigation := range []bool{false, true} {
		name := "password"
		if navigation {
			name = "navigation"
		}
		t.Run(name, func(t *testing.T) {
			server, session, key, expires := districtReceiptFixture()
			if navigation {
				delete(server.pendingAuth, key)
				server.navigationAuth[key] = expires
			}
			accepted, receipt := server.consumeAccountAuthReceipt(session.remoteAddress, key.UIN)
			if !accepted || receipt == nil || receipt.navigation != navigation {
				t.Fatal("fixture capability was not consumed")
			}
			if !server.restoreConsumedAccountAuth(session, receipt) {
				t.Fatal("valid capability was not restored")
			}
			grantMap := server.pendingAuth
			if navigation {
				grantMap = server.navigationAuth
			}
			if !grantMap[key].Equal(expires) {
				t.Fatal("recovery extended or changed the original expiry")
			}
			if !server.consumeAccountAuth(session.remoteAddress, key.UIN) {
				t.Fatal("restored capability could not authorize one retry")
			}
			if server.restoreConsumedAccountAuth(session, receipt) {
				t.Fatal("the same receipt was restored more than once")
			}
			if server.consumeAccountAuth(session.remoteAddress, key.UIN) {
				t.Fatal("recovery created an additional capability")
			}
		})
	}
}

func TestDistrictReceiptRejectsChangedAuthority(t *testing.T) {
	cases := map[string]func(*Server, *connectionSession, accountAuthGrant, *accountAuthReceipt){
		"different_host": func(_ *Server, session *connectionSession, _ accountAuthGrant, _ *accountAuthReceipt) {
			session.remoteAddress = "127.0.0.2:40001"
		},
		"different_account": func(_ *Server, session *connectionSession, key accountAuthGrant, _ *accountAuthReceipt) {
			session.boundUIN.Store(key.UIN + 1)
		},
		"connection_revoked": func(_ *Server, session *connectionSession, _ accountAuthGrant, _ *accountAuthReceipt) {
			session.moderationKicked.Store(true)
		},
		"new_login_key": func(server *Server, _ *connectionSession, key accountAuthGrant, _ *accountAuthReceipt) {
			server.adventureSecurity[key] = &adventureLoginSecurity{}
		},
		"different_attached_key": func(_ *Server, session *connectionSession, _ accountAuthGrant, _ *accountAuthReceipt) {
			session.adventureSecurity.Store(&adventureLoginSecurity{})
		},
		"grants_revoked_same_attached_key": func(server *Server, session *connectionSession, key accountAuthGrant, _ *accountAuthReceipt) {
			server.revokeAccountAuth(session.remoteAddress, key.UIN)
		},
		"expired": func(_ *Server, _ *connectionSession, _ accountAuthGrant, receipt *accountAuthReceipt) {
			receipt.expires = time.Now().Add(-time.Millisecond)
		},
		"new_password_capability": func(server *Server, _ *connectionSession, key accountAuthGrant, _ *accountAuthReceipt) {
			server.pendingAuth[key] = time.Now().Add(2 * time.Minute)
		},
		"new_navigation_capability": func(server *Server, _ *connectionSession, key accountAuthGrant, _ *accountAuthReceipt) {
			server.navigationAuth[key] = time.Now().Add(2 * time.Minute)
		},
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			server, session, key, _ := districtReceiptFixture()
			_, receipt := server.consumeAccountAuthReceipt(session.remoteAddress, key.UIN)
			change(server, session, key, receipt)
			pending, hasPending := server.pendingAuth[key]
			navigation, hasNavigation := server.navigationAuth[key]
			if server.restoreConsumedAccountAuth(session, receipt) {
				t.Fatal("a changed authority was restored")
			}
			if after, exists := server.pendingAuth[key]; exists != hasPending || !after.Equal(pending) {
				t.Fatal("recovery modified another password capability")
			}
			if after, exists := server.navigationAuth[key]; exists != hasNavigation || !after.Equal(navigation) {
				t.Fatal("recovery modified another navigation capability")
			}
		})
	}
}

func TestDistrictReceiptLiveDirectoryDoesNotBecomeTimedGrant(t *testing.T) {
	for _, closed := range []bool{false, true} {
		server, session, key, _ := districtReceiptFixture()
		delete(server.pendingAuth, key)
		directory := &connectionSession{remoteAddress: "127.0.0.1:40002"}
		directory.adventureSecurity.Store(session.adventureSecurity.Load())
		directory.authNavigationUIN.Store(key.UIN)
		server.liveSessions = map[net.Conn]*connectionSession{nil: directory}
		accepted, receipt := server.consumeAccountAuthReceipt(session.remoteAddress, key.UIN)
		if !accepted || receipt == nil || receipt.directory != directory {
			t.Fatal("live directory capability was not captured")
		}
		directory.transportClosed.Store(closed)
		if restored := server.restoreConsumedAccountAuth(session, receipt); restored == closed {
			t.Fatalf("closed=%t recovery=%t", closed, restored)
		}
		if len(server.pendingAuth) != 0 || len(server.navigationAuth) != 0 {
			t.Fatal("live directory recovery created a timed capability")
		}
	}
}

func TestDistrictReceiptLiveTakeUsesAuthorityLock(t *testing.T) {
	server, session, key, _ := districtReceiptFixture()
	delete(server.pendingAuth, key)
	// Isolate the live-directory branch from the earlier timed-map lookup.
	server.navigationAuth = nil
	directory := &connectionSession{remoteAddress: "127.0.0.1:40002"}
	directory.adventureSecurity.Store(session.adventureSecurity.Load())
	directory.authNavigationUIN.Store(key.UIN)
	server.liveSessions = map[net.Conn]*connectionSession{nil: directory}
	server.authMu.Lock()
	var unlock sync.Once
	defer unlock.Do(func() { server.authMu.Unlock() })
	started := make(chan struct{})
	done := make(chan *accountAuthReceipt, 1)
	go func() {
		close(started)
		_, receipt := server.consumeAccountNavigationReceipt(session.remoteAddress, key.UIN)
		done <- receipt
	}()
	<-started
	// The old implementation changed the live capability before acquiring
	// authMu. Keeping the authority lock must keep that capability intact.
	limit := time.NewTimer(40 * time.Millisecond)
	defer limit.Stop()
	select {
	case <-done:
		t.Fatal("live capability was consumed without the authority lock")
	case <-limit.C:
	}
	if directory.authNavigationUIN.Load() != key.UIN {
		t.Fatal("live capability changed before its authority epoch was captured")
	}
	unlock.Do(func() { server.authMu.Unlock() })
	var receipt *accountAuthReceipt
	select {
	case receipt = <-done:
	case <-time.After(time.Second):
		t.Fatal("live capability take did not finish")
	}
	server.revokeAccountAuth(session.remoteAddress, key.UIN)
	if server.restoreConsumedAccountAuth(session, receipt) {
		t.Fatal("a revoked live directory capability was restored")
	}
}

func TestDistrictReceiptConcurrentRecoveryIsSingleUse(t *testing.T) {
	server, session, key, _ := districtReceiptFixture()
	_, receipt := server.consumeAccountAuthReceipt(session.remoteAddress, key.UIN)
	const attempts = 16
	start := make(chan struct{})
	answers := make(chan bool, attempts)
	for index := 0; index < attempts; index++ {
		go func() {
			<-start
			answers <- server.restoreConsumedAccountAuth(session, receipt)
		}()
	}
	close(start)
	succeeded := 0
	for index := 0; index < attempts; index++ {
		if <-answers {
			succeeded++
		}
	}
	if succeeded != 1 {
		t.Fatalf("one consumed capability produced %d recoveries", succeeded)
	}
}
