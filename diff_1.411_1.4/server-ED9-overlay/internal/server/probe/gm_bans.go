package probe

import (
	"context"
	"fmt"
	"net"
	"time"

	"qqtang/internal/server/persistence"
)

func (server *Server) loadIPBans() error {
	if server.playerStore == nil {
		return nil
	}
	bans, err := server.playerStore.ActiveIPBans(context.Background(), time.Now())
	if err != nil {
		return fmt.Errorf("load IP bans: %w", err)
	}
	server.ipBansMu.Lock()
	server.ipBans = make(map[string]persistence.IPBan, len(bans))
	for _, ban := range bans {
		server.ipBans[ban.IP] = ban
	}
	server.ipBansMu.Unlock()
	return nil
}

func (server *Server) ipBanActive(remote string, now time.Time) bool {
	ip, err := persistence.NormalizeBanIP(remote)
	if err != nil {
		return false
	}
	server.ipBansMu.RLock()
	ban, ok := server.ipBans[ip]
	server.ipBansMu.RUnlock()
	return ok && ban.Active(now)
}

func (server *Server) checkBindingAccountBan(uin uint32) error {
	if _, resetting := server.gmCollectionResetting.Load(uin); resetting {
		return fmt.Errorf("account %d collections are being reset", uin)
	}
	if server.playerStore == nil {
		return nil
	}
	profile, err := server.playerStore.Load(context.Background(), uin)
	if err != nil {
		return err
	}
	if profile.BanActive(time.Now()) {
		return fmt.Errorf("account %d is banned", uin)
	}
	return nil
}

// Revoke both password grants and shop/navigation leases, then close every
// owning/auxiliary socket. Normal departure cleanup retains room settlement.
func (server *Server) gmAccountBanned(uin uint32) int {
	kicked := server.closeBannedConnections(func(session *connectionSession) bool {
		return session.boundUIN.Load() == uin || session.liveUIN.Load() == uin || session.authNavigationUIN.Load() == uin || session.authProofUIN.Load() == uin
	})
	server.revokeBannedAuth(func(key accountAuthGrant) bool { return key.UIN == uin })
	server.log(logEvent{Level: "info", Event: "gm_account_banned", AccountID: fmt.Sprint(uin), Result: fmt.Sprintf("kicked_%d", kicked)})
	return kicked
}

func (server *Server) gmIPBanChanged(ban persistence.IPBan) int {
	server.ipBansMu.Lock()
	if server.ipBans == nil {
		server.ipBans = make(map[string]persistence.IPBan)
	}
	if ban.Active(time.Now()) {
		server.ipBans[ban.IP] = ban
	} else {
		delete(server.ipBans, ban.IP)
	}
	server.ipBansMu.Unlock()
	if !ban.Active(time.Now()) {
		server.log(logEvent{Level: "info", Event: "gm_ip_unbanned", RemoteAddress: ban.IP})
		return 0
	}
	kicked := server.closeBannedConnections(func(session *connectionSession) bool {
		ip, err := persistence.NormalizeBanIP(session.remoteAddress)
		return err == nil && ip == ban.IP
	})
	server.revokeBannedAuth(func(key accountAuthGrant) bool {
		ip, err := persistence.NormalizeBanIP(key.RemoteHost)
		return err == nil && ip == ban.IP
	})
	server.log(logEvent{Level: "info", Event: "gm_ip_banned", RemoteAddress: ban.IP, Result: fmt.Sprintf("kicked_%d", kicked)})
	return kicked
}

func (server *Server) revokeBannedAuth(matches func(accountAuthGrant) bool) {
	server.authMu.Lock()
	defer server.authMu.Unlock()
	for key, security := range server.adventureSecurity {
		if matches(key) {
			security.close()
			delete(server.adventureSecurity, key)
		}
	}
	for key := range server.pendingAuth {
		if matches(key) {
			delete(server.pendingAuth, key)
		}
	}
	for key := range server.navigationAuth {
		if matches(key) {
			delete(server.navigationAuth, key)
		}
	}
	for key := range server.authenticatedSessions {
		if matches(key) {
			delete(server.authenticatedSessions, key)
		}
	}
}

func (server *Server) closeBannedConnections(matches func(*connectionSession) bool) int {
	server.liveMu.RLock()
	targets := make([]net.Conn, 0)
	uins := make(map[uint32]struct{})
	for connection, session := range server.liveSessions {
		if session != nil && matches(session) {
			session.moderationKicked.Store(true)
			targets = append(targets, connection)
			if uin := session.liveUIN.Load(); uin != 0 {
				uins[uin] = struct{}{}
			}
			if uin := session.boundUIN.Load(); uin != 0 {
				uins[uin] = struct{}{}
			}
		}
	}
	server.liveMu.RUnlock()
	for uin := range uins {
		server.clearRoomPeerUDPIdentity(uin)
	}
	for _, connection := range targets {
		if err := connection.Close(); err != nil {
			server.log(logEvent{Level: "warn", Event: "gm_ban_close_failed", ErrorContext: err.Error()})
		}
	}
	return len(targets)
}
