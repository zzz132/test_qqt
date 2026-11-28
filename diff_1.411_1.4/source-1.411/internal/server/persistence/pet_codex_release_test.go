package persistence

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"qqtang/internal/game/petplan"
	"qqtang/internal/protocol/game"
)

func codexTestStore(t *testing.T) (*PlayerStore, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "players.sqlite")
	store, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	return store, path
}

func codexTestRelease(t *testing.T, store *PlayerStore, uin, petTypeID uint32) {
	t.Helper()
	pet, err := store.GrantPet(context.Background(), uin, petTypeID, "图鉴测试")
	if err != nil {
		t.Fatal(err)
	}
	codexSetPetLevel(t, store, uin, pet.PetID, petplan.CodexReleaseMinimumLevel)
	if removed, err := store.DeletePetAt(context.Background(), uin, pet.PetID, time.Now().AddDate(0, 0, -1)); err != nil || !removed {
		t.Fatalf("release = %v, %v", removed, err)
	}
}

func TestPetCodexOnlySuccessfulOwnerReleaseActivatesOnce(t *testing.T) {
	ctx := context.Background()
	store, path := codexTestStore(t)
	const uin, other uint32 = 1_000_001, 1_000_002
	for _, id := range []uint32{uin, other} {
		if err := store.Save(ctx, id, game.DefaultPlayerProfile()); err != nil {
			t.Fatal(err)
		}
	}
	pet, err := store.GrantPet(ctx, uin, 25909, "圣诞老人")
	if err != nil {
		t.Fatal(err)
	}
	codexSetPetLevel(t, store, uin, pet.PetID, petplan.CodexReleaseMinimumLevel)
	releaseTime := time.Now().AddDate(0, 0, -1)
	queryTime := releaseTime
	assertBonuses := func(expected map[string]uint32) {
		t.Helper()
		got, err := store.PetCodexBonusesAt(ctx, uin, queryTime)
		if err != nil || !reflect.DeepEqual(got, expected) {
			t.Fatalf("bonuses = %v, %v, want %v", got, err, expected)
		}
	}
	assertBonuses(map[string]uint32{})
	entries, err := store.ListPetCodex(ctx, uin)
	if err != nil || len(entries) != 65 || !entries[0].Acquired || entries[0].Activated {
		t.Fatalf("acquisition state: %v, %v", entries, err)
	}
	if removed, err := store.DeletePetAt(ctx, other, pet.PetID, releaseTime); err != nil || removed {
		t.Fatalf("cross-account release = %v, %v", removed, err)
	}
	assertBonuses(map[string]uint32{})
	if _, err := store.SetPetActive(ctx, uin, pet.PetID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.ExecContext(ctx, `CREATE TRIGGER fail_codex_activation BEFORE INSERT ON player_pet_codex_activations BEGIN SELECT RAISE(ABORT, 'test failure'); END`); err != nil {
		t.Fatal(err)
	}
	if removed, err := store.DeletePetAt(ctx, uin, pet.PetID, releaseTime); err == nil || removed {
		t.Fatal("failed activation committed a release")
	}
	owned, err := store.ListPets(ctx, uin)
	profile, loadErr := store.Load(ctx, uin)
	if err != nil || loadErr != nil || len(owned) != 1 || profile.GameInfo.PetID != pet.PetID {
		t.Fatal("activation failure did not roll back pet/equipment")
	}
	if _, err := store.db.ExecContext(ctx, `DROP TRIGGER fail_codex_activation`); err != nil {
		t.Fatal(err)
	}
	if removed, err := store.DeletePetAt(ctx, uin, pet.PetID, releaseTime); err != nil || !removed {
		t.Fatalf("release = %v, %v", removed, err)
	}
	want := map[string]uint32{"积分": 500, "糖币": 500}
	assertBonuses(map[string]uint32{})
	queryTime = releaseTime.AddDate(0, 0, 1)
	assertBonuses(want)
	if removed, err := store.DeletePet(ctx, uin, pet.PetID); err != nil || removed {
		t.Fatalf("replayed release = %v, %v", removed, err)
	}
	codexTestRelease(t, store, uin, 25909)
	assertBonuses(want)
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	got, err := reopened.PetCodexBonuses(ctx, uin)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("reopen = %v, %v", got, err)
	}
	got, err = reopened.PetCodexBonuses(ctx, other)
	if err != nil || len(got) != 0 {
		t.Fatalf("cross-account bonuses = %v, %v", got, err)
	}
}

