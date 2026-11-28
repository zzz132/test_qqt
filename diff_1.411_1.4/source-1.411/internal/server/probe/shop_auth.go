package probe

import (
	"fmt"
	"qqtang/internal/protocol/game"
	"qqtang/internal/shopauth"
	"time"
)

// authenticateShopRequest runs on the connection reader before any identity-bearing
// legacy decode. A bad proof is terminal and can never reach the IP fallback.
func (server *Server) authenticateShopRequest(session *connectionSession, packet []byte) (result []byte, resultErr error) {
	if session == nil {
		return nil, fmt.Errorf("shop_session_unavailable")
	}
	defer func() {
		if resultErr == nil && session.shopSecurity != nil {
			resultErr = server.bindSignedShopConnection(session, session.shopPrimary.liveUIN.Load())
		}
	}()
	original, proof, present, err := game.DecodeShopAuthenticatedRequest(packet)
	if err != nil {
		return nil, fmt.Errorf("malformed_shop_proof")
	}
	inspection, err := game.InspectLocalPacket(original)
	if err != nil {
		return nil, fmt.Errorf("malformed_shop_packet")
	}
	server.liveMu.RLock()
	var primary *connectionSession
	for _, active := range server.liveSessions {
		if active != session && active.liveUIN.Load() == inspection.EnvelopeUIN {
			primary = active
			break
		}
	}
	server.liveMu.RUnlock()
	var security *adventureLoginSecurity
	if primary != nil {
		security = primary.adventureSecurity.Load()
	}
	server.authMu.Lock()
	defer server.authMu.Unlock()
	if !present {
		if session.shopSecurity != nil || security != nil && security.shopRequired {
			return nil, fmt.Errorf("shop_proof_required")
		}
		// A required login's short lease must not permit an unsigned reconnection.
		for grant, candidate := range server.adventureSecurity {
			if grant.UIN == inspection.EnvelopeUIN && candidate.shopRequired && !candidate.closed {
				return nil, fmt.Errorf("shop_proof_required")
			}
		}
		return original, nil
	}
	if primary == nil || security == nil || !security.shopRequired || security.closed || primary.moderationKicked.Load() || primary.transportClosed.Load() || session.moderationKicked.Load() || session.transportClosed.Load() || primary.liveUIN.Load() != inspection.EnvelopeUIN {
		return nil, fmt.Errorf("shop_owner_unavailable")
	}
	if session.shopSecurity != nil && session.shopSecurity != security {
		return nil, fmt.Errorf("shop_login_replaced")
	}
	if security.identity != proof.Identity || server.adventureSecurity[accountAuthGrant{RemoteHost: remoteHost(primary.remoteAddress), UIN: inspection.EnvelopeUIN}] != security {
		return nil, fmt.Errorf("shop_login_replaced")
	}
	if err := shopauth.Verify(security.shopKey, proof, inspection.EnvelopeUIN, inspection.Command, inspection.SectionID, inspection.Payload, time.Now(), inspection.Plaintext[:14]); err != nil {
		return nil, fmt.Errorf("shop_proof_invalid")
	}
	if !security.shopReplay.Accept(proof.Counter) {
		return nil, fmt.Errorf("shop_proof_replayed")
	}
	session.shopSecurity = security
	session.shopPrimary = primary
	return original, nil
}

