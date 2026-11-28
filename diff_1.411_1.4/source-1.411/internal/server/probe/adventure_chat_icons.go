package probe

import (
	"fmt"
	"qqtang/internal/protocol/game"
)

func isAdventureIconsHello(content string) bool {
	command, ok := normalizePlayerFeatureCommand(content)
	return ok && command == "adventure-icons ready"
}

// Snapshot once per message so broadcasting chat remains O(number of sessions),
// not one whole-session scan per recipient. Only atomics are read while the
// dispatcher's sender lock may be held. A new socket must opt in independently.
type adventureChatCapability struct{ ready, adventure bool }
type adventureChatAudience map[uint32]adventureChatCapability

func (server *Server) adventureChatAudience() adventureChatAudience {
	server.liveMu.RLock()
	defer server.liveMu.RUnlock()
	audience := make(adventureChatAudience, len(server.liveSessions))
	for _, session := range server.liveSessions {
		if uin := session.liveUIN.Load(); uin != 0 {
			audience[uin] = adventureChatCapability{session.adventureIconsReady.Load(), session.lobbyGameType.Load() == 2}
		}
	}
	return audience
}

func (audience adventureChatAudience) recipient(template []byte) (bool, bool) {
	packet, err := game.InspectLocalPacket(template)
	if err != nil {
		return false, false
	}
	capability := audience[packet.EnvelopeUIN]
	return capability.ready, capability.adventure
}

func (audience adventureChatAudience) buildSection(template []byte, message game.SectionChatNotification, courage int64) ([]byte, error) {
	if ready, adventure := audience.recipient(template); ready && adventure {
		message.Point = game.AdventureChatIcon(courage)
	}
	return game.BuildLocalSectionChatNotification(template, message)
}

func (audience adventureChatAudience) buildRoom(template []byte, message game.RoomChatNotification, courage int64, adventure bool) ([]byte, error) {
	if ready, _ := audience.recipient(template); ready && adventure {
		message.Content = fmt.Sprintf("/<level=%d> %s", game.AdventureChatIcon(courage), message.Content)
	}
	return game.BuildLocalRoomChatNotification(template, message)
}
