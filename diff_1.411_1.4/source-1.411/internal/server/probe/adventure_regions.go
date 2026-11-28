package probe

import "strings"

func isAdventureRegionCommand(content string) bool {
	command, ok := normalizePlayerFeatureCommand(content)
	fields := strings.Fields(command)
	return ok && len(fields) > 0 && fields[0] == "pve-region"
}

// Withdrawn at the user's request: automatic follower region reconciliation
// caused gameplay problems. Consume old clients' reserved controls quietly,
// without opting in, updating cursors, broadcasting or touching NPC progress.
func (server *Server) handleAdventureRegionCommand(_ *connectionSession, response []byte, _ []string, _ bool) protocolMessageResult {
	return protocolMessageResult{handled: true, response: response, result: "qqt_region_disabled"}
}
