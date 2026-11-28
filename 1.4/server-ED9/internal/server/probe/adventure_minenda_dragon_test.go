package probe

import (
	"fmt"
	"path/filepath"
	"testing"

	"qqtang/internal/game/contests"
	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/application"
	"qqtang/internal/server/persistence"
)

// Exercise real rule selection, the native inventory codec, authenticated fast
// pickup handling and SQLite settlement. This is a protocol fixture, not a
// claim that a rendered client completed the adventure.
func TestMinendaDragonNativePickupAndDurableSettlement(t *testing.T) {
	rules, err := mapdata.LoadAdventureRules(filepath.Join("..", "..", "..", "configs", "adventure-rules.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, contest := range []bool{false, true} {
		for _, party := range []struct{ humans, winner int }{{1, 1}, {2, 1}, {2, 2}} {
			t.Run(fmt.Sprintf("contest=%v/humans=%d/winner=%d", contest, party.humans, party.winner), func(t *testing.T) {
				s, owner, peer := newRoomPeerUDPTestServer(t)
				cleanupTestTCPSenders(t, s)
				s.adventureRules = rules
				if contest {
					s.contestRooms = map[uint16]*contestPlan{owner.RoomID: {UIN: owner.UIN, Kind: contests.Speedrun, MapID: 1611}}
				}
				if _, err := s.worldState().SetReady(peer.UIN, true); err != nil {
					t.Fatal(err)
				}
				if _, err := s.worldState().StartMatchWithID(owner.UIN, 8); err != nil {
					t.Fatal(err)
				}
				owner.CurrentGameID, peer.CurrentGameID = 8, 8
				stage, ok := s.adventureStageRuleForSession(owner, 1611)
				if !ok {
					t.Fatal("missing production stage")
				}
				group, _ := stage.NPCDropGroup(30060)
				wantChance := byte(1)
				if contest {
					wantChance = 2
				}
				if group.PetDrop == nil || group.PetDrop.ChancePercent != wantChance {
					t.Fatal("wrong session drop policy")
				}
				var seed uint32
				for seed = 1; seed < 100000; seed++ {
					items := stage.SelectNPCDropInventory(group, seed)
					if len(items) == 1 && items[0].ItemID == 28041 {
						break
					}
				}
				if seed == 100000 {
					t.Fatal("no successful real seed")
				}
				wire, err := adventurePVEBossData(stage, seed).MarshalNetworkBinary()
				if err != nil {
					t.Fatal(err)
				}
				data, err := game.ParseCreatePVENPCBossNetwork(wire)
				if err != nil {
					t.Fatal(err)
				}
				cards := 0
				for _, npc := range data.Bosses {
					for _, item := range npc.NormalItems {
						if item.ItemID == 28041 {
							if npc.BossID != 30060 || item.ItemCount != 1 || len(npc.NormalItems) != 1 {
								t.Fatal("card was mixed, duplicated or assigned to another NPC")
							}
							cards++
						}
					}
				}
				if cards != 1 {
					t.Fatalf("native card count %d", cards)
				}
				members := []*connectionSession{owner, peer}[:party.humans]
				var participants []match.AdventureParticipant
				store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { store.Close() })
				for _, member := range members {
					member.Profile.Inventory = nil
					if err := store.Save(t.Context(), member.UIN, member.Profile); err != nil {
						t.Fatal(err)
					}
					participants = append(participants, match.AdventureParticipant{UIN: member.UIN, PlayerID: member.Profile.PlayerID, TeamID: 1})
				}
				battle, err := match.NewAdventureBattleWithStage(8, 1611, seed, stage.ExpectedNPCDeaths, owner.Profile.PlayerID, participants)
				if err != nil {
					t.Fatal(err)
				}
				s.battles = map[uint32]*match.AdventureBattle{8: battle}
				winner := members[party.winner-1]
				pickup := game.PlayerItemEvent{PlayerID: winner.Profile.PlayerID, ClientTime: 100, ItemID: 28041, PosX: 60, PosY: 80}
				packet := adventurePickupTestPackage(owner.Profile.PlayerID, 8, adventurePickupTestMessage(t, game.NotifyPlayerGetItem, pickup))
				fast := encodeAdventurePickupFastTest(t, owner.UIN, peer.Profile.PlayerID, packet)
				for range 2 {
					if !s.handleRoomFastPacket(owner, "minenda-dragon", fast) {
						t.Fatal("authenticated pickup rejected")
					}
				}
				if fresh, err := battle.RecordPlayerItemPickup(match.AdventureItemPickup{PlayerID: pickup.PlayerID, ClientTime: pickup.ClientTime, ItemID: pickup.ItemID, PosX: pickup.PosX, PosY: pickup.PosY}, 0); err != nil || fresh {
					t.Fatalf("reliable copy not deduplicated: fresh=%v err=%v", fresh, err)
				}
				service, err := application.NewPlayerService(store, nil)
				if err != nil {
					t.Fatal(err)
				}
				var requests []application.AdventureSettlementRequest
				for _, member := range members {
					items, err := battle.CollectedItems(member.Profile.PlayerID)
					if err != nil {
						t.Fatal(err)
					}
					requests = append(requests, application.AdventureSettlementRequest{UIN: member.UIN, Settlement: application.AdventureSettlement{
						Result: game.GameResultWin, CollectedItems: items, PetRound: application.PetRoundSettlement{GameID: 8, RewardEventID: 8},
					}})
				}
				for range 2 {
					if _, err := service.ApplyAdventureSettlements(t.Context(), requests); err != nil {
						t.Fatal(err)
					}
				}
				for _, member := range members {
					item, found, err := store.InventoryItem(t.Context(), member.UIN, 28041)
					if err != nil || found != (member == winner) || found && (item.NumOfItem != 1 || item.AvailPeriod != game.LocalPermanentAvailablePeriod) {
						t.Fatalf("account %d wrong card ownership: %+v found=%v err=%v", member.UIN, item, found, err)
					}
				}
			})
		}
	}
}
