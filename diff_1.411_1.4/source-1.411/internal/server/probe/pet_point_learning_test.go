package probe

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"path/filepath"
	"reflect"
	"testing"

	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

// The existing point settlement test learns through the application service.
// Exercise the native client request too: its accepted response, inventory
// debit and persisted sparse skill IDs must reach the actual reward reader.
func TestPointSkillBooksLearnViaNativeOperationAndUseStoredSkills(t *testing.T) {
	resources, err := loadServerStaticResources(Config{
		ClientRoot: filepath.Join("..", "..", "..", "deployment", "9yue15", "runtime", "client-patched"),
		Listeners:  []ListenerConfig{{Response: ResponseConfig{QQTLoginSuccess: true}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, family := range []struct {
		name       string
		firstItem  uint16
		firstSkill byte
		chance     bool
	}{
		{"积分加加", 27021, 111, false},
		{"积分多多", 27051, 201, true},
	} {
		t.Run(family.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "players.sqlite")
			store, err := persistence.OpenPlayerStore(path)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = store.Close() })
			session := newChatSession(1_000_001, 1, 1, 0, nil, nil)
			session.Profile.Identity = 0
			session.Profile.Inventory = nil
			for level := uint16(0); level < 10; level++ {
				session.Profile.Inventory = append(session.Profile.Inventory, game.NewPermanentItemInfo(family.firstItem+level, 1))
			}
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
			link := resources.petCardsByItem[28001]
			pet, err := players.GrantPet(t.Context(), session.UIN, link.PetTypeID, link.Name)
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
			var learned []byte
			for level := byte(1); level <= 10; level++ {
				itemID := family.firstItem + uint16(level-1)
				skillID := family.firstSkill + 3*(level-1)
				payload := make([]byte, game.HandlePetRequestSize)
				binary.BigEndian.PutUint32(payload[:4], session.UIN)
				binary.BigEndian.PutUint32(payload[4:8], uint32(level))
				binary.BigEndian.PutUint32(payload[8:12], uint32(game.PetEventLearnSkill))
				binary.BigEndian.PutUint32(payload[12:16], pet.PetID)
				copy(payload[16:], fmt.Sprint(itemID))
				packet := testLocalRoutedPacketWithPayload(t, game.HandlePetCommand, 2, 0xffff, 1, session.UIN, payload)
				result := server.handlePetOperationMessage(session, "point-book-test", packet)
				response, err := game.InspectLocalPacket(result.response)
				if err != nil || !result.handled || len(response.Payload) < 8 || binary.BigEndian.Uint16(response.Payload[:2]) != uint16(game.HandlePetResultSuccess) {
					t.Fatalf("book %d request failed: %v payload=%x", itemID, err, response.Payload)
				}
				learned = append(learned, skillID)
				reasonLength := int(binary.BigEndian.Uint16(response.Payload[6:8]))
				petOffset := 8 + reasonLength
				if len(response.Payload) < petOffset+game.PetInfoWireMinimumSize {
					t.Fatalf("book %d response has no complete pet record: %x", itemID, response.Payload)
				}
				wireSkills := response.Payload[petOffset+game.PetInfoWireMinimumSize:]
				if count := binary.BigEndian.Uint32(response.Payload[petOffset+34 : petOffset+38]); int(count) != len(wireSkills) {
					t.Fatalf("book %d skill count %d does not match wire skills: %x", itemID, count, wireSkills)
				}
				for _, previousSkill := range learned {
					if !bytes.Contains(wireSkills, []byte{previousSkill}) {
						t.Fatalf("book %d sparse skill %d missing from accepted native response: %x", itemID, previousSkill, wireSkills)
					}
				}
				for _, item := range session.Profile.Inventory {
					if item.ItemID == itemID && item.NumOfItem != 0 {
						t.Fatalf("book %d was not consumed", itemID)
					}
				}
				assertLearnedPointBookEffects(t, server, session, family.chance, uint32(level)*3)
			}
			if err := store.Close(); err != nil {
				t.Fatal(err)
			}
			store, err = persistence.OpenPlayerStore(path)
			if err != nil {
				t.Fatal(err)
			}
			server.playerStore, server.playerService = store, nil
			pets, err := store.ListPets(t.Context(), session.UIN)
			if err != nil || len(pets) != 1 || !reflect.DeepEqual(pets[0].Skills, learned) {
				t.Fatalf("reloaded skills=%+v, want %v: %v", pets, learned, err)
			}
			assertLearnedPointBookEffects(t, server, session, family.chance, 30)
		})
	}
}

func assertLearnedPointBookEffects(t *testing.T, server *Server, session *connectionSession, chance bool, total uint32) {
	t.Helper()
	// Reward-roll probes simulate match IDs; restore the caller's mutation context.
	previousGameID := session.CurrentGameID
	defer func() { session.CurrentGameID = previousGameID }()
	rolls := []bool{false}
	if chance {
		rolls = append(rolls, true)
	}
	for _, doubled := range rolls {
		for session.CurrentGameID = 1; session.CurrentGameID <= 10000; session.CurrentGameID++ {
			if !chance || petRewardChanceRoll(session.CurrentGameID, session.UIN, session.Profile.GameInfo.PetID, 200, total, "积分", 0) == doubled {
				break
			}
		}
		if session.CurrentGameID > 10000 {
			t.Fatal("representative chance branch not found")
		}
		effects, _, err := server.applyCompetitiveSessionRewardEffects(session, game.GameResultWin, 200, 0)
		if err != nil {
			t.Fatal(err)
		}
		want := uint32(200)
		if chance {
			if effects.PetDoubleChance != total || effects.PetDoubleApplied != doubled {
				t.Fatalf("learned chance=%d hit=%t, want %d/%t", effects.PetDoubleChance, effects.PetDoubleApplied, total, doubled)
			}
			if doubled {
				want *= 2
			}
		} else {
			if effects.PetPercent != int32(total) {
				t.Fatalf("learned percent=%d, want %d", effects.PetPercent, total)
			}
			want += want * total / 100
		}
		want = server.applyAccountRewardMultipliers(session.Profile, want)
		if effects.FinalPoints != want {
			t.Fatalf("learned reward=%d, want %d", effects.FinalPoints, want)
		}
	}
}
