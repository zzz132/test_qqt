package probe

import (
	"testing"
	"time"

	"qqtang/internal/game/itemcatalog"
	"qqtang/internal/game/itemeffect"
	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/application"
)

func TestPetRewardGroupRealLearnedSkillCodexAcrossCompetitiveBranches(t *testing.T) {
	server, actor, _ := newCompetitiveBaseAllowanceFixture(t)
	server.petCardItemByType = map[uint32]uint16{25023: 28034}
	pet, err := server.playerStore.GrantPet(t.Context(), actor.UIN, 25023, "丘比特")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = server.playerStore.SetPetActive(t.Context(), actor.UIN, pet.PetID, true); err != nil {
		t.Fatal(err)
	}
	if err = server.playerStore.SetInventoryItem(t.Context(), actor.UIN, game.NewPermanentItemInfo(27021, 1)); err != nil {
		t.Fatal(err)
	}
	if _, _, err = server.playerStore.LearnPetSkillFromInventory(t.Context(), actor.UIN, pet.PetID, 27021, 111, 1); err != nil {
		t.Fatal(err)
	}
	releaseCodexProbePetAt(t, server.playerStore, actor.UIN, 25909, time.Date(2026, 10, 25, 4, 0, 0, 0, time.UTC)) // points +5%, next-day activation
	actor.Profile, err = server.playerStore.Load(t.Context(), actor.UIN)
	if err != nil {
		t.Fatal(err)
	}
	actor.SelectedRoleID = 7
	worn := game.NewPermanentItemInfo(3913, 1)
	worn.ItemStatus, worn.ItemRoleID = game.ItemStatusActive, 7
	actor.Profile.Inventory = append(actor.Profile.Inventory, worn)
	if err = server.playerStore.Save(t.Context(), actor.UIN, actor.Profile); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 10, 26, 4, 0, 0, 0, time.UTC)
	for _, tc := range []struct{ base, fixedLegacy, procLegacy, fixedWorkbook, procWorkbook uint32 }{
		// Cosmetic 3913 adds zero; innate7 + learned3 + codex5 remain.
		{1, 1, 2, 10, 13},
		{53, 60, 120, 189, 372},
		{103, 118, 236, 362, 717},
	} {
		for _, proc := range []bool{false, true} {
			// Freeze the historical roll input: original base, before equipment,
			// codex, the daily allowance or any external multiplier.
			for actor.CurrentGameID = 1; actor.CurrentGameID <= 10000; actor.CurrentGameID++ {
				if petRewardChanceRoll(actor.CurrentGameID, actor.UIN, pet.PetID, tc.base, 7, "积分", 0) == proc {
					break
				}
			}
			if actor.CurrentGameID > 10000 {
				t.Fatal("missing representative original-seed proc")
			}
			settlement := competitiveSettlementCommit{CodexAt: at, Result: game.GameResultWin, Points: tc.base, MoneyReward: 100, SceneExperience: 7}
			legacy, money, err := server.competitiveSettlementRewardEffectsAtElapsed(actor, settlement, 60000, false)
			if err != nil {
				t.Fatal(err)
			}
			// Formal26dd: floor the combined fixed bonuses, then the independent proc.
			wantPet := tc.fixedLegacy
			if proc {
				wantPet = tc.procLegacy
			}
			if legacy.PetPercent != 10 || legacy.PetDoubleChance != 7 || legacy.PetDoubleApplied != proc || legacy.CodexBasisPoints != 500 || legacy.EquipmentPercent != 0 || legacy.FinalPoints != competitiveAccountExperience(actor.Profile, wantPet, false, 1, at) || money.FinalValue != 105 || legacy.ScenePoints != 7 {
				t.Fatalf("legacy innate+learned+codex proc=%t: %+v money=%+v", proc, legacy, money)
			}
			settlement.WorkbookExperience = &workbookExperiencePolicy{GlobalNumerator: 600, Humans: 2}
			workbook, _, err := server.competitiveSettlementRewardEffectsAtElapsed(actor, settlement, 60000, false)
			if err != nil {
				t.Fatal(err)
			}
			// Workbook: base*(1+.07+.03+.05)*(proc?2:1)*3+7; cosmetic adds zero.
			want := tc.fixedWorkbook
			if proc {
				want = tc.procWorkbook
			}
			if workbook.WorkbookReward == nil || workbook.FinalPoints != want || workbook.PetDoubleApplied != proc {
				t.Fatalf("workbook proc=%t got%+v want%d", proc, workbook, want)
			}
			settlement.WorkbookExperience = nil
			settlement.BossRound = true
			settlement.BossExperience = &bossExperiencePolicy{Snapshot: match.CompetitiveExperiencePolicySnapshot{
				At: at, InitialHumans: 2, BossMultiplierHundredths: 100,
			}}
			boss, _, err := server.competitiveSettlementRewardEffectsAtElapsed(actor, settlement, 60000, false)
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("base=%d equip0 pet(7+3+5) proc=%t legacy=%d workbook=%d Boss=%d", tc.base, proc, legacy.FinalPoints, workbook.FinalPoints, boss.FinalPoints)
			if boss.FinalPoints != competitiveAccountExperience(actor.Profile, wantPet, false, 1, at) || boss.PetDoubleApplied != proc || boss.ScenePoints != 7 {
				t.Fatalf("Boss pet grouping proc=%t got%+v", proc, boss)
			}
		}
	}
}

