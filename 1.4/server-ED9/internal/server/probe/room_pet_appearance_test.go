package probe

import (
	"encoding/binary"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func roomPetRecordFromPacket(t *testing.T, packet []byte) string {
	t.Helper()
	got, err := game.InspectLocalPacket(packet)
	if err != nil || got.Command != game.SectionChatNotifyCommand || len(got.Payload) < 30 {
		t.Fatalf("pet appearance packet: %+v, %v", got, err)
	}
	n := int(binary.BigEndian.Uint16(got.Payload[4:6]))
	if len(got.Payload) < 6+n+24 || binary.BigEndian.Uint32(got.Payload[6+n:10+n]) != 0 || binary.BigEndian.Uint32(got.Payload[10+n:14+n]) != 0x4000 {
		t.Fatal("pet model update did not use reserved server source/identity")
	}
	return string(got.Payload[6 : 6+n])
}

func TestRoomPetAppearanceSwitchRemoveAndPeerDelivery(t *testing.T) {
	server, sessions, clients := newStaffKickRoom(t, 0, 1)
	cleanupTestTCPSenders(t, server)
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "pets.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	server.playerStore = store
	for _, session := range sessions {
		if err := store.Save(t.Context(), session.UIN, session.Profile); err != nil {
			t.Fatal(err)
		}
	}
	actor, peer := sessions[4], sessions[3]
	actor.roomPetAppearanceReady.Store(true)
	actor.roomPetResultsReady.Store(true)
	peer.roomPetAppearanceReady.Store(true)
	first, err := store.GrantPet(t.Context(), actor.UIN, 25001, "first")
	if err != nil {
		t.Fatal(err)
	}
	second, err := store.GrantPet(t.Context(), actor.UIN, 25002, "second")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetPetActive(t.Context(), actor.UIN, first.PetID, true); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		event game.PetEventID
		pet   uint32
		want  string
	}{
		{game.PetEventActivate, second.PetID, fmt.Sprintf("|%d|25002|1", second.PetID)},
		{game.PetEventDeactivate, second.PetID, "|0|0|0"},
		{game.PetEventActivate, first.PetID, fmt.Sprintf("|%d|25001|1", first.PetID)},
		{game.PetEventRelease, first.PetID, "|0|0|0"},
	} {
		payload := make([]byte, game.HandlePetRequestSize)
		binary.BigEndian.PutUint32(payload, actor.UIN)
		binary.BigEndian.PutUint32(payload[8:12], uint32(tc.event))
		binary.BigEndian.PutUint32(payload[12:16], tc.pet)
		packet := testLocalRoutedPacketWithPayload(t, game.HandlePetCommand, 3, 0xffff, actor.RoomID, actor.UIN, payload)
		result := server.handlePetOperationMessage(actor, "pet-model", packet)
		response, err := game.InspectLocalPacket(result.response)
		if err != nil || binary.BigEndian.Uint16(response.Payload[:2]) != 0 {
			t.Fatalf("mutation failed: %+v %v", response, err)
		}
		var own string
		var completion string
		for _, follow := range result.followUps {
			if follow.result == "room_pet_operation_complete_native" {
				completion = roomPetRecordFromPacket(t, follow.data)
			}
			if follow.result == "qqt_room_pet_appearance" {
				own = roomPetRecordFromPacket(t, follow.data)
			}
		}
		if want := fmt.Sprintf("QQT_ROOM_PET|%d|%d|%d|%d|0|0", actor.UIN, actor.RoomID, tc.event, tc.pet); completion != want {
			t.Fatalf("native room completion=%q want=%q", completion, want)
		}
		if !strings.HasSuffix(own, tc.want) || !strings.HasPrefix(own, fmt.Sprintf("QQT_ROOM_PET_APPEARANCE|1|%d|%d|", actor.RoomID, actor.UIN)) {
			t.Fatalf("own appearance = %q, want suffix %q", own, tc.want)
		}
		if result.postResponse == nil {
			t.Fatal("missing peer update")
		}
		read := readChatPacket(clients[3])
		result.postResponse()
		got := <-read
		if got.err != nil {
			t.Fatal(got.err)
		}
		if other := roomPetRecordFromPacket(t, got.packet); other != own {
			t.Fatalf("peer=%q own=%q", other, own)
		}
	}
	// An old client did not opt in and must not see machine records in chat.
	_ = clients[2].SetReadDeadline(time.Now().Add(50 * time.Millisecond))
	if got := <-readChatPacket(clients[2]); got.err == nil {
		t.Fatal("unprepared peer received a private model record")
	}
	// Rejected mutation cannot replace any waiting-room model.
	if _, err := server.worldState().SetReady(peer.UIN, true); err != nil {
		t.Fatal(err)
	}
	pet, err := store.GrantPet(t.Context(), peer.UIN, 25003, "ready")
	if err != nil {
		t.Fatal(err)
	}
	payload := make([]byte, game.HandlePetRequestSize)
	binary.BigEndian.PutUint32(payload, peer.UIN)
	binary.BigEndian.PutUint32(payload[8:12], uint32(game.PetEventActivate))
	binary.BigEndian.PutUint32(payload[12:16], pet.PetID)
	result := server.handlePetOperationMessage(peer, "ready-rejected", testLocalRoutedPacketWithPayload(t, game.HandlePetCommand, 3, 0xffff, peer.RoomID, peer.UIN, payload))
	for _, follow := range result.followUps {
		if follow.result == "qqt_room_pet_appearance" {
			t.Fatal("ready rejection published a model")
		}
	}
	if result.postResponse != nil {
		t.Fatal("ready rejection broadcast a model")
	}
}