// bindSignedShopConnection is reached only after the current frame was verified.
// authMu protects the registry and attachment count; never acquire primary.mu
// while holding it (departure and profile projection take the opposite order).
func (server *Server) bindSignedShopConnection(session *connectionSession, uin uint32) error {
	primary, security := session.shopPrimary, session.shopSecurity
	if primary == nil || security == nil {
		return fmt.Errorf("shop_proof_required")
	}
	if err := server.checkBindingAccountBan(uin); err != nil {
		return err
	}
	if session.auxiliary {
		server.authMu.Lock()
		defer server.authMu.Unlock()
		if session.UIN != uin || security.closed || primary.liveUIN.Load() != uin || primary.moderationKicked.Load() || primary.transportClosed.Load() || session.moderationKicked.Load() || session.transportClosed.Load() || primary.adventureSecurity.Load() != security || server.adventureSecurity[accountAuthGrant{RemoteHost: remoteHost(primary.remoteAddress), UIN: uin}] != security {
			return fmt.Errorf("shop_login_replaced")
		}
		return nil
	}
	primary.mu.Lock()
	defer primary.mu.Unlock()
	server.authMu.Lock()
	defer server.authMu.Unlock()
	if security.closed || primary.liveUIN.Load() != uin || primary.moderationKicked.Load() || primary.transportClosed.Load() || session.moderationKicked.Load() || session.transportClosed.Load() || primary.adventureSecurity.Load() != security || server.adventureSecurity[accountAuthGrant{RemoteHost: remoteHost(primary.remoteAddress), UIN: uin}] != security {
		return fmt.Errorf("shop_login_replaced")
	}
	if session.UIN != 0 && session.UIN != uin {
		return fmt.Errorf("shop_account_mismatch")
	}
	if !attachShopSecurityLocked(session, security) {
		return fmt.Errorf("shop_owner_unavailable")
	}

	session.UIN = uin
	session.boundUIN.Store(uin)
	session.auxiliary = true
	session.replaceProfile(primary.Profile)
	session.setSelectedRoleID(primary.selectedRoleID())
	session.setSelectedTeamID(primary.selectedTeamID())
	return nil
}

// lockSignedShopPurchase is called after the application player lock and immediately
// before the repository transaction. Its returned gate never needs another global
// lock; revocation takes authMu -> gate, while debit holds only this login gate.
func (server *Server) lockSignedShopPurchase(session *connectionSession, uin uint32) (func(), error) {
	if session == nil || session.UIN != uin {
		return nil, fmt.Errorf("shop_account_mismatch")
	}
	security, primary := session.shopSecurity, session.shopPrimary
	if security == nil {
		server.authMu.Lock()
		defer server.authMu.Unlock()
		for grant, candidate := range server.adventureSecurity {
			if grant.UIN == uin && candidate.shopRequired && !candidate.closed {
				return nil, fmt.Errorf("shop_proof_required")
			}
		}
		return func() {}, nil
	}
	server.authMu.Lock()
	security.shopGate.RLock()
	if primary == nil || security.closed || !security.shopRequired || primary.liveUIN.Load() != uin || primary.adventureSecurity.Load() != security || session.adventureSecurity.Load() != security || primary.transportClosed.Load() || session.transportClosed.Load() || primary.moderationKicked.Load() || session.moderationKicked.Load() || server.adventureSecurity[accountAuthGrant{RemoteHost: remoteHost(primary.remoteAddress), UIN: uin}] != security {
		security.shopGate.RUnlock()
		server.authMu.Unlock()
		return nil, fmt.Errorf("shop_login_replaced")
	}
	server.authMu.Unlock()
	return security.shopGate.RUnlock, nil
}

// These lifecycle transitions serialize with an already-authorized debit without
// acquiring authMu. The gate holder never calls back into transport or room state.
func (session *connectionSession) markShopModerationKicked() {
	session.shopLifecycleMu.Lock()
	defer session.shopLifecycleMu.Unlock()
	if security := session.adventureSecurity.Load(); security != nil {
		security.shopGate.Lock()
		defer security.shopGate.Unlock()
	}
	session.moderationKicked.Store(true)
}
func (session *connectionSession) retireShopLiveUIN() {
	session.shopLifecycleMu.Lock()
	defer session.shopLifecycleMu.Unlock()
	if security := session.adventureSecurity.Load(); security != nil {
		security.shopGate.Lock()
		defer security.shopGate.Unlock()
	}
	session.liveUIN.Store(0)
}
