package probe

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"qqtang/internal/game/activities"
	"qqtang/internal/game/itemcatalog"
	"qqtang/internal/game/itemeffect"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
	"testing"
)

func TestFelineActivePetRewardTargets(t *testing.T) {
	root := os.Getenv("QQT_TEST_CLIENT_ROOT")
	if root == "" {
		t.Skip("set QQT_TEST_CLIENT_ROOT for installed feline reward integration")
	}
	resources, err := loadServerStaticResources(Config{ClientRoot: root, Listeners: []ListenerConfig{{Response: ResponseConfig{QQTLoginSuccess: true}}}})
	if err != nil {
		t.Fatal(err)
	}
	targets := []string{"积分", "勇气", "糖币", "材料", "亲密"}
	for _, tc := range []struct {
		card    uint16
		typ     uint32
		percent [5]int32
		chance  [5]uint32
	}{
		{28081, 25916, [5]int32{0, 0, 5, 0, 0}, [5]uint32{0, 0, 0, 0, 5}},
		{28082, 25917, [5]int32{7, 0, 0, 0, 0}, [5]uint32{0, 0, 7, 0, 7}},
		{28083, 25918, [5]int32{}, [5]uint32{10, 10, 0, 10, 0}},
		{28084, 25919, [5]int32{0, 7, 0, 0, 0}, [5]uint32{7, 0, 0, 7, 0}},
		{28086, 25920, [5]int32{10, 0, 0, 0, 0}, [5]uint32{0, 0, 10, 0, 10}},
	} {
		t.Run(fmt.Sprint(tc.card), func(t *testing.T) {
			store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "pets.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			const uin uint32 = 1000001
			profile := game.DefaultPlayerProfile()
			profile.Inventory = nil
			profile.Identity = 0
			if err = store.Save(t.Context(), uin, profile); err != nil {
				t.Fatal(err)
			}
			pet, err := store.GrantPet(t.Context(), uin, tc.typ, resources.petCardsByItem[tc.card].Name)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = store.SetPetActive(t.Context(), uin, pet.PetID, true); err != nil {
				t.Fatal(err)
			}
			profile, err = store.Load(t.Context(), uin)
			if err != nil {
				t.Fatal(err)
			}
			server := &Server{playerStore: store, logWriter: io.Discard, itemEffectCatalog: resources.itemEffectCatalog, petCardItemByType: resources.petCardItemByType, petSkillItemByID: resources.petSkillItemByID}
			session := &connectionSession{UIN: uin, Profile: profile}
			items, id, typ, err := server.carriedPetEffectItemIDs(session)
			if err != nil || id != pet.PetID || typ != tc.typ {
				t.Fatalf("carried pet %d/%d %v", id, typ, err)
			}
			for i, target := range targets {
				hits := 0
				for round := uint32(1); round <= 10000; round++ {
					session.CurrentGameID = round
					got := server.applyPetRewardEffectsForType(session, items, id, typ, target, 1000, 30091)
					want := uint32(1000 + 10*tc.percent[i])
					if got.DoubleApplied {
						want += 1000
						hits++
					}
					if got.Percent != tc.percent[i] || got.DoubleChance != tc.chance[i] || got.FinalValue != want {
						t.Fatalf("%s %+v want %d", target, got, want)
					}
				}
				if tc.chance[i] == 0 && hits != 0 || tc.chance[i] > 0 && (hits < int(tc.chance[i])*100-200 || hits > int(tc.chance[i])*100+200) {
					t.Fatalf("%s procs=%d/10000 expected %d%%", target, hits, tc.chance[i])
				}
				t.Logf("%s fixed=%d%% chance=%d%% hits=%d/10000", target, tc.percent[i], tc.chance[i], hits)
			}
			hits := 0
			for stage := uint32(1); stage <= 200; stage++ {
				session.CurrentStageGameID = stage
				bonus, err := server.settlementPetIntimacy(session)
				if err != nil || bonus.BasisPoints != int64(tc.percent[4])*100 || bonus.DoubleChance != tc.chance[4] {
					t.Fatalf("intimacy capture %+v %v", bonus, err)
				}
				if bonus.DoubleApplied {
					hits++
				}
			}
			if tc.chance[4] > 0 && (hits == 0 || hits == 200) {
				t.Fatalf("intimacy did not exercise hits and misses: %d", hits)
			}
			if _, err = store.SetPetActive(t.Context(), uin, pet.PetID, false); err != nil {
				t.Fatal(err)
			}
			// The session intentionally still names the formerly active pet.
			_, id, _, err = server.carriedPetEffectItemIDs(session)
			if err != nil || id != 0 {
				t.Fatalf("uncarried pet still contributes %d %v", id, err)
			}
		})
	}
}

func TestActivityMaterialsIgnoreGuaranteedPetDouble(t *testing.T) {
	for _, tc := range []struct {
		boss, source string
		item         uint16
	}{
		{"", activities.SourceCompetitive, activities.CandyID},
		{"ghost_griffin", activities.SourceBossHigh, activities.GiftBoxID},
	} {
		t.Run(tc.source, func(t *testing.T) {
			f := newActivityProbeFixture(t, tc.boss)
			store := f.server.playerStore
			pet, err := store.GrantPet(t.Context(), f.owner.UIN, 25918, "霜月猫爵")
			if err != nil {
				t.Fatal(err)
			}
			if _, err = store.SetPetActive(t.Context(), f.owner.UIN, pet.PetID, true); err != nil {
				t.Fatal(err)
			}
			if err = store.SetInventoryItem(t.Context(), f.owner.UIN, game.NewPermanentItemInfo(27071, 1)); err != nil {
				t.Fatal(err)
			}
			if _, _, err = store.LearnPetSkillFromInventory(t.Context(), f.owner.UIN, pet.PetID, 27071, 51, 1); err != nil {
				t.Fatal(err)
			}
			f.owner.Profile, err = store.Load(t.Context(), f.owner.UIN)
			if err != nil {
				t.Fatal(err)
			}
			f.server.petCardItemByType = map[uint32]uint16{25918: 28083}
			f.server.petSkillItemByID = map[byte]uint16{51: 27071}
			// Force an ordinary material proc to prove that event exclusion, rather
			// than a lucky miss, is what keeps the activity pickup quantity fixed.
			f.server.itemEffectCatalog = itemeffect.NewCatalog(itemeffect.Discover([]itemcatalog.Entry{{ID: 27071, Kind: "pet-skill-book", Description: "有100%的概率使得获得的材料翻倍。"}}))
			items, id, typ, err := f.server.carriedPetEffectItemIDs(f.owner)
			if err != nil {
				t.Fatal(err)
			}
			control := f.server.applyPetRewardEffectsForType(f.owner, items, id, typ, "材料", 1, 30091)
			if !control.DoubleApplied || control.FinalValue != 2 {
				t.Fatalf("ordinary material control %+v", control)
			}
			drops := f.drop(t, tc.source)
			if len(drops) != 2 {
				t.Fatalf("drops=%d", len(drops))
			}
			for i, item := range drops {
				if err = f.pickup(t, f.owner, item, fmt.Sprintf("fixed-%d", i)); err != nil {
					t.Fatal(err)
				}
			}
			state := f.state(t, f.owner)
			if state.Inventory[tc.item] != 2 || state.DailyCounts["drop:"+tc.source] != 2 {
				t.Fatalf("activity materials were boosted: %+v", state)
			}
		})
	}
}
