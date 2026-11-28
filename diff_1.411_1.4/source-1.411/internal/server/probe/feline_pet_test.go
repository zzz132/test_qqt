package probe

import (
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"qqtang/internal/game/petcatalog"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestFelineCardsAdoptPersistAndProjectAllTalents(t *testing.T) {
	root := os.Getenv("QQT_TEST_CLIENT_ROOT")
	if root == "" {
		root = filepath.Join("..", "..", "..", "deployment", "9yue15", "runtime", "client-patched")
		if _, err := os.Stat(root); os.IsNotExist(err) {
			t.Skip("set QQT_TEST_CLIENT_ROOT to run feline adoption integration")
		}
	}
	catalog, err := petcatalog.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	// Native skill slots can differ between otherwise valid client resource
	// sets. Assert the reviewed talent semantics, including percentages.
	skillNames := make(map[byte]string)
	for _, skill := range catalog.Skills {
		if !skill.Learned {
			skillNames[skill.SkillID] = skill.Name
		}
	}
	r, err := loadServerStaticResources(Config{ClientRoot: root, Listeners: []ListenerConfig{{Response: ResponseConfig{QQTLoginSuccess: true}}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		card, typ uint32
		talents   []string
	}{
		{28081, 25916, []string{"糖币之光5%", "亲密闪耀5%"}},
		{28082, 25917, []string{"亲密闪耀7%", "糖币闪耀7%", "积分之光7%"}},
		{28083, 25918, []string{"积分闪耀10%", "勇气闪耀10%", "材料闪耀10%"}},
		{28084, 25919, []string{"积分闪耀7%", "勇气之光7%", "材料闪耀7%"}},
		{28086, 25920, []string{"亲密闪耀10%", "积分之光10%", "糖币闪耀10%"}},
	} {
		t.Run(fmt.Sprint(tc.card), func(t *testing.T) {
			store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "pets.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			session := newChatSession(1000001, 1, 1, 0, nil, nil)
			session.Profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(uint16(tc.card), 1)}
			if err := store.Save(t.Context(), session.UIN, session.Profile); err != nil {
				t.Fatal(err)
			}
			server := &Server{playerStore: store, logWriter: io.Discard, itemEffectCatalog: r.itemEffectCatalog,
				petCardsByItem: r.petCardsByItem, petSkillBooksByItem: r.petSkillBooksByItem, petFoodsByItem: r.petFoodsByItem,
				petCardItemByType: r.petCardItemByType, petInnateSkillsByType: r.petInnateSkillsByType, petSkillItemByID: r.petSkillItemByID, petExperienceTable: r.petExperienceTable}
			payload := make([]byte, game.HandlePetRequestSize)
			binary.BigEndian.PutUint32(payload, session.UIN)
			binary.BigEndian.PutUint32(payload[8:12], uint32(game.PetEventAdopt))
			copy(payload[16:], fmt.Sprint(tc.card))
			packet := testLocalRoutedPacketWithPayload(t, game.HandlePetCommand, 2, 0xffff, 1, session.UIN, payload)
			result := server.handlePetOperationMessage(session, "feline-test", packet)
			response, err := game.InspectLocalPacket(result.response)
			if err != nil || !result.handled || len(response.Payload) < 8 || binary.BigEndian.Uint16(response.Payload[:2]) != uint16(game.HandlePetResultSuccess) {
				t.Fatalf("adoption: %+v %v", response, err)
			}
			pets, err := store.ListPets(t.Context(), session.UIN)
			if err != nil || len(pets) != 1 || pets[0].PetTypeID != tc.typ || pets[0].PetLevel != 1 {
				t.Fatalf("persisted %+v %v", pets, err)
			}
			for _, level := range []uint16{1, 4, 7, 10} {
				p := pets[0]
				p.PetLevel = level
				ids := server.projectPetForClient(p).Skills
				got := make([]string, len(ids))
				for i, id := range ids {
					name, ok := skillNames[id]
					if !ok {
						t.Fatalf("lv%d unknown innate skill ID %d", level, id)
					}
					got[i] = name
				}
				if !reflect.DeepEqual(got, tc.talents) {
					t.Fatalf("lv%d skill IDs=%v talents=%v want=%v", level, ids, got, tc.talents)
				}
			}
			profile, err := store.Load(t.Context(), session.UIN)
			if err != nil {
				t.Fatal(err)
			}
			for _, item := range profile.Inventory {
				if uint32(item.ItemID) == tc.card && item.NumOfItem != 0 {
					t.Fatal("card not consumed")
				}
			}
			if tc.typ == 25920 {
				testStarfleeceGrowth(t, server, session, pets[0], catalog)
			}
			// Innate talents are projected, never persisted as learned skill books.
			if len(pets[0].Skills) != 0 {
				t.Fatal("innate talents polluted learned skills")
			}
		})
	}
}

// Feed through the same packet handler and food definitions used by a local
// client. The original growth table must advance a single persisted pet.
func testStarfleeceGrowth(t *testing.T, server *Server, session *connectionSession, adopted game.PetInfo, catalog petcatalog.Catalog) {
	t.Helper()
	var stages [3]uint32
	for _, def := range catalog.Definitions {
		if def.PetTypeID == adopted.PetTypeID {
			stages = [3]uint32{def.Level1ResourceID, def.Level4ResourceID, def.Level7ResourceID}
			break
		}
	}
	if stages != [3]uint32{100, 139, 140} {
		t.Fatalf("growth mapping: %v", stages)
	}
	thresholds := catalog.ExperienceThresholds
	if len(thresholds) < 7 || adopted.PetExperience != 0 {
		t.Fatalf("bad native growth table %v or new pet %+v", thresholds, adopted)
	}
	maxDose := min(thresholds[4]-thresholds[3], thresholds[6]-thresholds[5])
	var foodID uint16
	var dose uint32
	for id, food := range server.petFoodsByItem {
		if food.Complete && food.Effect.Experience <= maxDose && food.Effect.Experience > dose {
			foodID, dose = id, food.Effect.Experience
		}
	}
	if dose == 0 {
		t.Fatal("no suitable native growth food")
	}
	count := (thresholds[6] + dose - 1) / dose
	if count > 1500 {
		t.Fatalf("unexpected growth food quantity: %d", count)
	}
	store := server.playerStore
	if err := store.SetInventoryItem(t.Context(), session.UIN, game.NewPermanentItemInfo(foodID, count)); err != nil {
		t.Fatal(err)
	}
	payload := make([]byte, game.HandlePetRequestSize)
	binary.BigEndian.PutUint32(payload, session.UIN)
	binary.BigEndian.PutUint32(payload[8:12], uint32(game.PetEventFeed))
	binary.BigEndian.PutUint32(payload[12:16], adopted.PetID)
	copy(payload[16:], fmt.Sprint(foodID))
	for i := uint32(1); i <= count; i++ {
		packet := testLocalRoutedPacketWithPayload(t, game.HandlePetCommand, 2, 0xffff, 1, session.UIN, payload)
		result := server.handlePetOperationMessage(session, "starfleece-growth", packet)
		response, err := game.InspectLocalPacket(result.response)
		if err != nil || !result.handled || len(response.Payload) < 8 || binary.BigEndian.Uint16(response.Payload[:2]) != uint16(game.HandlePetResultSuccess) {
			t.Fatalf("feed %d: %+v %v", i, response, err)
		}
		if i == (thresholds[3]+dose-1)/dose || i == count {
			want := uint16(4)
			if i == count {
				want = 7
			}
			pets, err := store.ListPets(t.Context(), session.UIN)
			if err != nil || len(pets) != 1 || pets[0].PetID != adopted.PetID || pets[0].PetTypeID != adopted.PetTypeID || pets[0].PetLevel != want || pets[0].PetExperience != i*dose {
				t.Fatalf("after %d food, want level %d for same pet: %+v %v", i, want, pets, err)
			}
			t.Logf("pet %d reached level %d after %d food", adopted.PetID, want, i)
		}
	}
	item, _, err := store.InventoryItem(t.Context(), session.UIN, foodID)
	if err != nil || item.NumOfItem != 0 {
		t.Fatalf("food still present after growth: %+v %v", item, err)
	}
}
