package probe

import (
	"bytes"
	"encoding/binary"
	"io"
	"path/filepath"
	"testing"

	"qqtang/internal/game/petcatalog"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestDesertCamelAdoptionProjectsThreeTalentsGrowthAndCodex(t *testing.T) {
	clientRoot := filepath.Join("..", "..", "..", "deployment", "9yue15", "runtime", "client-patched")
	resources, err := loadServerStaticResources(Config{ClientRoot: clientRoot, Listeners: []ListenerConfig{{Response: ResponseConfig{QQTLoginSuccess: true}}}})
	if err != nil {
		t.Fatal(err)
	}
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "pets.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	session := newChatSession(1_000_001, 1, 1, 0, nil, nil)
	session.Profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(28080, 1)}
	if err := store.Save(t.Context(), session.UIN, session.Profile); err != nil {
		t.Fatal(err)
	}
	server := &Server{playerStore: store, logWriter: io.Discard, itemEffectCatalog: resources.itemEffectCatalog,
		petCardsByItem: resources.petCardsByItem, petSkillBooksByItem: resources.petSkillBooksByItem, petFoodsByItem: resources.petFoodsByItem,
		petCardItemByType: resources.petCardItemByType, petInnateSkillsByType: resources.petInnateSkillsByType, petSkillItemByID: resources.petSkillItemByID, petExperienceTable: resources.petExperienceTable}
	payload := make([]byte, game.HandlePetRequestSize)
	binary.BigEndian.PutUint32(payload[:4], session.UIN)
	binary.BigEndian.PutUint32(payload[8:12], uint32(game.PetEventAdopt))
	copy(payload[16:], "28080")
	packet := testLocalRoutedPacketWithPayload(t, game.HandlePetCommand, 2, 0xffff, 1, session.UIN, payload)
	result := server.handlePetOperationMessage(session, "desert-camel-test", packet)
	response, err := game.InspectLocalPacket(result.response)
	if err != nil || !result.handled || len(response.Payload) < 8 || binary.BigEndian.Uint16(response.Payload[:2]) != uint16(game.HandlePetResultSuccess) {
		t.Fatalf("adoption response %+v, %v", response, err)
	}
	offset := 8 + int(binary.BigEndian.Uint16(response.Payload[6:8]))
	want := []byte{19, 1, 32}
	if binary.BigEndian.Uint32(response.Payload[offset+4:offset+8]) != 25915 || binary.BigEndian.Uint32(response.Payload[offset+34:offset+38]) != 3 || !bytes.Equal(response.Payload[offset+38:], want) {
		t.Fatalf("native pet response omitted a talent: %x", response.Payload)
	}
	pets, err := store.ListPets(t.Context(), session.UIN)
	if err != nil || len(pets) != 1 || pets[0].PetTypeID != 25915 || pets[0].PetLevel != 1 || len(pets[0].Skills) != 0 {
		t.Fatalf("persisted pet %+v, %v", pets, err)
	}
	profile, err := store.Load(t.Context(), session.UIN)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range profile.Inventory {
		if item.ItemID == 28080 && item.NumOfItem != 0 {
			t.Fatal("adopted card was not consumed")
		}
	}
	entries, err := store.ListSPetCodex(t.Context(), session.UIN)
	if err != nil || len(entries) != 11 || !entries[10].Acquired || entries[10].CardItemID != 28080 {
		t.Fatalf("camel missing from persisted S codex: %+v, %v", entries, err)
	}
	catalog, err := petcatalog.Load(clientRoot)
	if err != nil {
		t.Fatal(err)
	}
	for _, definition := range catalog.Definitions {
		if definition.PetTypeID != 25915 {
			continue
		}
		if definition.Level1ResourceID != 100 || definition.Level4ResourceID != 129 || definition.Level7ResourceID != 130 {
			t.Fatalf("invalid growth mapping %+v", definition)
		}
		for _, level := range []uint16{1, 4, 7} {
			pet := pets[0]
			pet.PetLevel = level
			if projected := server.projectPetForClient(pet); !bytes.Equal(projected.Skills, want) {
				t.Fatalf("level %d talents %v", level, projected.Skills)
			}
		}
		return
	}
	t.Fatal("camel species not loaded")
}

func TestDesertCamelTalentsReachRealRewardCalculation(t *testing.T) {
	server := &Server{petCardItemByType: map[uint32]uint16{25915: 28080}}
	for _, test := range []struct {
		target     string
		base, want uint32
		percent    int32
		chance     uint32
	}{{"积分", 1000, 1100, 10, 0}, {"糖币", 1000, 1100, 10, 10}, {"勇气", 1000, 1000, 0, 0}, {"材料", 3, 3, 0, 0}} {
		doubled := 0
		for gameID := uint32(1); gameID <= 10000; gameID++ {
			effect := server.applyPetRewardEffectsForType(&connectionSession{UIN: 1, CurrentGameID: gameID}, []uint16{28080}, 7, 25915, test.target, test.base, 30091)
			want := test.want
			if effect.DoubleApplied {
				doubled++
				want += test.base
			}
			if effect.Percent != test.percent || effect.DoubleChance != test.chance || effect.FinalValue != want {
				t.Fatalf("%s reward %+v, want %d", test.target, effect, want)
			}
		}
		if test.chance == 0 && doubled != 0 {
			t.Fatal("fixed light talent unexpectedly doubled reward")
		}
		if test.chance != 0 && (doubled < 800 || doubled > 1200) {
			t.Fatalf("sugar shines %d/10000, expected about 10%%", doubled)
		}
	}
}