func TestPetCodexMigrationDoesNotActivateOwnershipHistory(t *testing.T) {
	ctx := context.Background()
	store, path := codexTestStore(t)
	const uin uint32 = 1_000_005
	if err := store.Save(ctx, uin, game.DefaultPlayerProfile()); err != nil {
		t.Fatal(err)
	}
	if _, err := store.GrantPet(ctx, uin, 25909, "历史宠物"); err != nil {
		t.Fatal(err)
	}
	// A history row whose pet is absent cannot prove when/how it was removed.
	if _, err := store.db.ExecContext(ctx, `INSERT INTO player_pet_codex VALUES(?, 25906, 1)`, uin); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	bonuses, err := store.PetCodexBonuses(ctx, uin)
	if err != nil || len(bonuses) != 0 {
		t.Fatalf("history activated bonuses: %v %v", bonuses, err)
	}
}

func TestPetCodexAllRanksAccumulateButUnratedPetsDoNot(t *testing.T) {
	ctx := context.Background()
	store, _ := codexTestStore(t)
	const uin uint32 = 1_000_010
	if err := store.Save(ctx, uin, game.DefaultPlayerProfile()); err != nil {
		t.Fatal(err)
	}
	codexTestRelease(t, store, uin, 25001)
	bonuses, err := store.PetCodexBonusesAt(ctx, uin, time.Now().AddDate(0, 0, -1))
	if err != nil || len(bonuses) != 0 {
		t.Fatalf("unrated bonuses: %v, %v", bonuses, err)
	}
	for _, entry := range petplan.AllCodex() {
		codexTestRelease(t, store, uin, entry.PetTypeID)
	}
	bonuses, err = store.PetCodexBonuses(ctx, uin)
	if err != nil {
		t.Fatal(err)
	}
	for _, target := range petplan.CodexTargets {
		want := uint32(4800)
		switch target {
		case "勇气":
			want = 5050
		case "糖币":
			want = 4300
		case "材料":
			want = 4600
		case "亲密":
			want = 910
		}
		if bonuses[target] != want {
			t.Fatalf("%s = %d want %d", target, bonuses[target], want)
		}
	}
	entries, err := store.ListPetCodex(ctx, uin)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if !entry.Activated {
			t.Fatalf("not activated: %+v", entry)
		}
	}
}

func TestPetCodexMaterialFractionCommitsWithEventAndSurvivesRestart(t *testing.T) {
	ctx := context.Background()
	store, path := codexTestStore(t)
	const uin uint32 = 1_000_020
	const firstItem, secondItem uint16 = 21001, 21002
	const nonce = "0123456789abcdef0123456789abcdef"
	profile := game.DefaultPlayerProfile()
	profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(firstItem, 1), game.NewPermanentItemInfo(secondItem, 1)}
	if err := store.Save(ctx, uin, profile); err != nil {
		t.Fatal(err)
	}
	codexTestRelease(t, store, uin, 25912) // A: material +2.5%.
	for event := uint32(1); event <= 40; event++ {
		current, err := store.Load(ctx, uin)
		if err != nil {
			t.Fatal(err)
		}
		for i := range current.Inventory {
			if current.Inventory[i].ItemID == firstItem {
				current.Inventory[i].NumOfItem++
			}
		}
		profiles := map[uint32]game.PlayerProfile{uin: current}
		growth := map[uint32]PetGrowth{uin: {CodexMaterials: map[uint32]uint32{uint32(firstItem): 1}}}
		stages := map[uint32]uint32{uin: event}
		if err := store.SaveMatchProfilesWithPetGrowth(ctx, profiles, growth, stages, nonce); err != nil {
			t.Fatal(err)
		}
		if err := store.SaveMatchProfilesWithPetGrowth(ctx, profiles, growth, stages, nonce); !errors.Is(err, ErrMatchSettlementAlreadyApplied) {
			t.Fatalf("replay = %v", err)
		}
		if event == 19 {
			// Roll back a fractional credit AND every other player's reward.
			bad := map[uint32]PetGrowth{uin: {CodexMaterials: map[uint32]uint32{uint32(firstItem): 1}, PetID: 1, Experience: 1}}
			if err := store.SaveMatchProfilesWithPetGrowth(ctx, profiles, bad, map[uint32]uint32{uin: 500}, nonce); err == nil {
				t.Fatal("invalid pet growth committed codex credit")
			}
			if err := store.Close(); err != nil {
				t.Fatal(err)
			}
			store, err = OpenPlayerStore(path)
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
		}
	}
	current, err := store.Load(ctx, uin)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range current.Inventory {
		want := uint32(1)
		if item.ItemID == firstItem {
			want = 42
		} // 1 initial +40 collected +1 codex.
		if item.NumOfItem != want {
			t.Fatalf("material %d quantity = %d, want %d", item.ItemID, item.NumOfItem, want)
		}
	}
}

