package probe

import (
	"strconv"
	"strings"

	"qqtang/internal/protocol/game"
)

// Screen transport controls have no player-authored chat output. Muting speech
// must not prevent an old client from registering its battle publisher.
func isSpectatorTransportControl(content string) bool {
	parts := strings.Fields(strings.TrimSpace(content))
	if len(parts) == 2 && strings.EqualFold(parts[0], "/kinchat") && strings.EqualFold(parts[1], "off") {
		return true
	}
	if len(parts) < 3 || parts[0] != "/qqt" || parts[1] != "screen" {
		return false
	}
	if len(parts) == 3 {
		return parts[2] == "source" || parts[2] == "off" || parts[2] == "status"
	}
	if len(parts) == 4 && parts[2] == "watch" {
		n, err := strconv.ParseUint(parts[3], 10, 16)
		return err == nil && n != 0
	}
	return false
}

// Both public and accidentally private controls use the same caller-bound
// permission checks, tickets and reply. The selected whisper target is never
// used as a screen source, viewer or reply recipient.
func (server *Server) spectatorScreenCommandResult(session *connectionSession, response []byte, args []string) protocolMessageResult {
	message := server.executeSpectatorScreenCommand(session, args)
	uin := session.UIN
	return protocolMessageResult{handled: true, response: response, result: "qqt_spectator_screen", postResponse: func() {
		server.sendUINNotification(uin, "qqt_spectator_screen_state", func(template []byte) ([]byte, error) {
			return game.BuildLocalRawSectionChatNotification(template, message)
		})
	}}
}

func (server *Server) handleSpectatorWhisperCommand(session *connectionSession, packet []byte, request game.AcrossSectionChatRequest) (protocolMessageResult, bool) {
	command, recognized := normalizePlayerFeatureCommand(request.Content)
	args := strings.Fields(command)
	screen := recognized && len(args) > 0 && args[0] == "screen"
	cleanup := strings.Fields(request.Content)
	reset := len(cleanup) == 2 && strings.EqualFold(cleanup[0], "/kinchat") && strings.EqualFold(cleanup[1], "off")
	if !screen && !reset {
		return protocolMessageResult{}, false
	}
	response, err := game.BuildLocalAcrossSectionChatResponse(packet, 0, request.DestinationPlayerUIN)
	if err != nil {
		return protocolMessageResult{handled: true, result: "qqt_spectator_whisper_response_failed"}, true
	}
	if reset {
		// Local chat-mode housekeeping has no message for another account.
		return protocolMessageResult{handled: true, response: response, result: "qqt_spectator_chat_reset"}, true
	}
	return server.spectatorScreenCommandResult(session, response, args), true
}
