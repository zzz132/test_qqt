package probe

import (
	"fmt"
	"net"
	"testing"

	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

// Exercise the production TCP and fast handlers, including the collector's
// real connection. A shared ledger must suppress the other transport's replay.
func TestNativePetContentsOnlyReachSuccessfulCollector(t *testing.T) {
	for _, mode := range []string{"competitive", "adventure", "contest"} {
		for _, tcpFirst := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/tcp_first_%t", mode, tcpFirst), func(t *testing.T) {
				gameType := roomstate.GameTypeAdventure
				if mode == "competitive" {
					gameType = roomstate.GameTypeCompetitiveNoItem
				}
				s, owner, collector := newRoomPeerUDPTestServerForMode(t, gameType)
				cleanupTestTCPSenders(t, s)
				t.Cleanup(s.roomActors.close)
				t.Cleanup(s.roomReadyTimeouts.close)
				t.Cleanup(s.roomLobbyPushes.close)
				if _, err := s.worldState().SetReady(collector.UIN, true); err != nil {
					t.Fatal(err)
				}
				if _, err := s.worldState().StartMatchWithID(owner.UIN, 8); err != nil {
					t.Fatal(err)
				}
				if err := s.ensureRoomSettlementGate(8); err != nil {
					t.Fatal(err)
				}
				const card = 28085
				s.itemNamesByID = map[uint16]string{card: "通知测试宠物"}
				var competitive *match.CompetitiveBattle
				var adventure *match.AdventureBattle
				if mode == "competitive" {
					var err error
					competitive, err = match.NewCompetitiveBattleWithRuleConfig(8, 11, 1, []match.CompetitiveParticipant{
						{PlayerID: 1, RoleID: 7, TeamID: 1}, {PlayerID: 2, RoleID: 8, TeamID: 1},
					}, match.CompetitiveRuleConfig{
						ConclusionPolicy: match.CompetitiveConclusionClientRule,
						Objective:        match.CompetitiveObjectiveBoss, TeamTopology: match.CompetitiveTeamsCooperative,
						BossID: "sailor", BossEntityIDs: []uint16{30001},
						BossDeathItems: map[uint16]map[uint32]uint32{30001: {card: 1}},
					})
					if err != nil {
						t.Fatal(err)
					}
					s.competitiveBattles = map[uint32]*match.CompetitiveBattle{8: competitive}
					if err := competitive.RecordBossDeathDrops(30001, []uint32{card}); err != nil {
						t.Fatal(err)
					}
					if _, err := competitive.RecordBossDeath(30001); err != nil {
						t.Fatal(err)
					}
				} else {
					adventure = newAdventurePickupTestBattle(t)
					s.battles = map[uint32]*match.AdventureBattle{8: adventure}
					if mode == "contest" {
						s.contestRooms = map[uint16]*contestPlan{owner.RoomID: {}}
					}
				}
				receivers := make([]net.Conn, 0, 2)
				for _, member := range []*connectionSession{owner, collector} {
					member.CurrentGameID = 8
					member.livePlayerID.Store(uint32(member.Profile.PlayerID))
					member.notePacket(testLocalRoutedPacketWithPayload(t, game.HelloCommand, 3, 0xffff, member.RoomID, member.UIN, nil))
					server, receiver := net.Pipe()
					t.Cleanup(func() { receiver.Close(); server.Close() })
					delete(s.liveSessions, member.connection)
					member.connection = server
					s.liveSessions[server] = member
					receivers = append(receivers, receiver)
				}
				pickup := game.PlayerItemEvent{PlayerID: collector.Profile.PlayerID, ClientTime: 100, ItemID: card, PosX: 60, PosY: 80}
				tcp := func(sender *connectionSession, schema uint16) {
					t.Helper()
					body, err := pickup.MarshalNetworkBinary()
					if err != nil {
						t.Fatal(err)
					}
					payload, err := game.MarshalGameEventPayload(sender.UIN, 1, schema, body)
					if err != nil {
						t.Fatal(err)
					}
					packet := testLocalRoutedPacketWithPayload(t, game.GameEventRequestCommand, 3, 0xffff, sender.RoomID, sender.UIN, payload)
					result := s.handleGameEventMessage(ListenerConfig{Response: ResponseConfig{QQTGameEventRelay: true}}, sender, "pet-notice", "local", "remote", packet)
					if !result.handled {
						t.Fatalf("unhandled pickup schema %x: %+v", schema, result)
					}
				}
				// An attempted pickup and a non-arbitrator's confirmation cannot
				// produce an opening notice or consume the actual reward.
				tcp(collector, game.RequestGetItem)
				tcp(collector, game.NotifyPlayerGetItem)
				for index, receiver := range receivers {
					if got := countNativePetNotices(t, receiver, nil, uint16(index+1)); got != 0 {
						t.Fatalf("client %d received %d notices before success", index, got)
					}
				}
				fast := func() {
					packet := adventurePickupTestPackage(1, 8, adventurePickupTestMessage(t, game.NotifyPlayerGetItem, pickup))
					wire := encodeAdventurePickupFastTest(t, owner.UIN, collector.Profile.PlayerID, packet)
					if !s.handleRoomFastPacket(owner, "pet-notice", wire) {
						t.Fatal("fast pickup was not handled")
					}
				}
				confirmedTCP := func() { tcp(owner, game.NotifyPlayerGetItem) }
				first, second := fast, confirmedTCP
				if tcpFirst {
					first, second = confirmedTCP, fast
				}
				first()
				want := gbkChatBytes(t, "打开宠物蛋：获得通知测试宠物×1。")
				for index, receiver := range receivers {
					if got := countNativePetNotices(t, receiver, want, collector.Profile.PlayerID); got != index {
						t.Fatalf("client %d received %d contents notices, want %d", index, got, index)
					}
				}
				second()
				confirmedTCP()
				fast()
				for index, receiver := range receivers {
					if got := countNativePetNotices(t, receiver, want, collector.Profile.PlayerID); got != 0 {
						t.Fatalf("client %d received %d replayed contents notices", index, got)
					}
				}
				if competitive != nil {
					if got := competitive.CollectedBossItemsForSettlement()[pickup.PlayerID][card]; got != 1 {
						t.Fatalf("competitive reward quantity %d", got)
					}
				} else {
					items, err := adventure.CollectedItems(pickup.PlayerID)
					if err != nil || items[card] != 1 {
						t.Fatalf("adventure rewards %v: %v", items, err)
					}
				}
			})
		}
	}
}