func TestPetCodexMarriageFractionsUseHigherSpouseBonusOnce(t *testing.T) {
	ctx := context.Background()
	store, _ := codexTestStore(t)
	const first, second uint32 = 1_000_031, 1_000_032
	for index, uin := range []uint32{first, second} {
		profile := game.DefaultPlayerProfile()
		profile.Gender = byte(index)
		profile.Inventory = nil
		if index == 0 {
			profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(MarriageProposalItemID, 1)}
		}
		if err := store.Save(ctx, uin, profile); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.CreateMarriageProposal(ctx, first, second, "一起玩"); err != nil {
		t.Fatal(err)
	}
	initial, err := store.AnswerMarriageProposal(ctx, second, first, true)
	if err != nil {
		t.Fatal(err)
	}
	codexTestRelease(t, store, first, 25906)  // S: intimacy +5%.
	codexTestRelease(t, store, second, 25053) // B: intimacy +2%.
	for i := 0; i < 100; i++ {
		if _, _, err := store.AddMarriageIntimacyWithPetCodex(ctx, first, second, 1); err != nil {
			t.Fatal(err)
		}
	}
	marriage, err := store.LoadMarriage(ctx, first)
	if err != nil || marriage.Loyalty != initial.Loyalty+101 {
		t.Fatalf("intimacy = %+v, %v", marriage, err)
	}
	marriage, _, err = store.AddMarriageIntimacy(ctx, first, second, 100)
	if err != nil || marriage.Loyalty != initial.Loyalty+201 {
		t.Fatalf("explicit grant multiplied: %+v, %v", marriage, err)
	}
}

func codexSetPetLevel(t *testing.T, store *PlayerStore, uin, petID uint32, level uint16) {
	t.Helper()
	if _, err := store.db.ExecContext(t.Context(), `UPDATE player_pets SET level = ? WHERE uin = ? AND pet_id = ?`, level, uin, petID); err != nil {
		t.Fatal(err)
	}
}

func TestPetCodexReleaseRequiresLevelFourAndPreservesEarnedActivation(t *testing.T) {
	for _, level := range []uint16{1, 3, 4, 5} {
		t.Run(fmt.Sprint(level), func(t *testing.T) {
			store, _ := codexTestStore(t)
			const uin uint32 = 1000108
			codexDailySeed(t, store, uin)
			pet, err := store.GrantPet(t.Context(), uin, 25909, "等级边界")
			if err != nil {
				t.Fatal(err)
			}
			codexSetPetLevel(t, store, uin, pet.PetID, level)
			now := time.Date(2026, 10, 7, 12, 0, 0, 0, petCodexBeijing)
			release, err := store.releasePetWithClock(t.Context(), uin, pet.PetID, func() time.Time { return now })
			eligible := level >= petplan.CodexReleaseMinimumLevel
			if err != nil || !release.Removed || release.Level != level || release.CodexActivated != eligible {
				t.Fatalf("release level %d = %+v, %v", level, release, err)
			}
			pets, err := store.ListPets(t.Context(), uin)
			if err != nil || len(pets) != 0 {
				t.Fatalf("release did not remove pet: %+v %v", pets, err)
			}
			var count int
			if err := store.db.QueryRowContext(t.Context(), `SELECT count(*) FROM player_pet_codex_activations WHERE uin=?`, uin).Scan(&count); err != nil {
				t.Fatal(err)
			}
			wantCount := 0
			if eligible {
				wantCount = 1
			}
			if count != wantCount {
				t.Fatalf("activation count=%d, want=%d", count, wantCount)
			}
			if !eligible {
				bonuses, err := store.PetCodexBonusesAt(t.Context(), uin, now.AddDate(0, 0, 1))
				if err != nil || len(bonuses) != 0 {
					t.Fatalf("low-level bonus = %v, %v", bonuses, err)
				}
				return
			}
			// A later low-level release of an earned type must neither erase nor
			// postpone the original activation, even if activation writes fail.
			var activated int64
			var effective string
			if err := store.db.QueryRowContext(t.Context(), `SELECT activated_unix, effective_day FROM player_pet_codex_activations WHERE uin=?`, uin).Scan(&activated, &effective); err != nil {
				t.Fatal(err)
			}
			pet, err = store.GrantPet(t.Context(), uin, 25909, "低级重复")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := store.db.ExecContext(t.Context(), `CREATE TRIGGER reject_new_activation BEFORE INSERT ON player_pet_codex_activations BEGIN SELECT RAISE(ABORT, 'must not activate'); END`); err != nil {
				t.Fatal(err)
			}
			again, err := store.releasePetWithClock(t.Context(), uin, pet.PetID, func() time.Time { return now.AddDate(0, 0, 3) })
			if err != nil || !again.Removed || again.Level != 1 || again.CodexActivated {
				t.Fatalf("low repeat=%+v, %v", again, err)
			}
			var gotActivated int64
			var gotEffective string
			if err := store.db.QueryRowContext(t.Context(), `SELECT activated_unix, effective_day FROM player_pet_codex_activations WHERE uin=?`, uin).Scan(&gotActivated, &gotEffective); err != nil {
				t.Fatal(err)
			}
			if gotActivated != activated || gotEffective != effective {
				t.Fatal("earned activation changed")
			}
		})
	}
}
