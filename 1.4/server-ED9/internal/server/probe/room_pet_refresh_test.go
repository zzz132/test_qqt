package probe

import (
	"encoding/binary"
	"fmt"
	"net"
	"reflect"
	"strings"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
	"qqtang/internal/server/application"
)

func runPetReadOnlyRefresh(t *testing.T, server *Server, actor *connectionSession, client net.Conn, event game.PetEventID, petID uint32, token string) {
	t.Helper()
	args := []string{"room-pet-sync", "refresh", token, fmt.Sprint(actor.RoomID), fmt.Sprint(event), fmt.Sprint(petID)}
	template := testLocalRoutedPacketWithPayload(t, game.RoomChatCommand, 3, 0xffff, actor.RoomID, actor.UIN, nil)
	result := server.handleRoomPetSyncCommand(actor, template, args, true)
	if result.result != "qqt_room_pet_refresh" || result.postResponse == nil {
		t.Fatal("refresh dispatch", result.result)
	}
	read := readChatPackets(client, 2)
	result.postResponse()
	for i := 0; i < 2; i++ {
		select {
		case packet := <-read:
			if packet.err != nil {
				t.Fatal(packet.err)
			}
			frame, err := game.InspectLocalPacket(packet.packet)
			if err != nil {
				t.Fatal(err)
			}
			if i == 0 {
				pets, err := server.playerStore.ListPets(t.Context(), actor.UIN)
				want, buildErr := game.BuildLocalPlayerPetsRefresh(template, server.projectPetsForClient(pets))
				expected, inspectErr := game.InspectLocalPacket(want)
				if err != nil || buildErr != nil || inspectErr != nil || frame.Command != game.PlayerPetsCommand || !reflect.DeepEqual(frame.Payload, expected.Payload) {
					t.Fatal("ACK preceded fresh authoritative cache", err, buildErr, inspectErr)
				}
			} else {
				want := fmt.Sprintf("QQT_ROOM_PET|3|%d|%d|%s|%d|%d|0|0", actor.UIN, actor.RoomID, token, event, petID)
				if got := roomPetRecordFromPacket(t, packet.packet); got != want {
					t.Fatalf("refresh ACK %q want %q", got, want)
				}
			}
		case <-time.After(3 * time.Second):
			t.Fatal("refresh cache/ACK missing")
		}
	}
}

func TestRoomPetLegacyCommittedFailureRefreshAndFollowingOperations(t *testing.T) {
	server, actor, client, pet := roomPetFeedCommandFixture(t)
	actor.roomPetResultsReady.Store(true)
	repository := &roomPetProjectionFailureRepository{PlayerStore: server.playerStore}
	players, err := application.NewPlayerService(repository, nil)
	if err != nil {
		t.Fatal(err)
	}
	server.playerService = players
	for i := 1; i <= 3; i++ {
		runRoomPetTokenCommand(t, server, actor, client, roomPetTokenCommand(fmt.Sprintf("%032x", i), actor.RoomID, game.PetEventFeed, pet.PetID, 26002), "0")
	}
	request := func(event game.PetEventID) loginServiceResult {
		body := make([]byte, game.HandlePetRequestSize)
		binary.BigEndian.PutUint32(body, actor.UIN)
		binary.BigEndian.PutUint32(body[8:], uint32(event))
		binary.BigEndian.PutUint32(body[12:], pet.PetID)
		packet := testLocalRoutedPacketWithPayload(t, game.HandlePetCommand, 3, 0xffff, actor.RoomID, actor.UIN, body)
		return server.handlePetOperationMessage(actor, "synthetic-pet-chain", packet)
	}
	repository.fail.Store(true)
	result := request(game.PetEventActivate)
	var completion string
	for _, packet := range result.followUps {
		if packet.result == "room_pet_operation_complete_native" {
			completion = roomPetRecordFromPacket(t, packet.data)
		}
	}
	if !strings.HasSuffix(completion, "|2") {
		t.Fatal("did not reach committed-refresh-failed path", completion)
	}
	// The panel may close/reopen; the only following traffic is a read-only
	// refresh with a new query nonce, never another Activate or feeding request.
	before, err := server.playerStore.ListPets(t.Context(), actor.UIN)
	if err != nil || len(before) != 1 || before[0].PetState != game.PetStateActive {
		t.Fatal("activate did not commit", before, err)
	}
	for _, event := range []game.PetEventID{game.PetEventActivate, game.PetEventDeactivate, game.PetEventRelease, game.PetEventRename} {
		runPetReadOnlyRefresh(t, server, actor, client, event, pet.PetID, fmt.Sprintf("%032x", 100+event))
	}
	after, err := server.playerStore.ListPets(t.Context(), actor.UIN)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatal("refresh mutated a pet", after, err)
	}
	for _, event := range []game.PetEventID{game.PetEventDeactivate, game.PetEventActivate, game.PetEventRelease} {
		r := request(event)
		frame, err := game.InspectLocalPacket(r.response)
		if err != nil || binary.BigEndian.Uint16(frame.Payload) != uint16(game.HandlePetResultSuccess) {
			t.Fatal("operation stayed locked after refresh", event, err)
		}
	}
	pets, err := server.playerStore.ListPets(t.Context(), actor.UIN)
	item, _, itemErr := server.playerStore.InventoryItem(t.Context(), actor.UIN, 26002)
	if err != nil || itemErr != nil || len(pets) != 0 || item.NumOfItem != 3 {
		t.Fatal("chain duplicated feeding or lost release", pets, item, err, itemErr)
	}
}

func TestRoomPetReadOnlyRefreshRejectsForgedContextAndArguments(t *testing.T) {
	for _, name := range []string{"bad_token", "wrong_room", "item_event", "zero_pet", "auxiliary", "closed", "changed_uin", "playing", "lobby_route_in_room", "extra_arg"} {
		t.Run(name, func(t *testing.T) {
			server, actor, _, pet := roomPetFeedCommandFixture(t)
			args := []string{"room-pet-sync", "refresh", fmt.Sprintf("%032x", 1), fmt.Sprint(actor.RoomID), "2", fmt.Sprint(pet.PetID)}
			inRoom := true
			switch name {
			case "bad_token":
				args[2] = "../bad"
			case "wrong_room":
				args[3] = "65535"
			case "item_event":
				args[4] = "1"
			case "zero_pet":
				args[5] = "0"
			case "auxiliary":
				actor.auxiliary = true
			case "closed":
				actor.transportClosed.Store(true)
			case "changed_uin":
				actor.UIN++
			case "playing":
				actor.CurrentGameID = 77
			case "lobby_route_in_room":
				inRoom = false
			case "extra_arg":
				args = append(args, "26002")
			}
			result := server.handleRoomPetRefresh(actor, nil, args, inRoom)
			if result.postResponse != nil {
				t.Fatal("forged refresh accepted", result.result)
			}
		})
	}
}
