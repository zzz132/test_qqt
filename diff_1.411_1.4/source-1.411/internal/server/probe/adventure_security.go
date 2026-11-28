package probe

import (
	"context"
	"fmt"
	"sync"
	"time"

	"qqtang/internal/accountauth"
	"qqtang/internal/protocol/game"
	"qqtang/internal/shopauth"
)

// adventureLoginSecurity is shared by the password grant, directory socket,
// owning game socket and short reconnect lease. Reconnecting or changing maps
// never creates a replay guard or resets its counter. Only a new password
// proof creates a new object. All registry metadata is protected by authMu;
// sockets publish their reference atomically so GM never takes session.mu.
type adventureLoginSecurity struct {
	shopGate     sync.RWMutex
	shopKey      []byte
	shopRequired bool
	shopReplay   shopauth.ReplayWindow
	closed       bool
	replay       *game.SecureNextMapSession
	identity     [16]byte
	expires      time.Time
	attached     int
	// Invalidates a consumed admission receipt without disturbing an already
	// attached game session when another password attempt is rejected.
	authRevocations uint64
	// Independent monitor state; authMu paths never acquire this mutex.
	memoryMonitorMu sync.Mutex
	memoryMonitor   memoryMonitorLoginState
}

func (server *Server) grantSecureAccountAuth(session *connectionSession, remote string, uin uint32, key []byte) error {
	identity, err := accountauth.AdventureSessionID(key)
	if err != nil {
		return err
	}
	replay, err := game.NewSecureNextMapSession(key, identity)
	if err != nil {
		return err
	}
	shopKey, err := shopauth.DeriveKey(key)
	if err != nil {
		replay.Close()
		return err
	}
	var revocations []integrity15Revocation
	server.authMu.Lock()
	defer func() {
		server.authMu.Unlock()
		server.enqueueIntegrity15Revocations(revocations)
	}()
	if session.moderationKicked.Load() || server.ipBanActive(remote, time.Now()) {
		replay.Close()
		clear(shopKey)
		return fmt.Errorf("account authentication was revoked")
	}
	server.pruneAdventureSecurityLocked(time.Now())
	// A successful fresh proof revokes previous keys for this account, even if
	// their sockets have not finished their departure cleanup yet.
	for candidate, previous := range server.adventureSecurity {
		if candidate.UIN == uin {
			if server.config.EnableIntegrity15Monitor || server.config.EnableMemoryWindowMonitor || server.config.EnableMemoryWindowV2Monitor {
				if notice, ok := prepareIntegrity15Revocation(uin, previous, "account_replaced"); ok {
					revocations = append(revocations, notice)
				}
			}
			previous.close()
			delete(server.adventureSecurity, candidate)
			delete(server.pendingAuth, candidate)
			delete(server.navigationAuth, candidate)
			delete(server.authenticatedSessions, candidate)
		}
	}
	grant := accountAuthGrant{RemoteHost: remoteHost(remote), UIN: uin}
	expires := time.Now().Add(accountAuthGrantLifetime)
	server.adventureSecurity[grant] = &adventureLoginSecurity{replay: replay, identity: identity, expires: expires, shopKey: shopKey, shopRequired: session.authShopVersion == shopauth.Version}
	server.pendingAuth[grant] = expires
	return nil
}

func (server *Server) bindAdventureSecurity(session *connectionSession, remote string, uin uint32, expected *adventureLoginSecurity) bool {
	if server.adventureSecurity == nil {
		return true // Narrow legacy unit-test Server literals only.
	}
	server.authMu.Lock()
	defer server.authMu.Unlock()
	server.pruneAdventureSecurityLocked(time.Now())
	security := server.adventureSecurity[accountAuthGrant{RemoteHost: remoteHost(remote), UIN: uin}]
	if security == nil || session.moderationKicked.Load() || expected != nil && security != expected {
		return false
	}
	if !attachShopSecurityLocked(session, security) {
		return false
	}

	return true
}

func (server *Server) detachAdventureSecurity(session *connectionSession) {
	if server.adventureSecurity == nil || session == nil {
		return
	}
	server.authMu.Lock()
	defer server.authMu.Unlock()
	session.shopLifecycleMu.Lock()
	defer session.shopLifecycleMu.Unlock()
	if security := session.adventureSecurity.Load(); security != nil {
		security.shopGate.Lock()
		defer security.shopGate.Unlock()
		session.adventureSecurity.Store(nil)
		security.attached--
		// Existing grant/navigation deadlines remain authoritative. A final
		// game close additionally leaves the same short reconnect window as its
		// authenticated profile lease.
		deadline := time.Now().Add(authenticatedSessionLeaseLifetime)
		if security.expires.Before(deadline) {
			security.expires = deadline
		}
	}
}

