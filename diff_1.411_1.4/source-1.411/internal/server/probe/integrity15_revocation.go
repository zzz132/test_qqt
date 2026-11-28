package probe

import (
	"fmt"

	"qqtang/internal/protocol/game"
)

type integrity15Revocation struct {
	UIN      uint32
	Security *adventureLoginSecurity
	Content  string
}

// Prepare while the old key is still usable. The caller then revokes it using
// the original authority path; delivery is best effort and cannot delay that.
func prepareIntegrity15Revocation(uin uint32, security *adventureLoginSecurity, reason string) (integrity15Revocation, bool) {
	if uin == 0 || security == nil || (reason != "account_replaced" && reason != "revoked" && reason != "logout") {
		return integrity15Revocation{}, false
	}
	content := fmt.Sprintf("QQT_I15|%d|REVOKED|%s", uin, reason)
	tag, err := security.replay.SignIntegrity15Notice(security.identity, content)
	if err != nil {
		return integrity15Revocation{}, false
	}
	return integrity15Revocation{UIN: uin, Security: security, Content: content + "|" + tag}, true
}

// Call only after releasing authMu. This uses the existing bounded asynchronous
// TCP sender, never waits for a network write and never takes a session mutex.
// Queue acceptance is not proof of delivery or of native key destruction.
func (server *Server) enqueueIntegrity15Revocations(notices []integrity15Revocation) {
	for _, value := range notices {
		notice := value
		server.liveMu.RLock()
		var recipients []*connectionSession
		for _, candidate := range server.liveSessions {
			if candidate != nil && candidate.liveUIN.Load() == notice.UIN &&
				candidate.adventureSecurity.Load() == notice.Security && !candidate.transportClosed.Load() {
				recipients = append(recipients, candidate)
			}
		}
		server.liveMu.RUnlock()
		for _, candidate := range recipients {
			recipient := candidate
			template := recipient.packetTemplate()
			if len(template) == 0 {
				continue
			}
			packet, err := game.BuildLocalRawSectionChatNotification(template, notice.Content)
			if err != nil {
				continue
			}
			server.enqueueTCPIfCurrent(recipient.connection, recipient.connectionID, recipient.localAddress, recipient.remoteAddress,
				packet, "qqt_integrity15_revoked", func() bool {
					return recipient.liveUIN.Load() == notice.UIN && recipient.adventureSecurity.Load() == notice.Security && !recipient.transportClosed.Load()
				})
		}
	}
}
