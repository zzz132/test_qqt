package probe

import (
	"fmt"
)

// reconcileRoleSelection applies the explicit stale purple-diamond selector
// fallback shared by login and room entry. The caller must pass the fresh
// effective identity (timed entitlement included); this helper never reads or
// writes the stored profile. A nil rule set keeps the historical login rule
// that role ID 0 is invalid, while all other non-zero IDs pass through.
func (server *Server) reconcileRoleSelection(roleID byte, effectiveIdentity uint32) (byte, bool, error) {
	if server.roleRules == nil {
		if roleID == 0 {
			return 0, false, fmt.Errorf("role ID 0 is not selectable")
		}
		return roleID, false, nil
	}
	return server.roleRules.ResolveStalePurpleDiamondSelection(roleID, effectiveIdentity)
}