func (server *Server) touchAdventureSecurityLocked(remote string, uin uint32, expires time.Time) {
	security := server.adventureSecurity[accountAuthGrant{RemoteHost: remoteHost(remote), UIN: uin}]
	if security != nil && security.expires.Before(expires) {
		security.expires = expires
	}
}

func (server *Server) pruneAdventureSecurityLocked(now time.Time) {
	for grant, security := range server.adventureSecurity {
		if security.attached == 0 && !now.Before(security.expires) {
			security.close()
			delete(server.adventureSecurity, grant)
			delete(server.pendingAuth, grant)
			delete(server.navigationAuth, grant)
			delete(server.authenticatedSessions, grant)
		}
	}
}

func (server *Server) runAdventureSecurityCleanup(ctx context.Context) {
	defer server.wg.Done()
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case now := <-ticker.C:
			server.authMu.Lock()
			server.pruneAdventureSecurityLocked(now)
			server.authMu.Unlock()
		case <-server.done:
			return
		case <-ctx.Done():
			return
		}
	}
}

func (server *Server) closeAdventureSecurity() {
	server.authMu.Lock()
	defer server.authMu.Unlock()
	for grant, security := range server.adventureSecurity {
		security.close()
		delete(server.adventureSecurity, grant)
	}
}

// openAuthenticatedNextMap only accepts the current owning socket and server
// stage context. The native opaque request is untrusted until GCM and the
// login-wide monotonic replay counter have both been checked. Map-clear and
// participant checks still belong to the adventure authority after this call.
// The caller already holds session.mu while dispatching its original frame.
func (server *Server) openAuthenticatedNextMap(session *connectionSession, inspection game.LocalPacketInspection, event game.GameEvent) (game.GameNextMapRequest, error) {
	if server.adventureSecurity == nil && event.Schema == game.RequestGameNextMap {
		return game.ParseGameNextMapRequest(event)
	}
	if err := server.validateMatchInputConnection(session); err != nil {
		return game.GameNextMapRequest{}, err
	}
	if session == nil || event.Schema != game.RequestSecureGameNextMap || session.moderationKicked.Load() ||
		inspection.Command != game.GameEventRequestCommand || inspection.Route != 3 || inspection.SectionID != session.RoomID ||
		event.UIN != session.UIN || inspection.EnvelopeUIN != session.UIN || session.liveUIN.Load() != session.UIN {
		return game.GameNextMapRequest{}, fmt.Errorf("secure next-map requires the authenticated room owner")
	}
	security := session.adventureSecurity.Load()
	server.authMu.Lock()
	defer server.authMu.Unlock()
	grant := accountAuthGrant{RemoteHost: remoteHost(session.remoteAddress), UIN: session.UIN}
	if security == nil || server.adventureSecurity[grant] != security || session.moderationKicked.Load() {
		return game.GameNextMapRequest{}, fmt.Errorf("secure next-map login is unavailable")
	}
	return security.replay.Open(game.SecureNextMapContext{
		SessionID: security.identity, UIN: session.UIN, ClientTag: event.ClientTag,
		RoomID: session.RoomID, GameID: session.CurrentGameID,
		StageGameID: session.CurrentStageGameID, MapID: session.CurrentMapID,
	}, event)
}

// close requires authMu; all derived secrets share the login revocation lifetime.
func (security *adventureLoginSecurity) close() {
	security.shopGate.Lock()
	defer security.shopGate.Unlock()
	security.closed = true
	clear(security.shopKey)
	security.shopKey = nil
	security.replay.Close()
}

// authMu serializes pointer replacement; the old gate makes transport close
// linearize against the same security object that queued debit authorizes.
func attachShopSecurityLocked(session *connectionSession, security *adventureLoginSecurity) bool {
	session.shopLifecycleMu.Lock()
	defer session.shopLifecycleMu.Unlock()
	previous := session.adventureSecurity.Load()
	if previous != security {
		if previous != nil {
			previous.shopGate.Lock()
			defer previous.shopGate.Unlock()
		}
		if session.transportClosed.Load() || session.moderationKicked.Load() {
			return false
		}
		if previous != nil {
			previous.attached--
		}
		security.attached++
		session.adventureSecurity.Store(security)
	}
	return !session.transportClosed.Load() && !session.moderationKicked.Load()
}
