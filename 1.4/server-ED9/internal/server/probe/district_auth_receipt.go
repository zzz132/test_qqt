package probe

import "time"

// A receipt records the exact capability consumed for an admission attempt.
// It is not a new credential and is usable only when departure cleanup fails.
type accountAuthReceipt struct {
	key         accountAuthGrant
	expires     time.Time
	navigation  bool
	directory   *connectionSession
	security    *adventureLoginSecurity
	revocations uint64
	restored    bool // Protected by authMu; a receipt can undo its take once.
}

// Caller holds authMu while capturing the capability and its security epoch.
func (server *Server) accountAuthReceiptLocked(key accountAuthGrant, expires time.Time, navigation bool) *accountAuthReceipt {
	security := server.adventureSecurity[key]
	receipt := &accountAuthReceipt{key: key, expires: expires, navigation: navigation, security: security}
	if security != nil {
		receipt.revocations = security.authRevocations
	}
	return receipt
}

func (server *Server) consumeAccountAuthReceipt(remote string, uin uint32) (bool, *accountAuthReceipt) {
	if server.pendingAuth == nil {
		return true, nil // Existing narrow Server literal fixtures only.
	}
	key := accountAuthGrant{RemoteHost: remoteHost(remote), UIN: uin}
	server.authMu.Lock()
	expires, ok := server.pendingAuth[key]
	delete(server.pendingAuth, key)
	receipt := server.accountAuthReceiptLocked(key, expires, false)
	server.authMu.Unlock()
	if ok && time.Now().Before(expires) {
		return true, receipt
	}
	return server.consumeAccountNavigationReceipt(remote, uin)
}

func (server *Server) consumeAccountNavigationReceipt(remote string, uin uint32) (bool, *accountAuthReceipt) {
	if uin == 0 {
		return false, nil
	}
	host := remoteHost(remote)
	key := accountAuthGrant{RemoteHost: host, UIN: uin}
	if server.navigationAuth != nil {
		server.authMu.Lock()
		expires, ok := server.navigationAuth[key]
		delete(server.navigationAuth, key)
		receipt := server.accountAuthReceiptLocked(key, expires, true)
		server.authMu.Unlock()
		if ok && time.Now().Before(expires) {
			server.clearLiveAccountNavigation(host, uin)
			return true, receipt
		}
	}
	server.liveMu.RLock()
	candidates := make([]*connectionSession, 0, 1)
	for _, candidate := range server.liveSessions {
		if candidate != nil && remoteHost(candidate.remoteAddress) == host {
			candidates = append(candidates, candidate)
		}
	}
	server.liveMu.RUnlock()
	for _, candidate := range candidates {
		server.authMu.Lock()
		if candidate.authNavigationUIN.CompareAndSwap(uin, 0) {
			receipt := server.accountAuthReceiptLocked(key, time.Time{}, true)
			receipt.directory = candidate
			// The live capability belongs to this connection's original key.
			receipt.security = candidate.adventureSecurity.Load()
			if receipt.security != nil {
				receipt.revocations = receipt.security.authRevocations
			}
			server.authMu.Unlock()
			return true, receipt
		}
		server.authMu.Unlock()
	}
	return false, nil
}

func (server *Server) restoreConsumedAccountAuth(session *connectionSession, receipt *accountAuthReceipt) bool {
	if receipt == nil || receipt.security == nil || session == nil || session.moderationKicked.Load() {
		return false
	}
	server.authMu.Lock()
	defer server.authMu.Unlock()
	now := time.Now()
	if receipt.restored || session.moderationKicked.Load() || server.ipBanActive(session.remoteAddress, now) ||
		remoteHost(session.remoteAddress) != receipt.key.RemoteHost || session.boundUIN.Load() != receipt.key.UIN ||
		session.adventureSecurity.Load() != receipt.security ||
		server.adventureSecurity[receipt.key] != receipt.security || receipt.security.authRevocations != receipt.revocations ||
		receipt.revocations == ^uint64(0) {
		return false
	}
	// Never replace a newer capability, create a second grant, or extend the
	// expiry of the capability which authorized this particular attempt.
	if expiry, exists := server.pendingAuth[receipt.key]; exists && now.Before(expiry) {
		return false
	}
	if expiry, exists := server.navigationAuth[receipt.key]; exists && now.Before(expiry) {
		return false
	}
	if receipt.directory != nil {
		directory := receipt.directory
		if directory.transportClosed.Load() || directory.moderationKicked.Load() || directory.adventureSecurity.Load() != receipt.security {
			return false
		}
		receipt.restored = directory.authNavigationUIN.CompareAndSwap(0, receipt.key.UIN)
		return receipt.restored
	}
	if !now.Before(receipt.expires) {
		return false
	}
	if receipt.navigation {
		server.navigationAuth[receipt.key] = receipt.expires
	} else {
		server.pendingAuth[receipt.key] = receipt.expires
	}
	receipt.restored = true
	return true
}
