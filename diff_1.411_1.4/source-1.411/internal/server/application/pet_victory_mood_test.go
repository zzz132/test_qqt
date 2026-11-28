package application

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func victoryMoodFixture(t *testing.T) (*PlayerService, *persistence.PlayerStore, game.PetInfo, *sql.DB) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "victory.sqlite")
	store, err := persistence.OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	if err = store.Save(t.Context(), 1, game.DefaultPlayerProfile()); err != nil {
		t.Fatal(err)
	}
	service, err := NewPlayerService(store, nil)
	if err != nil {
		t.Fatal(err)
	}
	pet, err := service.GrantPet(t.Context(), 1, 25001, "pet")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.SetPetActive(t.Context(), 1, pet.PetID, true); err != nil {
		t.Fatal(err)
	}
	// Seed through actual care, leaving mood80 without a test-only setter.
	if _, err = store.AdvanceActivePetCare(t.Context(), 1, 20*40000); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return service, store, pet, db
}

func requireVictoryPet(t *testing.T, store *persistence.PlayerStore, petID uint32, mood uint16, xp uint32) {
	t.Helper()
	pets, err := store.ListPets(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	for _, pet := range pets {
		if pet.PetID == petID {
			if pet.PetMood != mood || pet.PetExperience != xp {
				t.Fatalf("pet mood/XP=%d/%d, want %d/%d: %+v", pet.PetMood, pet.PetExperience, mood, xp, pet)
			}
			return
		}
	}
	t.Fatalf("pet %d missing", petID)
}

func TestPetVictoryMoodOutcomesAndShortRounds(t *testing.T) {
	for _, mode := range []string{"competitive", "adventure"} {
		for _, result := range []game.GameResultCode{game.GameResultWin, game.GameResultLoss, game.GameResultDraw} {
			if mode == "adventure" && result == game.GameResultDraw {
				continue // The existing adventure contract rejects draws.
			}
			for _, elapsed := range []uint32{1000, 30000, 90000} {
				t.Run(mode+"/"+time.Duration(result).String()+"/"+(time.Duration(elapsed)*time.Millisecond).String(), func(t *testing.T) {
					service, store, pet, _ := victoryMoodFixture(t)
					if err := service.StartPetRound(t.Context(), 1, 101, time.Now().Add(-90*time.Second), petGrowthThresholds, 10); err != nil {
						t.Fatal(err)
					}
					round := PetRoundSettlement{GameID: 101, ElapsedMS: elapsed}
					var err error
					if mode == "adventure" {
						req := finalAdventure(1, 101, 0, elapsed, elapsed, result == game.GameResultWin)
						req.Settlement.PetRound = round
						_, err = service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{req})
					} else {
						_, err = service.ApplyCompetitiveSettlements(t.Context(), []CompetitiveSettlementRequest{{UIN: 1,
							Settlement: CompetitiveSettlement{Result: result, PetRound: round}}})
					}
					if err != nil {
						t.Fatal(err)
					}
					wantMood, wantXP := uint16(80), uint32(0)
					if result == game.GameResultWin {
						wantMood++
					}
					if elapsed > 30000 {
						wantXP = 9
					}
					requireVictoryPet(t, store, pet.PetID, wantMood, wantXP)
				})
			}
		}
	}
}

func TestPetVictoryMoodCapAndSeparateSuccessfulEvents(t *testing.T) {
	service, store, pet, db := victoryMoodFixture(t)
	if _, err := db.Exec(`UPDATE player_pets SET mood=99 WHERE uin=1 AND pet_id=?`, pet.PetID); err != nil {
		t.Fatal(err)
	}
	for id := uint32(101); id <= 102; id++ {
		if err := service.StartPetRound(t.Context(), 1, id, time.Now(), petGrowthThresholds, 10); err != nil {
			t.Fatal(err)
		}
		_, err := service.ApplyCompetitiveSettlements(t.Context(), []CompetitiveSettlementRequest{{UIN: 1,
			Settlement: CompetitiveSettlement{Result: game.GameResultWin, PetRound: PetRoundSettlement{GameID: id}}}})
		if err != nil {
			t.Fatal(err)
		}
		requireVictoryPet(t, store, pet.PetID, 100, 0)
	}
}

