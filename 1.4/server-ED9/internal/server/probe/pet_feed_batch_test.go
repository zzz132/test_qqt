package probe

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"qqtang/internal/game/petcatalog"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

func TestPetFeedBatchLobbyAndUnreadyRoom(t *testing.T) {
	for _, name := range []string{"lobby", "room"} {
		t.Run(name, func(t *testing.T) {
			server, actor, client, pet := roomPetFeedCommandFixture(t)
			inRoom := name == "room"
			chat := uint16(game.RoomChatCommand)
			if !inRoom {
				if _, err := server.worldState().LeaveRoom(actor.UIN, roomstate.LeaveVoluntary); err != nil {
					t.Fatal(err)
				}
				actor.RoomID, chat = 0, game.SectionChatCommand
			}
			server.petExperienceTable = []uint32{0, 20, 40, 60}
			server.petFoodsByItem[26002] = petcatalog.FoodLink{ItemID: 26002, Complete: true, Effect: petcatalog.FoodEffect{Experience: 20, Loyalty: 400}}
			template := testLocalRoutedPacketWithPayload(t, chat, 3, 0xffff, actor.RoomID, actor.UIN, nil)
			token := fmt.Sprintf("%032x", 401)
			target := fmt.Sprintf("%s %d %d 26002", token, actor.RoomID, pet.PetID)
			request := func(command string, packets int) string {
				t.Helper()
				result, handled := server.handlePlayerFeatureCommand(actor, template, "/qqt room-pet-sync "+command, inRoom)
				if !handled || result.postResponse == nil {
					t.Fatalf("batch command not routed: %s", command)
				}
				if packets == 0 {
					return "" // drop completion after commit
				}
				if err := client.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
					t.Fatal(err)
				}
				reads := readChatPackets(client, packets)
				result.postResponse()
				for i := 0; i < packets; i++ {
					read := <-reads
					if read.err != nil {
						t.Fatal(read.err)
					}
					if i == packets-1 {
						return roomPetRecordFromPacket(t, read.packet)
					}
					packet, err := game.InspectLocalPacket(read.packet)
					want := []uint16{game.PlayerPetsCommand, game.PlayerItemAddNotifyCommand}[i]
					if err != nil || packet.Command != want {
						t.Fatalf("cache must precede receipt: %+v %v", packet, err)
					}
				}
				return ""
			}
			quote := request("batch-quote "+target, 1)
			if !strings.Contains(quote, fmt.Sprintf("|quote|ok|%d|%d|26002|6|3|", actor.RoomID, pet.PetID)) {
				t.Fatalf("effective maximum must be 3 despite stock of 6: %q", quote)
			}
			request("batch-use "+target+" 3", 0)
			if receipt := request("batch-status "+token, 3); !strings.Contains(receipt, "|result|ok|") {
				t.Fatalf("status after lost completion: %s", receipt)
			}
			request("batch-use "+target+" 3", 3)
			if receipt := request("batch-use "+target+" 2", 1); !strings.Contains(receipt, "|result|conflict|") {
				t.Fatalf("changed quantity accepted on original token: %s", receipt)
			}
			next := fmt.Sprintf("%032x %d %d 26002 1", 402, actor.RoomID, pet.PetID)
			if receipt := request("batch-use "+next, 1); !strings.HasSuffix(receipt, "|26002|1|0") || !strings.Contains(receipt, "|result|limit|") {
				t.Fatalf("full pet accepted another unit: %s", receipt)
			}
			if inRoom {
				before := server.roomSignupSnapshot(actor.RoomID)
				if _, err := server.worldState().TransferNextRoomOwner(actor.UIN, before.Signup.Instance, before.Revision); err != nil {
					t.Fatal(err)
				}
				if _, err := server.worldState().SetReady(actor.UIN, true); err != nil {
					t.Fatal(err)
				}
				next = fmt.Sprintf("%032x %d %d 26002 1", 403, actor.RoomID, pet.PetID)
				if receipt := request("batch-use "+next, 1); !strings.Contains(receipt, "|result|context|") {
					t.Fatalf("ready player can use batch: %s", receipt)
				}
			}
			items, _, err := server.playerStore.InventoryItem(t.Context(), actor.UIN, 26002)
			pets, petErr := server.playerStore.ListPets(t.Context(), actor.UIN)
			if err != nil || petErr != nil || items.NumOfItem != 3 || len(pets) != 1 ||
				pets[0].PetExperience != 60 || pets[0].PetLoyalty != 1000 || pets[0].PetLevel != 4 {
				t.Fatalf("batch did not commit exactly once: item=%+v pets=%+v err=%v %v", items, pets, err, petErr)
			}
		})
	}
}
