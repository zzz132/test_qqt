package probe

import (
	"io"
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"qqtang/internal/game/itemeffect"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestPetAdditiveFixedPointsCourageMoneyAndOverflow(t *testing.T) {
	for _, target := range []string{"勇气", "糖币", "材料"} {
		for _, doubled := range []bool{false, true} {
			got := finalizePetRewardEffects(petRewardEffects{BaseValue: 100, Percent: 25, CodexBasisPoints: 7500, DoubleApplied: doubled})
			want := uint32(200)
			if doubled {
				want = 300
			}
			if got.FinalValue != want {
				t.Fatalf("%s additive=%+v want=%d", target, got, want)
			}
		}
	}
	points := finalizeCompetitivePointEffects(competitivePointEffects{BasePoints: 100, PetPercent: 25, CodexBasisPoints: 7500, WinMultiplier: 1})
	if points.FinalPoints != 200 {
		t.Fatalf("points compound=%+v", points)
	}
	if got := finalizePetRewardEffects(petRewardEffects{BaseValue: 100, Percent: -100, CodexBasisPoints: 7500, DoubleApplied: true}); got.FinalValue != 0 {
		t.Fatal("pig prohibition restored")
	}
	if got := finalizePetRewardEffects(petRewardEffects{BaseValue: math.MaxUint32, Percent: math.MaxInt32, CodexBasisPoints: math.MaxUint32, DoubleApplied: true}); got.FinalValue != math.MaxUint32 {
		t.Fatal("overflow wrapped", got)
	}
}

func TestPetIntimacyRealActivePetInnateAndLevel10ChanceBook(t *testing.T) {
	resources, err := loadServerStaticResources(Config{ClientRoot: filepath.Join("..", "..", "..", "deployment", "9yue15", "runtime", "client-patched"), Listeners: []ListenerConfig{{Response: ResponseConfig{QQTLoginSuccess: true}}}})
	if err != nil {
		t.Fatal(err)
	}
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	const uin uint32 = 1000501
	profile := game.DefaultPlayerProfile()
	profile.Identity = 0
	profile.Inventory = nil
	if err := store.Save(t.Context(), uin, profile); err != nil {
		t.Fatal(err)
	}
	server := &Server{playerStore: store, logWriter: io.Discard, itemEffectCatalog: resources.itemEffectCatalog, petCardItemByType: resources.petCardItemByType, petSkillItemByID: resources.petSkillItemByID}
	players, err := server.players()
	if err != nil {
		t.Fatal(err)
	}
	pet, err := players.GrantPet(t.Context(), uin, 25005, "黑暗火精灵")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := players.SetPetActive(t.Context(), uin, pet.PetID, true); err != nil {
		t.Fatal(err)
	}
	profile, err = store.Load(t.Context(), uin)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SaveProfilesWithPetGrowth(t.Context(), map[uint32]game.PlayerProfile{uin: profile}, map[uint32]persistence.PetGrowth{uin: {PetID: pet.PetID, Experience: 51410, Thresholds: resources.petExperienceTable}}); err != nil {
		t.Fatal(err)
	}
	var flat, chance uint32
	for _, level := range []byte{10} {
		found := false
		for itemID, book := range resources.petSkillBooksByItem {
			if book.Skill.Level != level {
				continue
			}
			definition, _ := resources.itemEffectCatalog.Lookup(uint32(itemID))
			for _, rule := range definition.Rules {
				wanted := "亲密:chance_double"
				if rule.Kind != itemeffect.KindPetTalent || !strings.HasPrefix(rule.Target, wanted) {
					continue
				}
				if err := store.SetInventoryItem(t.Context(), uin, game.NewPermanentItemInfo(itemID, 1)); err != nil {
					t.Fatal(err)
				}
				if _, err := players.LearnPetSkillFromBook(t.Context(), uin, pet.PetID, book); err != nil {
					t.Fatal(err)
				}
				flat += uint32(rule.Percent)
				chance += uint32(rule.Chance)
				found = true
				break
			}
			if found {
				break
			}
		}
		if !found {
			for id, book := range resources.petSkillBooksByItem {
				if book.Skill.Level == level {
					definition, _ := resources.itemEffectCatalog.Lookup(uint32(id))
					t.Logf("level %d book %d: %+v; rules=%+v", level, id, book.Skill, definition.Rules)
				}
			}
			t.Fatalf("missing actual level-%d intimacy book", level)
		}
	}
	profile, err = store.Load(t.Context(), uin)
	if err != nil {
		t.Fatal(err)
	}
	session := &connectionSession{UIN: uin, CurrentGameID: 71, CurrentStageGameID: 72, Profile: profile}
	hits, misses := 0, 0
	for stage := uint32(1); stage <= 200; stage++ {
		session.CurrentStageGameID = stage
		bonus, err := server.settlementPetIntimacy(session)
		if err != nil || bonus.BasisPoints != int64(5+flat)*100 || bonus.DoubleChance != chance {
			t.Fatalf("innate + learned fixed percent=%+v %v", bonus, err)
		}
		want := petRewardChanceRoll(stage, uin, pet.PetID, 0, chance, "亲密", 0)
		if bonus.DoubleApplied != want {
			t.Fatal("chance divided by five or uses wrong stage ID")
		}
		if want {
			hits++
		} else {
			misses++
		}
		if stage == 1 {
			prepared, err := server.prepareCompetitiveRoomSettlement(session, competitiveSettlementCommit{Result: game.GameResultWin, CodexAt: time.Now()}, 0)
			if err != nil || prepared.petRound.IntimacyEffect != bonus || prepared.petRound.MarriageBase != 3 {
				t.Fatalf("competitive actual snapshot missing: %+v %v", prepared.petRound, err)
			}
		}
	}
	if hits == 0 || misses == 0 {
		t.Fatal("real chance book did not exercise both outcomes", hits, misses)
	}
	if _, err := players.SetPetActive(t.Context(), uin, pet.PetID, false); err != nil {
		t.Fatal(err)
	}
	if bonus, err := server.settlementPetIntimacy(session); err != nil || bonus != (persistence.PetRewardBonus{Captured: true}) {
		t.Fatal("stale session carried an inactive pet", bonus, err)
	}
}
