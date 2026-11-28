package probe

import (
	"fmt"
	"math"
	"reflect"
	"testing"
	"time"

	"qqtang/internal/game/match"
	"qqtang/internal/game/petplan"
	"qqtang/internal/protocol/game"
)

func TestCompetitiveFormalCandidateFixedBonusesAndIndependentProc(t *testing.T) {
	// Literal 26dd formal oracle: floor(B*(1+E+P+C)), then win,
	// then the separately triggered double; not the033 pet-group proc.
	for _, tc := range []struct {
		name                                 string
		base, equip, codex, win, fixed, proc uint32
		pet                                  int32
	}{
		{"ordinary", 100, 10, 5000, 1, 180, 360, 20},
		{"tiny-floor", 1, 50, 0, 1, 2, 4, 50},
		{"remainder53", 53, 7, 500, 1, 64, 128, 10},
		{"remainder103", 103, 7, 500, 1, 125, 250, 10},
		{"win-after-floor", 53, 7, 500, 3, 192, 384, 10},
		{"saturation", math.MaxUint32, 100, 5000, 3, math.MaxUint32, math.MaxUint32, 100},
	} {
		for _, proc := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s_proc%t", tc.name, proc), func(t *testing.T) {
				got := finalizeCompetitivePointEffects(competitivePointEffects{BasePoints: tc.base, EquipmentPercent: tc.equip, PetPercent: tc.pet, CodexBasisPoints: tc.codex, WinMultiplier: tc.win, PetDoubleApplied: proc})
				want := tc.fixed
				if proc {
					want = tc.proc
				}
				if got.FinalPoints != want {
					t.Fatalf("formal26 additive oracle got%d want%d: %+v", got.FinalPoints, want, got)
				}
			})
		}
	}
}

func TestCompetitiveFormalCandidateDailyTwoAndCalendar(t *testing.T) {
	profile := game.DefaultPlayerProfile()
	profile.Identity = 0
	profile.Inventory = nil
	for _, tc := range []struct {
		day                       int
		ordinaryNum, ordinaryBoss uint32
	}{{8, 400, 100}, {9, 400, 200}, {10, 300, 200}, {11, 300, 200}} {
		t.Run(fmt.Sprintf("day%d", tc.day), func(t *testing.T) {
			at := workbookTestTime(tc.day)
			for _, extra := range []int64{0, 125, -90} {
				if got := workbookGlobalNumerator(at, true, extra); got != uint32((200+extra)*2) {
					t.Fatalf("daily2 + explicit extra got%d", got)
				}
				if got := workbookGlobalNumerator(at, false, extra); got != uint32(int64(tc.ordinaryNum)+extra*2) {
					t.Fatalf("formal ordinary calendar got%d", got)
				}
			}
			if got := competitiveAccountExperience(profile, 100, true, 1, at); got != 200 {
				t.Fatalf("daily2 stacked calendar: %d", got)
			}
			if got := competitiveAccountExperience(profile, 100, false, 1, at); got != tc.ordinaryBoss {
				t.Fatalf("ordinary Boss calendar changed%d", got)
			}
			vip := profile
			vip.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(vipCardItemID, 1)}
			if got := competitiveAccountExperience(vip, 100, true, 1, at); got != 300 {
				t.Fatalf("daily2+VIP1 got%d", got)
			}
			if got := competitiveAccountExperience(vip, 200, true, 2, at); got != 500 {
				t.Fatalf("existing GM2 base plus rawVIP1 got%d", got)
			}
		})
	}
	if got := workbookGlobalNumerator(workbookTestTime(8), true, -200); got != 0 {
		t.Fatalf("nonpositive GM total resurrected%d", got)
	}
}

func TestCompetitiveFormalCandidateLearnedPetAllActualBranches(t *testing.T) {
	server, actor, _ := newCompetitiveBaseAllowanceFixture(t)
	server.petCardItemByType = map[uint32]uint16{25023: 28034}
	pet, err := server.playerStore.GrantPet(t.Context(), actor.UIN, 25023, "formal-candidate")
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
	releaseCodexProbePetAt(t, server.playerStore, actor.UIN, 25909, time.Date(2026, 10, 25, 4, 0, 0, 0, time.UTC))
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
	// Cosmetic 3913 adds zero: legacy floor(B*1.15), workbook floor(B*1.15*3+7).
	for _, tc := range []struct{ base, fixed, proc, fixedBook, procBook uint32 }{{1, 1, 2, 10, 13}, {53, 60, 120, 189, 372}, {103, 118, 236, 362, 717}} {
		for _, proc := range []bool{false, true} {
			t.Run(fmt.Sprintf("base%d_proc%t", tc.base, proc), func(t *testing.T) {
				for actor.CurrentGameID = 1; actor.CurrentGameID <= 10000; actor.CurrentGameID++ {
					if petRewardChanceRoll(actor.CurrentGameID, actor.UIN, pet.PetID, tc.base, 7, "积分", 0) == proc {
						break
					}
				}
				if actor.CurrentGameID > 10000 {
					t.Fatal("no deterministic proc control")
				}
				commit := competitiveSettlementCommit{CodexAt: at, Result: game.GameResultWin, Points: tc.base, SceneExperience: 7, MoneyReward: 100}
				want := tc.fixed
				if proc {
					want = tc.proc
				}
				legacy, money, err := server.competitiveSettlementRewardEffectsAtElapsed(actor, commit, 60000, false)
				if err != nil || legacy.FinalPoints != want || legacy.PetPercent != 10 || legacy.CodexBasisPoints != 500 || legacy.EquipmentPercent != 0 || legacy.PetDoubleApplied != proc || legacy.ScenePoints != 7 || money.FinalValue != 105 {
					t.Fatalf("legacy %+v money%+v err%v want%d", legacy, money, err, want)
				}
				commit.WorkbookExperience = &workbookExperiencePolicy{GlobalNumerator: 600, Humans: 2}
				ordinary, _, err := server.competitiveSettlementRewardEffectsAtElapsed(actor, commit, 60000, false)
				wantBook := tc.fixedBook
				if proc {
					wantBook = tc.procBook
				}
				if err != nil || ordinary.FinalPoints != wantBook || ordinary.WorkbookReward == nil || ordinary.PetDoubleApplied != proc {
					t.Fatalf("ordinary %+v err%v want%d", ordinary, err, wantBook)
				}
				commit.WorkbookExperience = nil
				commit.BossExperience = &bossExperiencePolicy{Snapshot: match.CompetitiveExperiencePolicySnapshot{At: at, InitialHumans: 2, BossMultiplierHundredths: 100}}
				boss, _, err := server.competitiveSettlementRewardEffectsAtElapsed(actor, commit, 60000, false)
				if err != nil || boss.FinalPoints != want || boss.ScenePoints != 7 || boss.PetDoubleApplied != proc {
					t.Fatalf("Boss %+v err%v want%d", boss, err, want)
				}
			})
		}
	}
}

