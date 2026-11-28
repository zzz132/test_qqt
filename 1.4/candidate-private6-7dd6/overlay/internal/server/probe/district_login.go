package probe

import (
	"context"
	"fmt"
	"time"

	"qqtang/internal/protocol/game"
)

type districtLoginAdmission struct {
	uin           uint32
	authenticated bool
	security      *adventureLoginSecurity
}

const districtTakeoverTimeout = 5 * time.Second

func (server *Server) districtLoginSlot(uin uint32) chan struct{} {
	server.districtLoginOnce.Do(func() {
		for index := range server.districtLoginSlots {
			server.districtLoginSlots[index] = make(chan struct{}, 1)
		}
	})
	return server.districtLoginSlots[uin%uint32(len(server.districtLoginSlots))]
}

// prepareDistrictLoginTakeover runs under the account admission stripe, but
// outside all session/room locks. Authentication and selection must succeed
// before disconnecting anyone. The normal login handler then reloads durable
// state after all old owners/shops have finished their last transactions.
func (server *Server) prepareDistrictLoginTakeover(session *connectionSession, id, remote string, request game.LoginRequest) bool {
	// Deny before consuming a grant or changing any previous owner's state.
	if !server.privateTestAccountAllowed(request.UIN) {
		return false
	}
	timing := server.beginRequestTiming(session, id, "login_admission", 1)
	defer timing.finish()
	reject := func(reason string) bool {
		server.log(logEvent{Level: "warn", Event: "district_login_rejected", ConnectionID: id,
			AccountID: fmt.Sprint(request.UIN), Result: reason})
		return false
	}
	if session.moderationKicked.Load() || session.transportClosed.Load() || server.ipBanActive(remote, time.Now()) {
		return reject("connection_revoked")
	}
	sectionID := server.gameSectionID
	if sectionID == 0 {
		sectionID = server.config.seedPlayerProfile().SectionID
	}
	if request.UIN == 0 || request.SectionID == 0 || sectionID != 0 && request.SectionID != sectionID {
		return reject("invalid_account_or_section")
	}
	session.mu.Lock()
	boundElsewhere := session.auxiliary || session.UIN != 0 && session.UIN != request.UIN
	session.mu.Unlock()
	if boundElsewhere {
		return reject("connection_already_bound")
	}
	authenticated, receipt := server.consumeAccountAuthReceipt(remote, request.UIN)
	admission := &districtLoginAdmission{uin: request.UIN, authenticated: authenticated}
	if admission.authenticated {
		var expectedSecurity *adventureLoginSecurity
		if receipt != nil {
			expectedSecurity = receipt.security
		}
		if !server.bindAdventureSecurity(session, remote, request.UIN, expectedSecurity) {
			return reject("password_grant_revoked")
		}
		admission.security = session.adventureSecurity.Load()
		session.mu.Lock()
		if session.liveUIN.Load() != 0 {
			session.mu.Unlock()
			return reject("already_owns_district")
		}
		// A config probe may have borrowed the old owner's room before the
		// fresh login arrived. This admission starts in the lobby, so discard
		// that non-owning continuation before it can be promoted on old close.
		session.UIN = 0
		session.continuation = false
		session.continuationUIN.Store(0)
		session.temporaryPlayerID = 0
		session.setRoomID(0)
		session.worldUIN = 0
		session.CurrentGameID, session.CurrentStageGameID, session.CurrentMapID = 0, 0, 0
		// Publish before the ban lookup, as shop/continuation binding does.
		session.boundUIN.Store(request.UIN)
		session.mu.Unlock()
		profile := server.config.playerProfileForUIN(request.UIN)
		if server.playerStore != nil {
			var err error
			profile, err = server.playerStore.Load(context.Background(), request.UIN)
			if err != nil {
				return reject("profile_unavailable")
			}
			if server.rejectBannedLogin(id, request.UIN, profile) {
				return false
			}
		}
		publicProfile, err := server.effectivePublicProfile(context.Background(), request.UIN, profile, time.Now())
		if err != nil {
			return reject("identity_unavailable")
		}
		// A configured premium role may be a stale local selector left over from
		// a timed purple-diamond entitlement that expired while offline. The
		// fallback is evaluated against the fresh effective identity and never
		// weakens the strict room-selection rule for a live entitlement.
		if _, _, roleErr := server.reconcileRoleSelection(request.RoleID, publicProfile.Identity); roleErr != nil {
			return reject("invalid_role")
		}
		if !server.retirePreviousDistrictSessions(session, request.UIN, admission.security) {
			server.restoreConsumedAccountAuth(session, receipt)
			return reject("previous_session_cleanup_pending")
		}
		// A newer password proof or a concurrent GM ban may revoke admission
		// while the old room actor is settling. Never switch to that new key.
		if !server.bindAdventureSecurity(session, remote, request.UIN, admission.security) {
			return reject("password_grant_superseded")
		}
	}
	session.mu.Lock()
	session.loginAdmission = admission
	session.mu.Unlock()
	return true
}

func (server *Server) retirePreviousDistrictSessions(incoming *connectionSession, uin uint32, security *adventureLoginSecurity) bool {
	server.liveMu.RLock()
	targets := make([]*connectionSession, 0, 2)
	for _, session := range server.liveSessions {
		if session == nil || session == incoming {
			continue
		}
		ownsAccount := session.liveUIN.Load() == uin || session.boundUIN.Load() == uin
		staleDirectory := session.authNavigationUIN.Load() == uin && session.adventureSecurity.Load() != security
		if ownsAccount || staleDirectory {
			// This flag suppresses both navigation leases and continuation
			// promotion. Reuse the transport revocation path, without a ban.
			session.moderationKicked.Store(true)
			targets = append(targets, session)
		}
	}
	server.liveMu.RUnlock()
	for _, session := range targets {
		server.stopTCP(session.connection)
	}
	timer := time.NewTimer(districtTakeoverTimeout)
	defer timer.Stop()
	for _, session := range targets {
		select {
		case <-session.cleanupDone:
		case <-server.done:
			return false
		case <-timer.C:
			return false
		}
	}
	// Old closes may have raced an already-running dispatcher. Expire their
	// snapshots only after cleanup; keep the incoming proof/key untouched.
	server.authMu.Lock()
	for key := range server.authenticatedSessions {
		if key.UIN == uin {
			delete(server.authenticatedSessions, key)
		}
	}
	server.authMu.Unlock()
	if len(targets) > 0 {
		server.log(logEvent{Level: "info", Event: "district_login_takeover", ConnectionID: incoming.connectionID,
			AccountID: fmt.Sprint(uin), Result: fmt.Sprintf("retired_%d_connections", len(targets))})
	}
	return true
}
