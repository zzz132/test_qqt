package probe

import (
	"testing"

	"qqtang/internal/clientdata/sceneelement"
	"qqtang/internal/game/itemdelivery"
	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

func TestBrawlGameBeginUsesFixedQuotaOnWire(t *testing.T) {
	server := &Server{}
	session := &connectionSession{CurrentGameID: 19, Profile: game.DefaultPlayerProfile()}
	want := [2]int{73, 94}
	fields := []roomstate.CompetitiveFieldType{roomstate.CompetitiveFieldNoItem, roomstate.CompetitiveFieldItem}
	for _, capacity := range []int{30, 130} {
		entry := mapdata.CompetitiveMap{
			ID: 1018, Family: "match", NativeRule: 4, Rule: mapdata.CompetitiveRuleWrestle,
			HiddenItemCells: competitiveTestHiddenCells(capacity),
		}
		for players := 2; players <= 8; players++ {
			participants := make([]match.CompetitiveParticipant, players)
			for i := range participants {
				participants[i] = match.CompetitiveParticipant{PlayerID: uint16(i + 1), RoleID: 7, TeamID: byte(i%2 + 1)}
				if i != 0 {
					participants[i].Source = match.CompetitiveParticipantVirtualAI
				}
			}
			for repeat := 0; repeat < 8; repeat++ {
				begin, err := server.newCompetitiveGameData(session, entry, fields[repeat%len(fields)], 1, participants, false)
				if err != nil {
					t.Fatal(err)
				}
				wire, err := begin.MarshalLengthPrefixedNetworkBinary()
				if err != nil {
					t.Fatal(err)
				}
				decoded, err := game.ParseLengthPrefixedGameBeginDataNetwork(wire)
				if err != nil {
					t.Fatal(err)
				}
				hidden, pending := 0, 0
				for _, c := range decoded.NewItems {
					if sceneelement.IsTransformationPickup(sceneelement.ID(c.ItemID)) {
						t.Fatalf("field %d has wall transformation %d", fields[repeat%len(fields)], c.ItemID)
					}
					hidden += int(c.Quantity)
				}
				for _, c := range decoded.Items {
					if sceneelement.IsTransformationPickup(sceneelement.ID(c.ItemID)) {
						t.Fatalf("field %d has reserve transformation %d", fields[repeat%len(fields)], c.ItemID)
					}
					pending += int(c.Quantity)
				}

				if hidden+pending < want[0] || hidden+pending > want[1] || len(decoded.Players) != players {
					t.Fatalf("%d opening players: wire hidden=%d pending=%d players=%d", players, hidden, pending, len(decoded.Players))
				}
				if hidden > capacity || hidden != min(capacity, hidden+pending) || (capacity == 130 && pending != 0) {
					t.Fatalf("wall allocation lost quota: capacity=%d hidden=%d pending=%d", capacity, hidden, pending)
				}
				if begin.ServerBirdTransformMask != itemdelivery.BrawlSupplyFlag {
					t.Fatal("missing rule-4 policy")
				}
				if err = server.initializeWorkbookDelivery(begin); err != nil {
					t.Fatal("reserve bootstrap", err)
				}
				records, err := server.workbookDelivery(begin.GameID).ledger.RecordsAfter(0, 64)
				if err != nil || len(records) != 2 || records[1].SceneID != itemdelivery.BrawlSupplyFlag || records[1].Count != 0 || records[1].DueMS != 30000 {
					t.Fatal("bad three-group trip policy", records, err)
				}
				if _, err = records[1].MarshalBinary(); err != nil {
					t.Fatal("cannot send three-group trip policy", err)
				}
			}
		}
	}
}
