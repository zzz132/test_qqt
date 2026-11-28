package probe

import (
	"sort"

	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
)

type seatSpawn struct {
	player match.CompetitiveParticipant
	seat   byte
	camp   int
	index  int
	point  byte
}

// Index follows occupied seats. Reserve all directly matching points before
// filling seats whose index is beyond their camp's map vector.
func competitiveSeatSpawns(snapshot roomstate.Snapshot, m mapdata.CompetitiveMap, players []match.CompetitiveParticipant) []seatSpawn {
	if len(players) < 2 || m.NativeRule == 13 || len(m.SpawnGroupA) == 0 {
		return nil
	}
	seats := make(map[uint16]byte, len(snapshot.Members))
	for _, p := range snapshot.Members {
		seats[p.PlayerID] = p.SeatID
	}
	plan := make([]seatSpawn, 0, len(players))
	for _, p := range players {
		if p.Source != match.CompetitiveParticipantHuman || seats[p.PlayerID] == 0 {
			return nil
		}
		plan = append(plan, seatSpawn{player: p, seat: seats[p.PlayerID], index: -1})
	}
	sort.Slice(plan, func(i, j int) bool { return plan[i].seat < plan[j].seat })

	lengths := [2]int{len(m.SpawnGroupA), len(m.SpawnGroupB)}
	if m.ID == 1205 {
		lengths[0], lengths[1] = lengths[1], lengths[0]
	}
	var counts [2]int
	var otherTeam byte
	for i := range plan {
		row := &plan[i]
		if lengths[1] != 0 && row.player.TeamID != plan[0].player.TeamID {
			if otherTeam == 0 {
				otherTeam = row.player.TeamID
			} else if otherTeam != row.player.TeamID {
				return nil
			}
			row.camp = 1
		}
		counts[row.camp]++
	}
	if counts[0] > lengths[0] || counts[1] > lengths[1] || (lengths[1] != 0 && counts[1] == 0) {
		return nil
	}
	var used [2][8]bool
	for i := range plan {
		row := &plan[i]
		if i < lengths[row.camp] {
			row.index = i
			used[row.camp][i] = true
		}
	}
	for i := range plan {
		row := &plan[i]
		if row.index < 0 {
			for slot := range used[row.camp] {
				if !used[row.camp][slot] {
					row.index = slot
					used[row.camp][slot] = true
					break
				}
			}
		}
		camp, index := row.camp, row.index
		if m.ID == 819 && camp == 0 {
			index = [...]int{3, 2, 0, 1}[index]
		}
		if m.ID == 1205 {
			camp = 1 - camp
		}
		row.point = byte(camp*8 + index + 1)
	}
	return plan
}
