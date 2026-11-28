package probe

import (
	"time"

	"qqtang/internal/game/activities"
	"qqtang/internal/game/mapdata"
	"qqtang/internal/protocol/game"
)

// Beijing weekend entry waivers are limited to the two Golden City maps:
// 217 (Golden Armor outer city, 金甲票 990) and 218 (General Order inner city,
// 将军令 991). Maps 310/311 reuse the same entities but keep charging, and maps
// 219/220 have neither ticket nor Boss. Every other map, including the Lost
// Forest feather maps 1800..1804, keeps its normal admission.
func weekendFreeTicketItemID(mapID uint32) uint16 {
	switch mapID {
	case 217:
		return game.GoldenArmorTicketItemID
	case 218:
		return game.GeneralOrderItemID
	}
	return 0
}

// Saturday 00:00 through Monday 00:00 in Beijing. Callers must pass the actual
// selected map ID. This policy never changes permanent ownership, role/HP/rank
// rules, AI control cards or battle supplies.
func (server *Server) weekendFreeTicket(mapID uint32) uint16 {
	if server == nil || !server.config.EnableWeekendFreeTickets {
		return 0
	}
	ticket := weekendFreeTicketItemID(mapID)
	if ticket == 0 {
		return 0
	}
	now := time.Now()
	if server.entryClock != nil {
		now = server.entryClock()
	}
	day := now.In(activities.Beijing).Weekday()
	if day != time.Saturday && day != time.Sunday {
		return 0
	}
	return ticket
}

// waivedEntryTicket reports whether one requirement is the ticket waived for
// this specific map. Ownership-only qualifications are never waived.
func waivedEntryTicket(requirement mapdata.CompetitiveBossItemRequirement, waivedTicket uint16) bool {
	if waivedTicket == 0 || requirement.OwnershipOnly {
		return false
	}
	return requirement.ItemID == waivedTicket
}
