package probe

import (
	"bytes"
	"net"
	"reflect"
	"testing"

	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
)

func TestRandomTeamsBalanceIgnoreColorsAndPreserveRoster(t *testing.T) {
	for _, count := range []int{2, 4, 6, 8} {
		players := make([]match.CompetitiveParticipant, count)
		for i := range players {
			players[i].PlayerID = uint16(i + 1)
			players[i].TeamID = 8
		}
		original := append([]match.CompetitiveParticipant(nil), players...)
		got, err := randomCompetitiveTeams(players, bytes.NewReader(make([]byte, 128)))
		if err != nil {
			t.Fatal(err)
		}
		teams := map[byte]int{}
		seen := map[uint16]bool{}
		for _, p := range got {
			teams[p.TeamID]++
			if seen[p.PlayerID] {
				t.Fatal("duplicate player")
			}
			seen[p.PlayerID] = true
		}
		if teams[1] != count/2 || teams[2] != count/2 || len(teams) != 2 {
			t.Fatalf("unbalanced teams: %v", teams)
		}
		if !reflect.DeepEqual(players, original) {
			t.Fatal("mutated original lobby colors")
		}
	}
	for _, count := range []int{0, 1, 3, 5, 7, 9} {
		if _, err := randomCompetitiveTeams(make([]match.CompetitiveParticipant, count), bytes.NewReader(make([]byte, 128))); err == nil {
			t.Fatalf("accepted %d players", count)
		}
	}
	if _, err := randomCompetitiveTeams(make([]match.CompetitiveParticipant, 2), bytes.NewReader(nil)); err == nil {
		t.Fatal("ignored entropy failure")
	}
}

func TestRandomTeamNotificationsUseRoomIdentityAndNewColors(t *testing.T) {
	owner := &connectionSession{UIN: 1000001, RoomID: 7, Profile: game.PlayerProfile{PlayerID: 101}}
	peer := &connectionSession{}
	peer.liveUIN.Store(1000002)
	peer.livePlayerID.Store(202)
	peer.liveRoomID.Store(7)
	server := &Server{liveSessions: map[net.Conn]*connectionSession{nil: peer}}
	players := []game.PlayerGameInfo{{PlayerID: 202, TeamID: 1}, {PlayerID: 101, TeamID: 2}}
	got := server.gameBeginTeamNotifications(owner, players)
	want := []game.ChangeTeamNotification{{PlayerUIN: 1000002, PlayerID: 202, NewTeamID: 1}, {PlayerUIN: 1000001, PlayerID: 101, NewTeamID: 2}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("notifications=%+v want %+v", got, want)
	}
	for _, change := range got {
		if _, err := change.MarshalNetworkBinary(); err != nil {
			t.Fatal(err)
		}
	}
	peer.liveRoomID.Store(8)
	if got = server.gameBeginTeamNotifications(owner, players); len(got) != 1 || got[0].PlayerUIN != owner.UIN {
		t.Fatalf("included identity from another room: %+v", got)
	}
}