func TestCompetitiveFormalCandidateDailyFrozenDisplayAndSQLite(t *testing.T) {
	for _, boss := range []bool{false, true} {
		t.Run(fmt.Sprintf("boss%t", boss), func(t *testing.T) {
			server, actor := qqt1ExperienceFixture(t)
			featuredTwofoldProfile(t, server, actor)
			settings := server.config.GMSettings.Snapshot()
			settings.CompetitiveDailyMode = 1
			settings.CompetitiveDailyExperienceBase = 10
			if err := server.config.GMSettings.Update(settings); err != nil {
				t.Fatal(err)
			}
			at := workbookTestTime(10)
			battle := qqt1ExperienceStart(t, server, actor, 61000, 3, at, boss)
			frozen, _ := battle.ExperiencePolicy()
			if !frozen.Featured || frozen.GlobalNumerator != 400 || frozen.DailyLimit != 20 {
				t.Fatalf("frozen daily2 bucket %+v", frozen)
			}
			settings = server.config.GMSettings.Snapshot()
			extra := 5.0
			settings.CompetitiveExperienceExtra = &extra
			settings.CompetitiveDailyExperienceBase = 999
			if err := server.config.GMSettings.Update(settings); err != nil {
				t.Fatal(err)
			}
			data := game.GameOverData{GameMode: game.SettlementGameModeCompetitive, Results: []game.GameResultData{{PlayerID: actor.Profile.PlayerID, Result: game.GameResultWin, Point: 50, Fields: []game.GameResultField{{}, {}, {Score: 50}}}}}
			shown := server.competitiveDisplay(data, battle, actor.RoomID)
			if shown.Results[0].Point != 20 || shown.Results[0].TotalFieldScore() != 20 {
				t.Fatalf("display must honor frozen quota20 %+v", shown)
			}
			commit, err := competitiveSettlementForPlayer(data, actor.Profile.PlayerID)
			if err != nil {
				t.Fatal(err)
			}
			server.applyCompetitiveEconomyRules(&commit, battle)
			item, err := server.prepareCompetitiveRoomSettlement(actor, commit, 0)
			if err != nil {
				t.Fatal(err)
			}
			wantRaw := uint32(110)
			wantMoney := uint32(350)
			if boss {
				wantRaw, wantMoney = 100, 300
			}
			if item.pointEffects.FinalPoints != wantRaw || item.settlement.MoneyReward != wantMoney {
				t.Fatalf("rawXP/money got%d/%d want%d/%d", item.pointEffects.FinalPoints, item.settlement.MoneyReward, wantRaw, wantMoney)
			}
			batch := []preparedCompetitiveRoomSettlement{item}
			for attempt := 0; attempt < 2; attempt++ {
				if err = server.persistCompetitiveRoomSettlements(batch); err != nil {
					t.Fatal(err)
				}
				stored, err := server.playerStore.Load(t.Context(), actor.UIN)
				if err != nil || stored.GameInfo.Point != 2000020 || stored.GameInfo.Money != wantMoney {
					t.Fatalf("attempt%d durableXP/money %+v err%v", attempt, stored.GameInfo, err)
				}
			}
			if p, _ := battle.ExperiencePolicy(); !reflect.DeepEqual(p, frozen) {
				t.Fatal("GM write mutated frozen daily bucket")
			}
		})
	}
}

func TestCompetitiveFormalCandidatePreservesAdventure033PetGroup(t *testing.T) {
	// Current033 explicitly adds the proc's +100% to its pet group; the
	// competitive-only restoration must not turn this into an outer x2.
	for _, proc := range []bool{false, true} {
		value, _ := petplan.RewardWithRemainder(100, 10000, proc, 0)
		want := uint32(200)
		if proc {
			want = 300
		}
		if value != want {
			t.Fatalf("shared033 pet group changed proc%t got%d", proc, value)
		}
		effects := finalizePetRewardEffects(petRewardEffects{BaseValue: 12001, Percent: 10, CodexBasisPoints: 500, DoubleApplied: proc})
		want = 13801
		if proc {
			want = 25802
		}
		if effects.FinalValue != want {
			t.Fatalf("adventure033 equipment-adjusted group got%d want%d", effects.FinalValue, want)
		}
	}
}
