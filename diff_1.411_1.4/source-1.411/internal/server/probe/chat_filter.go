package probe

import "qqtang/internal/game/chatfilter"

var builtInChatFilter = chatfilter.Default()

func (server *Server) filterChat(content string) string {
	if server != nil && server.config.ChatFilter != nil {
		return server.config.ChatFilter.Mask(content)
	}
	return builtInChatFilter.Mask(content)
}
