package probe

import (
	"strings"

	"qqtang/internal/protocol/game"
)

// Native whisper success ACKs render the retained request on the sender even
// when the server sends no destination notification. Internal controls must
// produce neither that ACK nor player-authored chat on the private route.
func (server *Server) handlePrivateFeatureControl(session *connectionSession, packet []byte, request game.AcrossSectionChatRequest) (protocolMessageResult, bool) {
	fields := strings.Fields(request.Content)
	reserved := len(fields) > 0 && fields[0] == "/qqt"
	if !reserved && !isSpectatorTransportControl(request.Content) {
		return protocolMessageResult{}, false
	}
	// Retain the explicitly supported old spectator transport, caller-bound
	// permissions and private state replies, but suppress the native self echo.
	if result, handled := server.handleSpectatorWhisperCommand(session, packet, request); handled {
		result.response = nil
		return result, true
	}
	// Other UI controls are accepted only on their existing server-only route.
	// Do not execute purchases, role changes or a raw-notice opt-in merely
	// because an old client leaked text to its retained whisper recipient.
	return protocolMessageResult{handled: true, result: "qqt_private_feature_suppressed"}, true
}
