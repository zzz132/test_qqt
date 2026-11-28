package probe

import (
	"bytes"
	"encoding/binary"
	"io"
	"path/filepath"
	"testing"

	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestHellfireCardAdoptionReturnsThreeReviewedTalentsAndPersistsCodex(t *testing.T) {
	resources, err := loadServerStaticResources(Config{ClientRoot: filepath.Join("..", "..", "..", "deployment", "9yue15", "runtime", "client-patched"), Listeners: []ListenerConfig{{Response: ResponseConfig{QQTLoginSuccess: true}}}})
	if err != nil {
		t.Fatal(err)
	}
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "pets.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	session := newChatSession(1_000_001, 1, 1, 0, nil, nil)
	session.Profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(28079, 1)}
	if err := store.Save(t.Context(), session.UIN, session.Profile); err != nil {
		t.Fatal(err)
	}
	server := &Server{playerStore: store, logWriter: io.Discard, itemEffectCatalog: resources.itemEffectCatalog,
		petCardsByItem: resources.petCardsByItem, petSkillBooksByItem: resources.petSkillBooksByItem, petFoodsByItem: resources.petFoodsByItem,
		petCardItemByType: resources.petCardItemByType, petInnateSkillsByType: resources.petInnateSkillsByType, petSkillItemByID: resources.petSkillItemByID, petExperienceTable: resources.petExperienceTable}
	payload := make([]byte, game.HandlePetRequestSize)
	binary.BigEndian.PutUint32(payload[:4], session.UIN)
	binary.BigEndian.PutUint32(payload[8:12], uint32(game.PetEventAdopt))
	copy(payload[16:], "28079")
	packet := testLocalRoutedPacketWithPayload(t, game.HandlePetCommand, 2, 0xffff, 1, session.UIN, payload)
	result := server.handlePetOperationMessage(session, "hellfire-test", packet)
	response, err := game.InspectLocalPacket(result.response)
	if err != nil || !result.handled || len(response.Payload) < 8 || binary.BigEndian.Uint16(response.Payload[:2]) != uint16(game.HandlePetResultSuccess) {
		t.Fatalf("adoption response %+v, %v", response, err)
	}
	offset := 8 + int(binary.BigEndian.Uint16(response.Payload[6:8]))
	want := []byte{32, 10, 15}
	if binary.BigEndian.Uint32(response.Payload[offset+4:offset+8]) != 25914 || binary.BigEndian.Uint32(response.Payload[offset+34:offset+38]) != 3 || !bytes.Equal(response.Payload[offset+38:], want) {
		t.Fatalf("native pet response omitted a talent: %x", response.Payload)
	}
	pets, err := store.ListPets(t.Context(), session.UIN)
	if err != nil || len(pets) != 1 || pets[0].PetTypeID != 25914 || pets[0].PetLevel != 1 || len(pets[0].Skills) != 0 {
		t.Fatalf("persisted pet %+v, %v", pets, err)
	}
	profile, err := store.Load(t.Context(), session.UIN)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range profile.Inventory {
		if item.ItemID == 28079 && item.NumOfItem != 0 {
			t.Fatal("adopted card was not consumed")
		}
	}
	entries, err := store.ListSPetCodex(t.Context(), session.UIN)
	if err != nil || len(entries) != 11 || !entries[9].Acquired || entries[9].CardItemID != 28079 {
		t.Fatalf("new S pet missing from codex: %+v, %v", entries, err)
	}
	// Growth uses the existing feed/room-time progression. The client shares
	// its original 1–3 level form, then selects the authored growth/adult art.
	for _, level := range []uint16{1, 4, 7} {
		pet := pets[0]
		pet.PetLevel = level
		if projected := server.projectPetForClient(pet); !bytes.Equal(projected.Skills, want) {
			t.Fatalf("level %d talents %v", level, projected.Skills)
		}
	}
}