func TestPetVictoryMoodOnlyTheRoundPetMayReceiveIt(t *testing.T) {
	for _, mode := range []string{"no-round", "practice-or-departure", "other-game", "inactive", "switched", "removed", "new-pet"} {
		t.Run(mode, func(t *testing.T) {
			service, store, pet, _ := victoryMoodFixture(t)
			if mode == "new-pet" {
				if _, err := service.SetPetActive(t.Context(), 1, pet.PetID, false); err != nil {
					t.Fatal(err)
				}
			}
			if mode != "no-round" {
				if err := service.StartPetRound(t.Context(), 1, 101, time.Now(), petGrowthThresholds, 10); err != nil {
					t.Fatal(err)
				}
			}
			round := service.SnapshotPetRound(1, PetRoundSettlement{GameID: 101})
			switch mode {
			case "practice-or-departure":
				round = PetRoundSettlement{}
			case "other-game":
				round.GameID = 102
			case "inactive", "removed":
				if _, err := store.SetPetActive(t.Context(), 1, pet.PetID, false); err != nil {
					t.Fatal(err)
				}
				if mode == "removed" {
					if _, err := store.ReleasePet(t.Context(), 1, pet.PetID); err != nil {
						t.Fatal(err)
					}
				}
			case "switched":
				other, err := service.GrantPet(t.Context(), 1, 25002, "other")
				if err != nil {
					t.Fatal(err)
				}
				if _, err = service.SetPetActive(t.Context(), 1, other.PetID, true); err != nil {
					t.Fatal(err)
				}
			case "new-pet":
				if _, err := service.SetPetActive(t.Context(), 1, pet.PetID, true); err != nil {
					t.Fatal(err)
				}
			}
			_, err := service.ApplyCompetitiveSettlements(t.Context(), []CompetitiveSettlementRequest{{UIN: 1,
				Settlement: CompetitiveSettlement{Result: game.GameResultWin, PetRound: round}}})
			if err != nil {
				t.Fatal(err)
			}
			if mode != "removed" {
				requireVictoryPet(t, store, pet.PetID, 80, 0)
			}
			pets, err := store.ListPets(t.Context(), 1)
			if err != nil {
				t.Fatal(err)
			}
			for _, other := range pets {
				if other.PetID != pet.PetID && other.PetMood != 100 {
					t.Fatalf("reward redirected to another pet: %+v", other)
				}
			}
		})
	}
}

func TestPetVictoryMoodRoomTransactionRollbackReplayAndReconnect(t *testing.T) {
	service, store, pet, db := victoryMoodFixture(t)
	if err := service.StartPetRound(t.Context(), 1, 101, time.Now(), petGrowthThresholds, 10); err != nil {
		t.Fatal(err)
	}
	claim := &persistence.RoomSettlementClaim{GameID: 101, Owner: "owner", CompletionKey: "completion",
		Recipients: []persistence.RoomSettlementRecipient{{UIN: 1, Stage: 101}}}
	round := service.SnapshotPetRound(1, PetRoundSettlement{GameID: 101, RoomClaim: claim})
	requests := []CompetitiveSettlementRequest{{UIN: 1, Settlement: CompetitiveSettlement{
		Result: game.GameResultWin, Points: 50, PetRound: round}}}
	before, err := store.Load(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`CREATE TRIGGER reject_victory_claim BEFORE INSERT ON room_settlement_batches BEGIN SELECT RAISE(ABORT,'owned failure after pet update'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err = service.ApplyCompetitiveSettlements(t.Context(), requests); err == nil {
		t.Fatal("failed room credential did not roll back")
	}
	requireVictoryPet(t, store, pet.PetID, 80, 0)
	after, err := store.Load(t.Context(), 1)
	if err != nil || after.GameInfo.Point != before.GameInfo.Point || after.GameInfo.WinNum != before.GameInfo.WinNum {
		t.Fatalf("partial profile commit: %+v %v", after, err)
	}
	var events int
	if err = db.QueryRow(`SELECT COUNT(*) FROM player_match_reward_events`).Scan(&events); err != nil || events != 0 {
		t.Fatalf("failed transaction retained event: %d %v", events, err)
	}
	if _, err = db.Exec(`DROP TRIGGER reject_victory_claim`); err != nil {
		t.Fatal(err)
	}
	if _, err = service.ApplyCompetitiveSettlements(t.Context(), requests); err != nil {
		t.Fatal(err)
	}
	requireVictoryPet(t, store, pet.PetID, 81, 0)
	// The old captured terminal and even a re-created same-game clock cannot
	// bypass the durable event after a primary connection stops/reconnects.
	if err = service.StopPetCare(t.Context(), 1, "old", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err = service.StartPetRound(t.Context(), 1, 101, time.Now(), petGrowthThresholds, 10); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if _, err = service.ApplyCompetitiveSettlements(t.Context(), requests); err != nil {
			t.Fatal(err)
		}
	}
	requireVictoryPet(t, store, pet.PetID, 81, 0)
	if err = db.QueryRow(`SELECT COUNT(*) FROM player_match_reward_events`).Scan(&events); err != nil || events != 1 {
		t.Fatalf("event replay count=%d %v", events, err)
	}
}

func TestPetVictoryMoodCannotBypassEventOrFinalizeDepartureEscrow(t *testing.T) {
	service, store, pet, _ := victoryMoodFixture(t)
	profile, err := store.Load(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	err = store.SaveProfilesWithPetGrowth(t.Context(), map[uint32]game.PlayerProfile{1: profile},
		map[uint32]persistence.PetGrowth{1: {PetID: pet.PetID, VictoryMood: true}})
	if err == nil {
		t.Fatal("unkeyed mood update accepted")
	}
	if err = service.StartPetRound(t.Context(), 1, 101, time.Now(), petGrowthThresholds, 10); err != nil {
		t.Fatal(err)
	}
	request := finalAdventure(1, 101, 0, 1000, 1000, true)
	request.Settlement.Reward.Final = false
	if _, err = service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{request}); err != nil {
		t.Fatal(err)
	}
	requireVictoryPet(t, store, pet.PetID, 80, 0)
}
