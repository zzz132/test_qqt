package probe

import (
	"fmt"
	"time"

	"qqtang/internal/protocol/game"
	"qqtang/internal/shopauth"
)

// The native framing boundary is shared by the shop and main connections.
// A signed configuration probe may precede REQUEST_LOGIN. Its password grant
// authorizes that read-only probe, never a shop binding or a lobby ownership.
func (server *Server) authenticateSignedAccountRequest(session *connectionSession, packet []byte) ([]byte, error) {
	original, proof, present, err := game.DecodeShopAuthenticatedRequest(packet)
	if err != nil {
		if present {
			return nil, fmt.Errorf("signed_account_proof_malformed")
		}
		return packet, nil
	} // Let the original protocol reject non-game frames.
	if !present {
		return packet, nil
	}
	inspection, err := game.InspectLocalPacket(original)
	if err != nil || !signedShopCommand(inspection.Command) {
		return nil, fmt.Errorf("signed_account_command_invalid")
	}
	if session == nil || session.moderationKicked.Load() || session.transportClosed.Load() {
		return nil, fmt.Errorf("signed_account_session_closed")
	}
	server.authMu.Lock()
	defer server.authMu.Unlock()
	now := time.Now()
	var security *adventureLoginSecurity
	for grant, candidate := range server.adventureSecurity {
		if grant.UIN != inspection.EnvelopeUIN || candidate.identity != proof.Identity || candidate.closed || !candidate.shopRequired {
			continue
		}
		if inspection.Command == game.GetConfigFileCommand && session.liveUIN.Load() == 0 {
			deadline, pending := server.pendingAuth[grant]
			if !pending || !deadline.After(now) {
				continue
			}
		} else if session.liveUIN.Load() != inspection.EnvelopeUIN || session.adventureSecurity.Load() != candidate {
			continue
		}
		if security != nil && security != candidate {
			return nil, fmt.Errorf("signed_account_identity_ambiguous")
		}
		security = candidate
	}
	if security == nil {
		return nil, fmt.Errorf("signed_account_identity_unavailable")
	}
	if err = shopauth.Verify(security.shopKey, proof, inspection.EnvelopeUIN, inspection.Command, inspection.SectionID, inspection.Payload, now, inspection.Plaintext[:14]); err != nil {
		return nil, fmt.Errorf("signed_account_proof_invalid")
	}
	if !security.shopReplay.Accept(proof.Counter) {
		return nil, fmt.Errorf("signed_account_proof_replayed")
	}
	return original, nil
}

func signedShopCommand(command uint16) bool {
	switch command {
	case game.GetConfigFileCommand, game.ShopListCommand, game.DealCommitByUINCommand, game.ShopBuyCommand, game.GameMoneyCommand, game.ItemStatusChangeCommand:
		return true
	default:
		return false
	}
}
