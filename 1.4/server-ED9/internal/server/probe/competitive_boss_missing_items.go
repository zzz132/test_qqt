package probe

import (
	"fmt"
	"strings"

	"qqtang/internal/game/itemcatalog"
	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
)

type competitiveBossMissingItemsError struct{ Message string }

func (err *competitiveBossMissingItemsError) Error() string { return err.Message }

func itemRegistryNames(entries []itemcatalog.Entry) map[uint16]string {
	names := make(map[uint16]string, len(entries))
	for _, entry := range entries {
		if entry.ID > 0 && entry.ID <= 65535 {
			names[uint16(entry.ID)] = entry.Name
		}
	}
	return names
}

// A shared map can offer several Bosses. Prefer a candidate the host can
// summon, then one another participant can summon; never demand all candidates.
func (server *Server) missingCompetitiveBossItems(candidates []mapdata.CompetitiveBossCandidate, participants []match.CompetitiveParticipant, inventories map[uint16][]game.ItemInfo, profiles map[uint16]game.PlayerProfile, hostID uint16) error {
	return server.missingCompetitiveBossItemsOnMap(0, candidates, participants, inventories, profiles, hostID)
}

func (server *Server) missingCompetitiveBossItemsOnMap(mapID uint32, candidates []mapdata.CompetitiveBossCandidate, participants []match.CompetitiveParticipant, inventories map[uint16][]game.ItemInfo, profiles map[uint16]game.PlayerProfile, hostID uint16) error {
	if len(candidates) == 0 || len(participants) == 0 {
		return nil
	}
	waivedTicket := server.weekendFreeTicket(mapID)
	selected := candidates[0]
	found := false
	for _, playerID := range append([]uint16{hostID}, participantIDs(participants)...) {
		for _, candidate := range candidates {
			option, err := selectCompetitiveBossItemOptionWithFreeTickets(candidate, inventories[playerID], waivedTicket)
			if err != nil {
				return err
			}
			if len(option) != 0 {
				selected = candidate
				found = true
				break
			}
		}
		if found {
			break
		}
	}
	if !found {
		// A previously summoned Boss can be missing only its consumable now.
		// Prefer the closest remaining requirement set over an unrelated Boss.
		best := -1
		for _, candidate := range candidates {
			for _, option := range candidate.ItemOptions {
				for _, playerID := range append([]uint16{hostID}, participantIDs(participants)...) {
					score := 0
					for _, requirement := range option.Requirements {
						if waivedEntryTicket(requirement, waivedTicket) || inventoryQuantity(inventories[playerID], requirement.ItemID) >= requirement.Count {
							score++
						}
					}
					if score > best {
						best = score
						selected = candidate
					}
				}
			}
		}
	}
	for _, participant := range participants {
		inventory := inventories[participant.PlayerID]
		option, err := selectCompetitiveBossItemOptionWithFreeTickets(selected, inventory, waivedTicket)
		if err != nil {
			return err
		}
		if len(option) != 0 {
			continue
		}
		alternatives := make([]string, 0, len(selected.ItemOptions))
		for _, option := range selected.ItemOptions {
			missing := make([]string, 0, len(option.Requirements))
			for _, requirement := range option.Requirements {
				if waivedEntryTicket(requirement, waivedTicket) {
					continue
				}
				have := inventoryQuantity(inventory, requirement.ItemID)
				if have >= requirement.Count {
					continue
				}
				name := server.itemNamesByID[requirement.ItemID]
				if name == "" {
					name = fmt.Sprintf("道具(ID:%d)", requirement.ItemID)
				}
				term := fmt.Sprintf("%s（需要%d个，当前%d个）", name, requirement.Count, have)
				if requirement.OwnershipOnly {
					term = fmt.Sprintf("%s（需持有，不消耗）", name)
				}
				missing = append(missing, term)
			}
			alternatives = append(alternatives, strings.Join(missing, "及"))
		}
		profile := profiles[participant.PlayerID]
		name := strings.TrimSpace(profile.Nickname)
		if name == "" {
			name = fmt.Sprintf("%d", participant.PlayerID)
		}
		return &competitiveBossMissingItemsError{Message: fmt.Sprintf("玩家“%s”缺少%s，无法开局（%s）。", name, strings.Join(alternatives, "或"), selected.Name)}
	}
	return nil
}

func participantIDs(participants []match.CompetitiveParticipant) []uint16 {
	result := make([]uint16, 0, len(participants))
	for _, p := range participants {
		result = append(result, p.PlayerID)
	}
	return result
}
