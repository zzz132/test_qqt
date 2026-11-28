package probe

import (
	"net"
	"os"
	"slices"
	"testing"

	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

func TestTreasureStartConservesOverflow(t *testing.T) {
	root := os.Getenv("QQT_TEST_CLIENT_ROOT")
	if root == "" {
		t.Skip("QQT_TEST_CLIENT_ROOT not set")
	}
	c, err := mapdata.LoadCatalog(root)
	if err != nil {
		t.Fatal(err)
	}
	rules, err := mapdata.LoadDefaultCompetitiveMapRules()
	if err != nil {
		t.Fatal(err)
	}
	if err = c.ApplyCompetitiveMapRules(rules); err != nil {
		t.Fatal(err)
	}
	s := &Server{}
	profile := game.DefaultPlayerProfile()
	session := &connectionSession{RoomID: 1, CurrentGameID: 91, Profile: profile}
	peer := &connectionSession{RoomID: 1, CurrentGameID: 91, Profile: game.DefaultPlayerProfile()}
	peer.Profile.PlayerID = 2
	peer.liveRoomID.Store(1)
	peer.livePlayerID.Store(2)
	peer.liveUIN.Store(1000002)
	s.liveSessions = map[net.Conn]*connectionSession{nil: peer}
	participants := []match.CompetitiveParticipant{{PlayerID: 1, RoleID: 7, TeamID: 1}, {PlayerID: 2, RoleID: 8, TeamID: 2}}
	for _, id := range []uint32{1104, 1112, 1114, 1125} {
		entry, ok := c.CompetitiveMap(id)
		if !ok {
			t.Fatal(id)
		}
		field := roomstate.CompetitiveFieldNoItem
		if entry.RequiredItemField == 1 {
			field = roomstate.CompetitiveFieldItem
		}
		begin, err := s.newCompetitiveGameData(session, entry, field, 1, participants, false)
		if err != nil {
			t.Fatal(err)
		}
		roll, err := entry.RollCompetitiveWallItems(mapdata.CompetitiveWallItemRollOptions{ItemSeed: begin.ItemSeed, ParticipantCount: 2, LargestTeamSize: 1})
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(begin.NewItems, mergeCompetitiveSceneItems(roll.FinalItems)) || !slices.Equal(begin.Items, mergeCompetitiveSceneItems(roll.PendingItems)) {
			t.Fatal("wire tables differ from conserved plan")
		}
		wire, err := begin.MarshalLengthPrefixedNetworkBinary()
		if err != nil {
			t.Fatal(err)
		}
		decoded, err := game.ParseLengthPrefixedGameBeginDataNetwork(wire)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(begin.Items, decoded.Items) || !slices.Equal(begin.NewItems, decoded.NewItems) {
			t.Fatal("network codec changed treasure quota")
		}
		if len(begin.Items) == 0 {
			t.Fatalf("map %d lost bird reserve", id)
		}
		counts := map[uint32]int{}
		for _, group := range [][]game.GameItemType{begin.Items, begin.NewItems} {
			for _, item := range group {
				counts[item.ItemID] += int(item.Quantity)
			}
		}
		for _, id := range []uint32{1, 2, 3} {
			if counts[id] != 13 {
				t.Fatal(counts)
			}
		}
		if counts[150] != 8 || counts[151] != 4 || counts[152] != 2 {
			t.Fatal("changed gems")
		}
		if err = s.initializeWorkbookDelivery(begin); err != nil {
			t.Fatal(err)
		}
		if s.workbookDelivery(begin.GameID) == nil {
			t.Fatal("missing authoritative delivery ledger")
		}
	}
}
