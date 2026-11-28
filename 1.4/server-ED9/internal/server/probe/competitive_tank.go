package probe

import (
	"fmt"
	"sort"

	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
)

const (
	tankRedTeamID  = byte(1)
	tankBlueTeamID = byte(2)
)

type competitiveTankTeamBinding struct {
	PlayerID       uint16 `json:"player_id"`
	RoomTeamID     byte   `json:"room_team_id"`
	GameBeginIndex int    `json:"game_begin_index"`
	SpawnGroup     string `json:"spawn_group"`
	BaseTeamID     byte   `json:"base_team_id"`
	BaseCoordinate string `json:"base_coordinate"`
	DisplayColor   string `json:"display_color"`
}

// Freeze the native first-team/second-team binding without changing the
// chosen colors. Random-team starts already provide red/blue (1/2).
func normalizeTankParticipants(participants []match.CompetitiveParticipant) ([]match.CompetitiveParticipant, error) {
	if err := validateCompetitiveParticipantTeams(mapdata.CompetitiveMap{NativeRule: 13}, participants); err != nil {
		return nil, err
	}
	result := append([]match.CompetitiveParticipant(nil), participants...)
	sort.SliceStable(result, func(left, right int) bool {
		if result[left].TeamID != result[right].TeamID {
			return result[left].TeamID < result[right].TeamID
		}
		return result[left].PlayerID < result[right].PlayerID
	})
	return result, nil
}

func competitiveTankTeamBindings(selectedMap mapdata.CompetitiveMap, participants []match.CompetitiveParticipant) []competitiveTankTeamBinding {
	bindings := make([]competitiveTankTeamBinding, 0, len(participants))
	firstTeam := byte(0)
	if len(participants) > 0 {
		firstTeam = participants[0].TeamID
	}
	for index, participant := range participants {
		spawnGroup, objectiveIndex := "B", 1
		if participant.TeamID == firstTeam {
			spawnGroup, objectiveIndex = "A", 0
		}
		color := fmt.Sprintf("team_%d", participant.TeamID)
		if participant.TeamID == tankRedTeamID {
			color = "red"
		}
		if participant.TeamID == tankBlueTeamID {
			color = "blue"
		}
		coordinate := "unavailable"
		if objectiveIndex < len(selectedMap.ObjectiveCells) {
			cell := selectedMap.ObjectiveCells[objectiveIndex]
			coordinate = fmt.Sprintf("%d,%d", cell.Row, cell.Col)
		}
		bindings = append(bindings, competitiveTankTeamBinding{
			PlayerID: participant.PlayerID, RoomTeamID: participant.TeamID, GameBeginIndex: index,
			SpawnGroup: spawnGroup, BaseTeamID: participant.TeamID, BaseCoordinate: coordinate, DisplayColor: color,
		})
	}
	return bindings
}