func TestPetRewardGroupCompetitiveFormalSharesOriginalBase(t *testing.T) {
	// Formal competitive fixed bonuses share B=1: E50%+P50% gives2,
	// and its independent triggered double gives4; adventure stays033.
	for _, proc := range []bool{false, true} {
		got := finalizeCompetitivePointEffects(competitivePointEffects{BasePoints: 1, EquipmentPercent: 50, PetPercent: 50, PetDoubleApplied: proc, WinMultiplier: 1})
		want := uint32(2)
		if proc {
			want = 4
		}
		if got.FinalPoints != want {
			t.Fatalf("legacy tiny group floor proc=%t got%d want%d", proc, got.FinalPoints, want)
		}
	}
	for _, proc := range []bool{false, true} {
		effects := finalizeCompetitivePointEffects(competitivePointEffects{
			BasePoints: 100, EquipmentPercent: 20, PetPercent: 50,
			CodexBasisPoints: 5000, PetDoubleApplied: proc, WinMultiplier: 1,
		})
		want := uint32(220)
		if proc {
			want = 440
		}
		if effects.FinalPoints != want {
			t.Fatalf("formal additive fixed bonuses proc=%v got%d want%d", proc, effects.FinalPoints, want)
		}
	}
	for _, proc := range []bool{false, true} {
		effects := finalizePetRewardEffects(petRewardEffects{BaseValue: 100, Percent: 50, CodexBasisPoints: 5000, DoubleApplied: proc})
		want := uint32(600)
		if proc {
			want = 900
		}
		if effects.FinalValue*3 != want {
			t.Fatalf("literal pet+skill+codex x3 got%d want%d", effects.FinalValue*3, want)
		}
	}
}

func TestPetRewardGroupAdventureRealPetAndActivatedCodex(t *testing.T) {
	server, sessions, _, _ := adventurePenaltyParty(t, 1)
	actor := sessions[0]
	actor.Profile.Identity, actor.Profile.Inventory = 0, nil
	actor.Profile.GameInfo.ExtPoint = application.AdventureProgressionBonusLimit
	actor.SelectedRoleID = 7
	worn := game.NewPermanentItemInfo(3939, 1)
	worn.ItemStatus, worn.ItemRoleID = game.ItemStatusActive, 7
	actor.Profile.Inventory = []game.ItemInfo{worn}
	if err := server.playerStore.Save(t.Context(), actor.UIN, actor.Profile); err != nil {
		t.Fatal(err)
	}
	server.itemEffectCatalog = itemeffect.NewCatalog(itemeffect.Discover([]itemcatalog.Entry{
		{ID: 3939, RegistryCategory: "npack", Description: "所获勇气增加20%"},
	}))
	server.petCardItemByType = map[uint32]uint16{25904: 28052}
	pet, err := server.playerStore.GrantPet(t.Context(), actor.UIN, 25904, "海豚")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := server.playerStore.SetPetActive(t.Context(), actor.UIN, pet.PetID, true); err != nil {
		t.Fatal(err)
	}
	releaseCodexProbePetAt(t, server.playerStore, actor.UIN, 25906, time.Date(2026, 10, 25, 4, 0, 0, 0, time.UTC))
	actor.Profile, err = server.playerStore.Load(t.Context(), actor.UIN)
	if err != nil {
		t.Fatal(err)
	}
	for _, proc := range []bool{false, true} {
		for actor.CurrentGameID = 1; actor.CurrentGameID <= 10000; actor.CurrentGameID++ {
			if petRewardChanceRoll(actor.CurrentGameID, actor.UIN, pet.PetID, 10001, 10, "勇气", 0) == proc {
				break
			}
		}
		if actor.CurrentGameID > 10000 {
			t.Fatal("missing representative cosmetic-neutral chance seed")
		}
		data := game.GameOverData{CodexAt: time.Date(2026, 10, 26, 4, 0, 0, 0, time.UTC), GameMode: game.SettlementGameModeAdventure,
			Results: []game.GameResultData{restoredAdventureResult(actor.Profile.PlayerID, 10001)}}
		server.applyAdventurePetCourageBonus(&data, sessions)
		want := uint32(11501) // floor(10001 * (1 + innate10% + codex5%)).
		if proc {
			want = 21502 // Proc adds the unchanged base 10001 once.
		}
		if got := data.Results[0].TotalFieldScore(); got != want {
			t.Fatalf("cosmetic-neutral base10001 x pet(10+5+[100])%% proc%t got%d want%d", proc, got, want)
		}
	}
}
