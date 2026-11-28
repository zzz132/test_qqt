package probe

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"qqtang/internal/game/itemcatalog"
	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/game/shopcatalog"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

// Set QQT_BOSS_TEST_CLIENT_ROOT to test the exact distributed map files.
func TestReportedBossMaterialsThroughRealMapStart(t *testing.T) {
	root := os.Getenv("QQT_BOSS_TEST_CLIENT_ROOT")
	if root == "" {
		root = filepath.Join("..", "..", "..", "runtime", "client-patched")
		if _, err := os.Stat(root); err != nil {
			t.Skip("set QQT_BOSS_TEST_CLIENT_ROOT to the unpacked test client")
		}
	}
	catalog, err := mapdata.LoadCatalog(root)
	if err != nil {
		t.Fatal(err)
	}
	version, registry, err := itemcatalog.LoadItemRegistry(root)
	if err != nil {
		t.Fatal(err)
	}
	_, commodities, err := itemcatalog.LoadCommodityRegistry(root)
	if err != nil {
		t.Fatal(err)
	}
	shop, err := shopcatalog.NewCatalog(version, registry, commodities, shopcatalog.DefaultCommodityLimit)
	if err != nil {
		t.Fatal(err)
	}
	product, found := shop.Lookup(uint32(game.SinglePlayerBossCardItemID))
	if !found || product.ItemID != game.SinglePlayerBossCardItemID || product.SugarPrice != 1 || product.AvailablePeriod != 0 {
		t.Fatalf("distributed Boss card offer = %+v, found=%t", product, found)
	}
	for _, boss := range []struct {
		mapID    uint32
		id       string
		material uint16
		outfits  []uint16
	}{{511, "ghost_griffin", 435, nil}, {906, "christmas_griffin", 403, nil}, {212, "great_nian", 437, []uint16{431, 433}},
		{905, "thief_griffin", 402, nil}, {910, "ghost_griffin", 435, nil},
		{411, "first_mate", 460, nil}, {12, "hook", 453, nil}, {102, "thief_griffin", 402, nil},
		{512, "little_nian", 436, nil}, {701, "rooney", 469, nil}, {702, "cristiano", 464, nil}} {
		for _, scenario := range []string{"single_no_card", "single_collected_card", "single_card", "multi_no_card", "multi_unready", "multi_missing_material", "multi_peer_missing_material", "multi_peer_missing_outfits", "single_missing_outfits"} {
			if strings.HasSuffix(scenario, "missing_outfits") && len(boss.outfits) == 0 {
				continue
			}
			t.Run(fmt.Sprintf("map_%d_%s/%s", boss.mapID, boss.id, scenario), func(t *testing.T) {
				store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = store.Close() })
				server := &Server{mapCatalog: catalog, shopCatalog: shop, playerStore: store, logWriter: io.Discard,
					battles: make(map[uint32]*match.AdventureBattle), competitiveBattles: make(map[uint32]*match.CompetitiveBattle)}
				profile := game.DefaultPlayerProfile()
				profile.GameInfo.RoleID, profile.GameInfo.Point = 7, game.MaxPlayerExperience
				profile.GameInfo.Money = 1
				profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(boss.material, 2)}
				if scenario == "multi_missing_material" {
					profile.Inventory = nil
				}
				if scenario != "single_missing_outfits" {
					for _, id := range boss.outfits {
						profile.Inventory = append(profile.Inventory, game.NewPermanentItemInfo(id, 1))
					}
				}
				if scenario != "single_no_card" && scenario != "single_card" && !strings.HasPrefix(scenario, "multi_") {
					card := game.NewPermanentItemInfo(game.SinglePlayerBossCardItemID, 1)
					if scenario == "single_collected_card" {
						card.ItemStatus = game.ItemStatusCollected
					}
					profile.Inventory = append(profile.Inventory, card)
				}
				owner := &connectionSession{UIN: 1_000_001, Profile: profile}
				if _, err = store.LoadOrCreate(context.Background(), owner.UIN, owner.Profile); err != nil {
					t.Fatal(err)
				}
				if scenario == "single_card" {
					response, _, err := settleShopPurchaseUnderConnectionLock(t, server, owner, game.ShopBuyRequest{
						UIN: owner.UIN, CommodityID: uint32(game.SinglePlayerBossCardItemID),
						DealType: game.ShopDealTypePurchase, PayType: game.ShopPayTypeGameMoney,
					})
					if err != nil || response.ResultID != game.ShopBuyResultSuccess || response.TicketLeft != 0 || owner.Profile.GameInfo.Money != 0 {
						t.Fatalf("1 sugar Boss-card purchase = %+v, err=%v", response, err)
					}
					if !profileOwnsActiveUncollectedItem(owner.Profile, game.SinglePlayerBossCardItemID) {
						t.Fatal("purchased card is not usable for solo Boss admission")
					}
				}
				if err = server.createSessionRoom(owner, 1, byte(roomstate.GameTypeCompetitiveNoItem)); err != nil {
					t.Fatal(err)
				}
				var deputyPackets chan []byte
				if strings.HasPrefix(scenario, "multi_") {
					peer := game.DefaultPlayerProfile()
					peer.PlayerID, peer.GameInfo.RoleID = 2, 8
					peer.Inventory = append([]game.ItemInfo(nil), profile.Inventory...)
					if scenario == "multi_peer_missing_material" {
						peer.Inventory = nil
						for _, id := range boss.outfits {
							peer.Inventory = append(peer.Inventory, game.NewPermanentItemInfo(id, 1))
						}
					}
					if scenario == "multi_peer_missing_outfits" {
						peer.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(boss.material, 2)}
					}
					if _, err = store.LoadOrCreate(context.Background(), 1_000_002, peer); err != nil {
						t.Fatal(err)
					}
					if err = server.worldState().EnterLobby(1_000_002, peer); err != nil {
						t.Fatal(err)
					}
					if _, err = server.worldState().JoinRoom(1_000_002, peer, owner.RoomID, 8, 1); err != nil {
						t.Fatal(err)
					}
					if _, err = server.worldState().SetReady(1_000_002, scenario != "multi_unready"); err != nil {
						t.Fatal(err)
					}
					{
						connection, client := net.Pipe()
						t.Cleanup(func() { connection.Close(); client.Close() })
						deputy := &connectionSession{Profile: peer, connection: connection, remoteAddress: "127.0.0.1:41002"}
						deputy.setUIN(1_000_002)
						deputy.setRoomID(owner.RoomID)
						deputy.worldUIN = deputy.UIN
						deputy.notePacket(testLocalRoutedPacket(t, game.ReadyCommand, 3, 0xffff, owner.RoomID, deputy.UIN))
						server.liveSessions = map[net.Conn]*connectionSession{connection: deputy}
						deputyPackets = make(chan []byte, 2)
						go func() {
							defer close(deputyPackets)
							_ = client.SetReadDeadline(time.Now().Add(3 * time.Second))
							for received := 0; received < 2; {
								prefix := make([]byte, 4)
								if _, err := io.ReadFull(client, prefix); err != nil {
									return
								}
								length := binary.BigEndian.Uint32(prefix)
								if length < 4 || length > 1<<20 {
									return
								}
								packet := make([]byte, length)
								copy(packet, prefix)
								if _, err := io.ReadFull(client, packet[4:]); err != nil {
									return
								}
								inspection, err := game.InspectLocalPacket(packet)
								if err != nil {
									return
								}
								if inspection.Command != game.GameBeginNotifyCommand {
									if inspection.Command != game.GameEventNotifyCommand {
										continue
									}
									event, err := game.ParseNotifyGameEventPayload(inspection.Payload)
									if err != nil || event.Schema != game.CreateNPCBossEvent {
										continue
									}
								} // Football and room refreshes can precede Boss bootstrap.
								deputyPackets <- packet
								received++
							}
						}()
					}
				}
				if _, err = server.worldState().UpdateMatchSettings(sessionWorldUIN(owner), roomstate.MatchSettings{
					Map: roomstate.FixedMapSelection(boss.mapID), GameType: roomstate.GameTypeCompetitiveNoItem,
				}); err != nil {
					t.Fatal(err)
				}
				payload := make([]byte, 8)
				binary.BigEndian.PutUint32(payload[:4], owner.UIN)
				binary.BigEndian.PutUint32(payload[4:], uint32(owner.RoomID))
				request := testLocalRoutedPacketWithPayload(t, game.StartGameCommand, 3, 0xffff, 1, owner.UIN, payload)
				result := server.handleMatchStartMessage(ListenerConfig{Response: ResponseConfig{
					QQTStartGameSuccess: true, QQTGameBegin: true,
				}}, owner, "material-test", "local", "remote", request)
				accepted := scenario == "single_card" || scenario == "multi_no_card"
				if accepted {
					if result.result != "qqt_start_game_success" || len(result.followUp) == 0 || len(result.startFollowUp) == 0 {
						t.Fatalf("qualified %s failed to send GAME_BEGIN/BOSS_INFO: result=%s begin=%d boss=%d", scenario, result.result, len(result.followUp), len(result.startFollowUp))
					}
					if inventoryQuantity(owner.Profile.Inventory, boss.material) != 1 {
						t.Fatal("host material was not consumed exactly once")
					}
					for _, id := range boss.outfits {
						if inventoryQuantity(owner.Profile.Inventory, id) != 1 {
							t.Fatal("Nian outfit was consumed")
						}
					}
					if deputyPackets != nil {
						if result.afterFollowUp == nil || result.afterStartFollowUp == nil {
							t.Fatal("missing peer bootstrap callbacks")
						}
						result.afterFollowUp()
						result.afterStartFollowUp(result.startFollowUp)
						for _, expected := range [][]byte{result.followUp, result.startFollowUp} {
							got, ok := <-deputyPackets
							if !ok {
								t.Fatal("deputy missed GAME_BEGIN or CREATE_PVE_NPC_BOSS")
							}
							actual, err := game.InspectLocalPacket(got)
							if err != nil {
								t.Fatal(err)
							}
							want, err := game.InspectLocalPacket(expected)
							if err != nil {
								t.Fatal(err)
							}
							if actual.EnvelopeUIN != 1_000_002 || actual.Command != want.Command || !bytes.Equal(actual.Payload, want.Payload) {
								t.Fatalf("deputy bootstrap mismatch: command=0x%04x, UIN=%d", actual.Command, actual.EnvelopeUIN)
							}
						}
					}
				} else {
					if result.result != "qqt_start_game_rejected" || len(result.response) == 0 || len(result.followUp) == 0 || len(result.startFollowUp) != 0 {
						t.Fatalf("unqualified %s was not explicitly rejected: %+v", scenario, result)
					}
					wantMaterial := uint32(2)
					if scenario == "multi_missing_material" {
						wantMaterial = 0
					}
					if inventoryQuantity(owner.Profile.Inventory, boss.material) != wantMaterial {
						t.Fatal("rejected attempt consumed material")
					}
					if owner.CurrentGameID != 0 {
						t.Fatal("rejected attempt allocated a game")
					}
				}
				// Verify the durable account inventories as well as the host session:
				// a peer missing materials must leave everyone's original stock intact.
				for _, uin := range []uint32{owner.UIN, 1_000_002} {
					if uin != owner.UIN && !strings.HasPrefix(scenario, "multi_") {
						continue
					}
					stored, err := store.Load(context.Background(), uin)
					if err != nil {
						t.Fatal(err)
					}
					wantMaterial := uint32(2)
					if accepted {
						wantMaterial = 1
					} else if scenario == "multi_missing_material" || (uin != owner.UIN && scenario == "multi_peer_missing_material") {
						wantMaterial = 0
					}
					if got := inventoryQuantity(stored.Inventory, boss.material); got != wantMaterial {
						t.Fatalf("UIN %d durable material=%d, want %d", uin, got, wantMaterial)
					}
					for _, id := range boss.outfits {
						wantOutfit := uint32(1)
						if scenario == "single_missing_outfits" || (uin != owner.UIN && scenario == "multi_peer_missing_outfits") {
							wantOutfit = 0
						}
						if got := inventoryQuantity(stored.Inventory, id); got != wantOutfit {
							t.Fatalf("UIN %d outfit %d=%d, want %d", uin, id, got, wantOutfit)
						}
					}
				}
				if scenario == "single_card" && inventoryQuantity(owner.Profile.Inventory, game.SinglePlayerBossCardItemID) != 1 {
					t.Fatal("Boss card was consumed")
				}
			})
		}
	}
}
