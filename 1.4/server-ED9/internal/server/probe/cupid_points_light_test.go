package probe

import (
	"context"
	"io"
	"path/filepath"
	"testing"

	"qqtang/internal/game/itemcatalog"
	"qqtang/internal/game/itemeffect"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestCupidCorrectedTalentRewardsKeepOtherTargetsAndPets(t *testing.T) {
	// Deliberately retain the old description to exercise the authoritative
	// species plan, including a previously acquired card or pet.
	server := &Server{
		itemEffectCatalog: itemeffect.NewCatalog(itemeffect.Discover([]itemcatalog.Entry{
			{ID: 28034, Name: "丘比特", Kind: "pet-card", Description: "具有天赋：亲密闪耀7%、积分闪耀7%、亲密闪耀7%。"},
		})),
		petCardItemByType: map[uint32]uint16{25023: 28034, 25040: 28053},
	}
	for _, tc := range []struct {
		petType uint32
		card    uint16
		target  string
		percent int32
		chance  uint32
	}{
		{25023, 28034, "积分", 7, 7},
		{25023, 28034, "亲密", 0, 7},
		{25023, 28034, "勇气", 0, 0},
		{25023, 28034, "糖币", 0, 0},
		{25023, 28034, "材料", 0, 0},
		{25040, 28053, "积分", 0, 7},
		{25040, 28053, "亲密", 0, 14},
	} {
		percent, chance := server.petRewardBonusesForType(tc.petType, []uint16{tc.card}, tc.target)
		if percent != tc.percent || chance != tc.chance {
			t.Fatalf("type=%d target=%s bonuses=%d/%d, want %d/%d", tc.petType, tc.target, percent, chance, tc.percent, tc.chance)
		}
	}
	hits := 0
	for gameID := uint32(1); gameID <= 10000; gameID++ {
		effects := server.applyPetRewardEffectsForType(&connectionSession{UIN: 1, CurrentGameID: gameID}, []uint16{28034}, 7, 25023, "积分", 100, 0)
		want := uint32(107)
		if effects.DoubleApplied {
			hits++
			want = 207
		}
		if effects.Percent != 7 || effects.DoubleChance != 7 || effects.FinalValue != want {
			t.Fatalf("Cupid points effects=%+v, want %d", effects, want)
		}
	}
	if hits < 550 || hits > 850 {
		t.Fatalf("Cupid shine hit %d/10000 fixed rounds, expected about 7%%", hits)
	}
	t.Logf("Cupid points: 100 -> 107, shine -> 214; 7%% shine hit %d/10000 fixed rounds; intimacy remains 7%%", hits)
}

func TestCupidPointsLightCreditsOwnedPetAndReloads(t *testing.T) {
	for _, doubled := range []bool{false, true} {
		name := "miss"
		if doubled {
			name = "hit"
		}
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			path := filepath.Join(t.TempDir(), "players.sqlite")
			store, err := persistence.OpenPlayerStore(path)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { store.Close() })
			const uin uint32 = 1000001
			profile := game.DefaultPlayerProfile()
			profile.Identity, profile.Inventory = 0, nil
			if err := store.Save(ctx, uin, profile); err != nil {
				t.Fatal(err)
			}
			pet, err := store.GrantPet(ctx, uin, 25023, "丘比特")
			if err != nil {
				t.Fatal(err)
			}
			server := &Server{
				playerStore: store, logWriter: io.Discard,
				itemEffectCatalog: itemeffect.NewCatalog(nil),
				petCardItemByType: map[uint32]uint16{25023: 28034},
			}
			players, err := server.players()
			if err != nil {
				t.Fatal(err)
			}
			if _, err := players.SetPetActive(ctx, uin, pet.PetID, true); err != nil {
				t.Fatal(err)
			}
			profile, err = store.Load(ctx, uin)
			if err != nil {
				t.Fatal(err)
			}
			session := &connectionSession{UIN: uin, Profile: profile, RoomID: 1}
			const base uint32 = 50
			for session.CurrentGameID = 1; session.CurrentGameID <= 10000; session.CurrentGameID++ {
				if petRewardChanceRoll(session.CurrentGameID, uin, pet.PetID, base, 7, "积分", 0) == doubled {
					break
				}
			}
			if session.CurrentGameID > 10000 {
				t.Fatal("no representative chance outcome found")
			}
			prepared, err := server.prepareCompetitiveRoomSettlement(session, competitiveSettlementCommit{Result: game.GameResultWin, Points: base, PointCap: 300}, 0)
			if err != nil {
				t.Fatal(err)
			}
			want := uint32(53)
			if doubled {
				want = 106
			}
			want = server.applyAccountRewardMultipliers(profile, want)
			if prepared.pointEffects.PetPercent != 7 || prepared.pointEffects.PetDoubleChance != 7 || prepared.pointEffects.PetDoubleApplied != doubled || prepared.pointEffects.FinalPoints != want {
				t.Fatalf("owned Cupid effects=%+v, want light=7%% shine=7%% doubled=%t credited=%d", prepared.pointEffects, doubled, want)
			}
			batch := []preparedCompetitiveRoomSettlement{prepared}
			for range 2 {
				if err := server.persistCompetitiveRoomSettlements(batch); err != nil {
					t.Fatal(err)
				}
			}
			if err := store.Close(); err != nil {
				t.Fatal(err)
			}
			store, err = persistence.OpenPlayerStore(path)
			if err != nil {
				t.Fatal(err)
			}
			reloaded, err := store.Load(ctx, uin)
			wantCredited := want * 2 // Durable low-balance bonus follows preparation.
			if err != nil || reloaded.GameInfo.Point-profile.GameInfo.Point != wantCredited {
				t.Fatalf("reloaded points=%d initial=%d want delta=%d, err=%v", reloaded.GameInfo.Point, profile.GameInfo.Point, wantCredited, err)
			}
			pets, err := store.ListPets(ctx, uin)
			if err != nil || len(pets) != 1 || len(pets[0].Skills) != 0 {
				t.Fatalf("innate talents must not be persisted as learned skills: %+v, err=%v", pets, err)
			}
			t.Logf("owned Cupid light=7%% shine=7%% doubled=%t: base=%d credited=reloaded=%d; repeated settlement credited once", doubled, base, wantCredited)
		})
	}
}
