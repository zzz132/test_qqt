package probe

import (
	"strings"

	"qqtang/internal/launchercompat"
)

func (server *Server) launcherCompatibility(version uint32) (bool, string) {
	minimum := server.config.ClientCompatibility.MinimumLauncherVersion
	if server.adventureSecurity != nil && minimum < launchercompat.CurrentVersion {
		minimum = launchercompat.CurrentVersion
	}
	if version >= minimum {
		return true, "ok"
	}
	message := strings.TrimSpace(server.config.ClientCompatibility.UpdateMessage)
	if message == "" {
		message = launchercompat.DefaultUpdateMessage
	}
	return false, message
}
