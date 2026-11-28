package probe

import (
	"fmt"
	"testing"

	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
)

// Exercise both actual TCP ingresses: a raw 0xFAD report and its 0x0065
// gameplay mirror. Compatibility may relax native movement producers, but
// cannot let a secondary award itself an item that still belongs to an NPC.
func TestPickupRewardAuthorityCannotBeDisabledByCompatibility(t *testing.T) {
	for _, compatibility := range []bool{false, true} {
		for _, fast := range []bool{false, true} {
			for _, fromHost := range []bool{false, true} {
				t.Run(fmt.Sprintf("compat_%t/fast_%t/host_%t", compatibility, fast, fromHost), func(t *testing.T) {
					server, host, peer := newRoomPeerUDPTestServer(t)
					server.config.EnableGameplayCompatibilityMode = compatibility
					server.config.AdventureRewards.ItemPickupScore = 7
					if _, err := server.worldState().SetReady(peer.UIN, true); err != nil {
						t.Fatal(err)
					}
					if _, err := server.worldState().StartMatchWithID(host.UIN, 8); err != nil {
						t.Fatal(err)
					}
					host.CurrentGameID, peer.CurrentGameID = 8, 8
					battle := newAdventurePickupTestBattle(t)
					server.battles = map[uint32]*match.AdventureBattle{8: battle}
					sender, target := peer, host
					if fromHost {
						sender, target = host, peer
					}
					item := game.PlayerItemEvent{PlayerID: 2, ClientTime: 100, ItemID: 30058, PosX: 60, PosY: 100}
					message := adventurePickupTestMessage(t, game.NotifyPlayerGetItem, item)
					for attempt := range 2 {
						if fast {
							packet := adventurePickupTestPackage(sender.Profile.PlayerID, 8, message)
							if !fromHost && attempt == 1 {
								// A secondary's claimed package author is not authority.
								packet.PlayerID = host.Profile.PlayerID
							}
							wire := encodeAdventurePickupFastTest(t, sender.UIN, target.Profile.PlayerID, packet)
							if !server.handleRoomFastPacket(sender, "pickup-authority", wire) {
								t.Fatal("rejected item report closed the authenticated connection")
							}
						} else {
							payload, err := game.MarshalGameEventPayload(sender.UIN, 42, game.NotifyPlayerGetItem, message.Data)
							if err != nil {
								t.Fatal(err)
							}
							wire := testLocalRoutedPacketWithPayload(t, game.GameEventRequestCommand, 3, 0xffff, sender.Profile.PlayerID, sender.UIN, payload)
							result := server.handleGameEventMessage(ListenerConfig{Response: ResponseConfig{QQTGameEventRelay: true}}, sender, "pickup-authority", "local", "remote", wire)
							if !fromHost && (len(result.response) != 0 || len(result.followUp) != 0 || len(result.startFollowUp) != 0) {
								t.Fatal("secondary's forged item notification was acknowledged or relayed", result.result)
							}
							if fromHost && len(result.response) == 0 {
								t.Fatal("genuine host confirmation was rejected", result.result)
							}
						}
					}
					want, count := map[uint32]uint32{}, uint32(0)
					if fromHost {
						want[30058], count = 1, 1
					}
					assertAdventurePickupTestItems(t, battle, want, count, count*7)
					if !fromHost {
						// The real host's later confirmation must still award one
						// item, rather than a second copy after the forged claim.
						item.ClientTime = 200
						body, err := item.MarshalNetworkBinary()
						if err != nil {
							t.Fatal(err)
						}
						payload, err := game.MarshalGameEventPayload(host.UIN, 43, game.NotifyPlayerGetItem, body)
						if err != nil {
							t.Fatal(err)
						}
						wire := testLocalRoutedPacketWithPayload(t, game.GameEventRequestCommand, 3, 0xffff, host.Profile.PlayerID, host.UIN, payload)
						for range 2 {
							result := server.handleGameEventMessage(ListenerConfig{Response: ResponseConfig{QQTGameEventRelay: true}}, host, "pickup-authority-real", "local", "remote", wire)
							if len(result.response) == 0 {
								t.Fatal("genuine confirmation after forged claim was rejected", result.result)
							}
						}
						assertAdventurePickupTestItems(t, battle, map[uint32]uint32{30058: 1}, 1, 7)
					}
				})
			}
		}
	}
}

func TestPickupRewardAuthorityUDPRelayKeepsHostOnlyInCompatibility(t *testing.T) {
	for _, compatibility := range []bool{false, true} {
		for _, from := range []int{0, 1} {
			t.Run(fmt.Sprintf("compat_%t/from_%d", compatibility, from+1), func(t *testing.T) {
				f := v2CombatRoom(t, pairRule7Catalog(t), 1001)
				f.server.config.EnableGameplayCompatibilityMode = compatibility
				message := adventurePickupTestMessage(t, game.NotifyPlayerGetItem, game.PlayerItemEvent{PlayerID: 2, ClientTime: 100, ItemID: 1, PosX: 60, PosY: 100})
				f.udp(t, from, message, 77, from == 0)
			})
		}
	}
}
