package probe

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/game/adventurereward"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/gm"
	"qqtang/internal/server/persistence"
)

func TestPatrolHellfireLevel10BooksStackThroughDurableCourageSettlement(t *testing.T) {
	resources, err := loadServerStaticResources(Config{
		ClientRoot: filepath.Join("..", "..", "..", "deployment", "9yue15", "runtime", "client-patched"),
		Listeners:  []ListenerConfig{{Response: ResponseConfig{QQTLoginSuccess: true}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, book := range []struct {
		name    string
		itemID  uint16
		percent uint32
		chance  uint32
	}{
		{"innate_only", 0, 10, 10},
		{"courage_plus_level10", 27020, 13, 10},
		{"courage_double_level10", 27070, 10, 13},
	} {
		for _, doubled := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/doubled_%t", book.name, doubled), func(t *testing.T) {
				server, sessions, battle, _ := adventurePenaltyParty(t, 1)
				actor := sessions[0]
				server.itemEffectCatalog = resources.itemEffectCatalog
				server.petCardItemByType = resources.petCardItemByType
				server.petSkillItemByID = resources.petSkillItemByID
				actor.Profile.Identity = uint32(game.IdentityPatrol | game.IdentityPurpleDiamond)
				actor.SelectedRoleID = 7
				backpack := game.NewPermanentItemInfo(3939, 1)
				backpack.ItemStatus, backpack.ItemRoleID = game.ItemStatusActive, 7
				actor.Profile.Inventory = []game.ItemInfo{backpack, game.NewPermanentItemInfo(vipCardItemID, 1)}
				if err := server.playerStore.Save(t.Context(), actor.UIN, actor.Profile); err != nil {
					t.Fatal(err)
				}
				pet, err := server.playerStore.GrantPet(t.Context(), actor.UIN, 25914, "地狱火龙")
				if err != nil {
					t.Fatal(err)
				}
				if _, err := server.playerStore.SetPetActive(t.Context(), actor.UIN, pet.PetID, true); err != nil {
					t.Fatal(err)
				}
				profile, err := server.playerStore.Load(t.Context(), actor.UIN)
				if err != nil {
					t.Fatal(err)
				}
				if err := server.playerStore.SaveProfilesWithPetGrowth(t.Context(), map[uint32]game.PlayerProfile{actor.UIN: profile},
					map[uint32]persistence.PetGrowth{actor.UIN: {PetID: pet.PetID, Experience: 51410, Thresholds: resources.petExperienceTable}}); err != nil {
					t.Fatal(err)
				}
				players, err := server.players()
				if err != nil {
					t.Fatal(err)
				}
				if book.itemID != 0 {
					if err := server.playerStore.SetInventoryItem(t.Context(), actor.UIN, game.NewPermanentItemInfo(book.itemID, 1)); err != nil {
						t.Fatal(err)
					}
					link, ok := resources.petSkillBooksByItem[book.itemID]
					if !ok || link.Skill.Level != 10 {
						t.Fatalf("level-10 book %d missing from resource catalog", book.itemID)
					}
					learned, err := players.LearnPetSkillFromBook(t.Context(), actor.UIN, pet.PetID, link)
					if err != nil || learned.RemainingQuantity != 0 || learned.Pet.PetLevel != 10 {
						t.Fatalf("learn book %d: %+v, %v", book.itemID, learned, err)
					}
				}
				actor.Profile, err = server.playerStore.Load(t.Context(), actor.UIN)
				if err != nil {
					t.Fatal(err)
				}
				actor.Profile.PlayerID = 1
				settings := gm.NewSettingsStore("")
				value := settings.Snapshot()
				extra := 1.0
				value.AdventureExperienceExtra = &extra
				if err := settings.Update(value); err != nil {
					t.Fatal(err)
				}
				server.config.GMSettings = settings
				if err := battle.SetCourageRewardPolicy(adventurereward.ForMap(1649, 12, "2026-10-09")); err != nil {
					t.Fatal(err)
				}
				// Select each real chance branch without substituting the reward
				// function; amount assertions below use the documented arithmetic.
				killScore := uint32(1000)
				for ; killScore < 100_000; killScore += 1000 {
					outcomeBase := killScore * 3 / 2 // Cosmetic 3939 no longer adds 5%.
					if petRewardChanceRoll(actor.CurrentGameID, actor.UIN, pet.PetID, outcomeBase, book.chance, "勇气", 0) == doubled {
						break
					}
				}
				if killScore == 100_000 {
					t.Fatal("no deterministic chance branch found")
				}
				if _, err := battle.RecordNPCDeath(killScore); err != nil {
					t.Fatal(err)
				}
				if _, err := battle.BeginFinalStageVictory(); err != nil {
					t.Fatal(err)
				}
				final, err := battle.FinalizePendingVictory()
				if err != nil {
					t.Fatal(err)
				}
				data, err := adventureFinalGameOverData(battle, final, 90_000)
				if err != nil {
					t.Fatal(err)
				}
				data.CodexAt = time.Date(2026, 10, 8, 12, 0, 0, 0, adventureExperienceLocation)
				server.applyAdventurePetCourageBonus(&data, sessions)
				// Victory, cosmetic-neutral base, pet/proc, account, staff.
				petNumerator := killScore * 3 / 2 * (100 + book.percent)
				if doubled {
					petNumerator += killScore * 3 / 2 * 100 // Proc adds one unchanged base.
				}
				want := petNumerator / 100
				want *= 3               // Thursday 1 + GM extra 1 + VIP 1, additive.
				want = want * 150 / 100 // patrol20 + diamond30, added exactly once.
				if got := data.Results[0].TotalFieldScore(); got != want {
					t.Fatalf("projected courage %d, want %d", got, want)
				}
				settlement, err := adventureSettlementForPlayer(data, 1)
				if err != nil {
					t.Fatal(err)
				}
				prepared, err := server.prepareAdventureRoomSettlement(actor, settlement)
				if err != nil {
					t.Fatal(err)
				}
				prepared.settlement.Reward.WholeElapsedMS = 90_000
				prepared.settlement.Reward.ShortestStageMS = 11_000
				// This fixture consumes no prepared prop, so the final positive
				// award carries the whole-party 130% once. Display and durable
				// settlement must agree while the base ranking stays unchanged.
				itemUse := adventureItemUseSnapshotFor(battle)
				display := adventureRewardDisplayWithPolicy(data, adventureDisplayAward{
					multiplier: prepared.settlement.Reward.AwardMultiplier, elapsedMS: 90_000,
					shortestStageMS: 11_000, penaltiesEnabled: true,
					routeID: battle.CourageRewardPolicy().RouteID, itemUse: itemUse,
				})
				want *= 4 // daily route x2 and below-one-billion progression x2
				want = itemUse.apply(want)
				if got := display.Results[0].TotalFieldScore(); got != want {
					t.Fatalf("displayed courage %d, want %d", got, want)
				}
				before := actor.Profile.GameInfo
				batch := []preparedAdventureRoomSettlement{prepared}
				for replay := 0; replay < 2; replay++ {
					if err := server.persistAdventureRoomSettlements(batch); err != nil {
						t.Fatal(err)
					}
					stored, err := server.playerStore.Load(t.Context(), actor.UIN)
					if err != nil || stored.GameInfo.ExtPoint-before.ExtPoint != int64(want) {
						t.Fatalf("replay=%d stored courage=%d want delta=%d: %v", replay, stored.GameInfo.ExtPoint, want, err)
					}
					if stored.GameInfo.Point != before.Point || stored.GameInfo.Money != before.Money {
						t.Fatal("courage settlement changed competitive points or money")
					}
				}
				rankings, err := server.playerStore.PlayerRankings(t.Context(), time.Now().Add(time.Second), 100)
				if err != nil {
					t.Fatal(err)
				}
				var ranked int64
				for _, hour := range rankings.Hourly {
					for _, entry := range hour.Courage {
						if entry.UIN == actor.UIN {
							ranked += entry.Change
						}
					}
				}
				if ranked != int64(killScore) {
					t.Fatalf("base ranking %d, want unboosted %d", ranked, killScore)
				}
			})
		}
	}
}
