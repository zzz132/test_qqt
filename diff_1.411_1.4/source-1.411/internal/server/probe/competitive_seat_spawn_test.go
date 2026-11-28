package probe

import (
	"encoding/binary"
	"slices"
	"testing"

	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

func TestRetiredSeatSpawnPreviewAcknowledgesWithoutLabels(t *testing.T) {
	const uin = 1_000_001
	const command = "/qqt seat-spawn 1"
	payload := make([]byte, game.RoomChatHeaderSize)
	binary.BigEndian.PutUint32(payload[:4], uin)
	binary.BigEndian.PutUint16(payload[10:12], uint16(len(command)))
	packet := testLocalRoutedPacketWithPayload(t, game.RoomChatCommand, 3, 0xffff, 1, uin, append(payload, command...))
	session := newChatSession(uin, 1, 1, 1, nil, packet)
	result := (&Server{}).handleChatMessage(session, "retired-seat-spawn-preview", packet)
	if !result.handled || len(result.followUp) != 0 || result.postResponse != nil {
		t.Fatalf("retired preview sent a notification or fell through: %+v", result)
	}
	ack, err := game.InspectLocalPacket(result.response)
	if err != nil || ack.Command != game.RoomChatCommand || !slices.Equal(ack.Payload, []byte{0, 0}) {
		t.Fatalf("retired preview did not acknowledge the old client: %+v / %v", ack, err)
	}
}

func TestCompetitiveSeatSpawnsUsesOccupiedSeatsAndReservesExistingPoints(t *testing.T) {
	for _, tc := range []struct {
		name  string
		mapID uint32
		seats []byte
		teams []byte
		want  []byte
	}{
		{"异色一对一", 1201, []byte{1, 2}, []byte{1, 2}, []byte{1, 10}},
		{"首座空缺与换色", 1201, []byte{2, 4}, []byte{2, 1}, []byte{1, 10}},
		{"同色顺排", 1201, []byte{1, 2, 3, 4}, []byte{2, 2, 1, 1}, []byte{1, 2, 11, 12}},
		{"包19上方", 819, []byte{1, 2}, []byte{1, 2}, []byte{4, 10}},
		{"英雄05左侧", 1205, []byte{1, 2}, []byte{1, 2}, []byte{9, 2}},
		{"满员补位", 1201, []byte{1, 2, 3, 4, 5, 6, 7, 8}, []byte{1, 2, 1, 2, 1, 2, 1, 2}, []byte{1, 10, 3, 12, 2, 9, 4, 11}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var snapshot roomstate.Snapshot
			var players []match.CompetitiveParticipant
			for i := len(tc.seats) - 1; i >= 0; i-- {
				id := uint16(10 + len(tc.seats) - i)
				snapshot.Members = append(snapshot.Members, roomstate.Member{PlayerID: id, SeatID: tc.seats[i]})
				players = append(players, match.CompetitiveParticipant{PlayerID: id, TeamID: tc.teams[i]})
			}
			m := mapdata.CompetitiveMap{ID: tc.mapID, SpawnGroupA: make([]mapdata.CompetitiveCell, 4), SpawnGroupB: make([]mapdata.CompetitiveCell, 4)}
			var points []byte
			for _, row := range competitiveSeatSpawns(snapshot, m, players) {
				points = append(points, row.point)
			}
			if !slices.Equal(points, tc.want) {
				t.Fatalf("seat points %v, want %v", points, tc.want)
			}
		})
	}
}
