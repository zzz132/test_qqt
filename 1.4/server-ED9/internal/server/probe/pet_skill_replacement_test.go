package probe

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"path/filepath"
	"testing"

	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestNativePetBookReplacementRefreshesReplyInventoryAndReward(t *testing.T) {
	resources, err := loadServerStaticResources(Config{
		ClientRoot: filepath.Join("..", "..", "..", "deployment", "9yue15", "runtime", "client-patched"),
		Listeners:  []ListenerConfig{{Response: ResponseConfig{QQTLoginSuccess: true}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	session := newChatSession(1_000_001, 1, 1, 0, nil, nil)
	session.Profile.Identity = 0
	session.Profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(27011, 1), game.NewPermanentItemInfo(27021, 2), game.NewPermanentItemInfo(27022, 1)}
	if err := store.Save(t.Context(), session.UIN, session.Profile); err != nil {
		t.Fatal(err)
	}
	server := &Server{
		playerStore: store, logWriter: io.Discard,
		itemEffectCatalog: resources.itemEffectCatalog, petCardsByItem: resources.petCardsByItem,
		petSkillBooksByItem: resources.petSkillBooksByItem, petFoodsByItem: resources.petFoodsByItem,
		petCardItemByType: resources.petCardItemByType, petInnateSkillsByType: resources.petInnateSkillsByType,
		petSkillItemByID: resources.petSkillItemByID, petExperienceTable: resources.petExperienceTable,
	}
	players, err := server.players()
	if err != nil {
		t.Fatal(err)
	}
	pet, err := players.GrantPet(t.Context(), session.UIN, 25001, "覆盖验证")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := players.SetPetActive(t.Context(), session.UIN, pet.PetID, true); err != nil {
		t.Fatal(err)
	}
	profile, err := store.Load(t.Context(), session.UIN)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SaveProfilesWithPetGrowth(t.Context(), map[uint32]game.PlayerProfile{session.UIN: profile},
		map[uint32]persistence.PetGrowth{session.UIN: {PetID: pet.PetID, Experience: 51410, Thresholds: resources.petExperienceTable}}); err != nil {
		t.Fatal(err)
	}
	session.Profile, err = store.Load(t.Context(), session.UIN)
	if err != nil {
		t.Fatal(err)
	}
	for index, step := range []struct {
		book    uint16
		skills  []byte
		success bool
	}{
		{27011, []byte{81}, true},
		{27022, []byte{81, 114}, true},
		{27021, []byte{111, 114}, true},
		{27021, []byte{111, 114}, false},
	} {
		payload := make([]byte, game.HandlePetRequestSize)
		binary.BigEndian.PutUint32(payload[:4], session.UIN)
		binary.BigEndian.PutUint32(payload[4:8], uint32(index+1))
		binary.BigEndian.PutUint32(payload[8:12], uint32(game.PetEventLearnSkill))
		binary.BigEndian.PutUint32(payload[12:16], pet.PetID)
		copy(payload[16:], fmt.Sprint(step.book))
		packet := testLocalRoutedPacketWithPayload(t, game.HandlePetCommand, 2, 0xffff, 1, session.UIN, payload)
		result := server.handlePetOperationMessage(session, "pet-overwrite-test", packet)
		response, err := game.InspectLocalPacket(result.response)
		if err != nil || !result.handled || len(response.Payload) < 8 {
			t.Fatalf("step=%d invalid response: %v", index, err)
		}
		if accepted := binary.BigEndian.Uint16(response.Payload[:2]) == uint16(game.HandlePetResultSuccess); accepted != step.success {
			t.Fatalf("step=%d accepted=%t want %t", index, accepted, step.success)
		}
		if step.success {
			offset := 8 + int(binary.BigEndian.Uint16(response.Payload[6:8])) + game.PetInfoWireMinimumSize
			if offset > len(response.Payload) || !bytes.Equal(response.Payload[offset:], step.skills) {
				t.Fatalf("step=%d response skills=%x, want %v", index, response.Payload, step.skills)
			}
		}
		stored, err := store.ListPets(t.Context(), session.UIN)
		if err != nil || len(stored) != 1 || !bytes.Equal(stored[0].Skills, step.skills) {
			t.Fatalf("step=%d stored=%+v err=%v", index, stored, err)
		}
	}
	book, found, err := store.InventoryItem(t.Context(), session.UIN, 27021)
	if err != nil || !found || book.NumOfItem != 1 {
		t.Fatalf("new book=%+v found=%t err=%v", book, found, err)
	}
	if session.Profile.GameInfo.PetID != pet.PetID {
		t.Fatal("replacement unequipped the carried pet")
	}
	for _, item := range session.Profile.Inventory {
		if item.ItemID == 27021 && item.NumOfItem != 1 {
			t.Fatalf("session book quantity=%d", item.NumOfItem)
		}
	}
	assertLearnedPointBookEffects(t, server, session, false, 6)
}