func TestRoomPetAppearanceHandshakeIsExplicitAndReadOnly(t *testing.T) {
	server, sessions, clients := newStaffKickRoom(t, 0, 1)
	cleanupTestTCPSenders(t, server)
	actor := sessions[4]
	for _, args := range [][]string{{"room-pet-sync"}, {"room-pet-sync", "carry"}, {"room-pet-sync", "ready", "extra"}} {
		server.handleRoomPetSyncCommand(actor, nil, args, true)
		if actor.roomPetAppearanceReady.Load() {
			t.Fatalf("invalid hello enabled model sync: %v", args)
		}
	}
	server.handleRoomPetSyncCommand(actor, nil, []string{"room-pet-sync", "ready"}, false)
	if actor.roomPetAppearanceReady.Load() {
		t.Fatal("lobby enabled room model updates")
	}
	if !isRoomPetSyncCommand("/qqt room-pet-sync ready") || isRoomPetSyncCommand("/qqt ") || isRoomPetSyncCommand("hello") {
		t.Fatal("sync classifier")
	}
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "pets.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	server.playerStore = store
	for _, session := range sessions {
		if err := store.Save(t.Context(), session.UIN, session.Profile); err != nil {
			t.Fatal(err)
		}
	}
	pet, err := store.GrantPet(t.Context(), actor.UIN, 25001, "hello-pet")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetPetActive(t.Context(), actor.UIN, pet.PetID, true); err != nil {
		t.Fatal(err)
	}
	before, err := store.Load(t.Context(), actor.UIN)
	if err != nil {
		t.Fatal(err)
	}
	result := server.handleRoomPetSyncCommand(actor, nil, []string{"room-pet-sync", "ready"}, true)
	if actor.roomPetResultsReady.Load() {
		t.Fatal("legacy hello enabled new completion route")
	}
	server.handleRoomPetSyncCommand(actor, nil, []string{"room-pet-sync", "ready", "2"}, true)
	if !actor.roomPetResultsReady.Load() {
		t.Fatal("v2 hello did not enable native completion route")
	}
	if !actor.roomPetAppearanceReady.Load() || result.postResponse == nil {
		t.Fatal("valid hello missing")
	}
	read := readChatPackets(clients[4], len(sessions))
	result.postResponse()
	seen := 0
	for range sessions {
		got := <-read
		if got.err != nil {
			t.Fatal(got.err)
		}
		message := roomPetRecordFromPacket(t, got.packet)
		if strings.Contains(message, fmt.Sprintf("|%d|25001|1", pet.PetID)) {
			seen++
		}
	}
	if seen != 1 {
		t.Fatalf("hello failed to rehydrate carried pet: %d", seen)
	}
	after, err := store.Load(t.Context(), actor.UIN)
	if err != nil {
		t.Fatal(err)
	}
	if before.GameInfo.PetID != after.GameInfo.PetID || !reflect.DeepEqual(before.Inventory, after.Inventory) {
		t.Fatal("model bootstrap mutated pet selection or inventory")
	}
}
