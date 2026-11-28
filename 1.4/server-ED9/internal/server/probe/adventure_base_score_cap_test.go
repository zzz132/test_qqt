package probe

import (
	"testing"
	"time"

	"qqtang/internal/game/itemcatalog"
	"qqtang/internal/game/itemeffect"
	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
)

func TestAdventureBaseScoreCapPreservesOutcomeBonusesAndHourlyRanking(t *testing.T) {
	for _, test := range []struct {
		name        string
		outcome     game.GameResultCode
		wantOutcome uint32
		wantBonus   uint32
		wantRanking uint32
	}{
		// Shop appearance 3939 is cosmetic even with old bonus text; pet +3% remains.
		{name: "victory", outcome: game.GameResultWin, wantOutcome: 600_000, wantBonus: 618_000, wantRanking: 400_000},
		{name: "failure", outcome: game.GameResultLoss, wantOutcome: 280_000, wantBonus: 288_400, wantRanking: 280_000},
	} {
		t.Run(test.name, func(t *testing.T) {
			server, sessions, battle, _ := adventurePenaltyParty(t, 1)
			session := sessions[0]
			if err := battle.RecordPlayerRescue(1, 80_000); err != nil {
				t.Fatal(err)
			}
			if progress, err := battle.RecordNPCDeath(480_000); err != nil || !progress.NewlyCompleted {
				t.Fatalf("overflowing NPC death = %+v, %v", progress, err)
			}
			statistics, err := battle.PlayerStatistics(1)
			if err != nil {
				t.Fatal(err)
			}
			if got := statistics.KillScore + statistics.RescueScore + statistics.RewardScore; got != match.MaxAdventureBaseScore {
				t.Fatalf("raw battle score = %d, want %d before outcome or bonuses", got, match.MaxAdventureBaseScore)
			}

			var data game.GameOverData
			if test.outcome == game.GameResultWin {
				if _, err := battle.BeginFinalStageVictory(); err != nil {
					t.Fatal(err)
				}
				final, err := battle.FinalizePendingVictory()
				if err != nil {
					t.Fatal(err)
				}
				data, err = adventureFinalGameOverData(battle, final, 90_000)
				if err != nil {
					t.Fatal(err)
				}
			} else {
				departure, err := battle.RemoveParticipant(1, match.AdventureDepartureLeftMatch)
				if err != nil {
					t.Fatal(err)
				}
				data, err = adventureDepartureGameOverData(battle, departure)
				if err != nil {
					t.Fatal(err)
				}
			}
			if len(data.Results) != 1 || data.Results[0].Result != test.outcome || data.Results[0].TotalFieldScore() != test.wantOutcome {
				t.Fatalf("outcome result = %+v, want %d courage", data.Results, test.wantOutcome)
			}

			server.itemEffectCatalog = itemeffect.NewCatalog(itemeffect.Discover([]itemcatalog.Entry{
				{ID: 3939, RegistryCategory: "npack", Description: "所获勇气增加5%"},
				{ID: 27011, Kind: "pet-skill-book", Description: "增加所获得的勇气3%。"},
			}))
			server.petSkillItemByID = map[byte]uint16{81: 27011}
			pet, err := server.playerStore.GrantPet(t.Context(), session.UIN, 25001, "cap-test-pet")
			if err != nil {
				t.Fatal(err)
			}
			if err := server.playerStore.SetInventoryItem(t.Context(), session.UIN, game.NewPermanentItemInfo(27011, 1)); err != nil {
				t.Fatal(err)
			}
			if _, _, err := server.playerStore.LearnPetSkillFromInventory(t.Context(), session.UIN, pet.PetID, 27011, 81, 1); err != nil {
				t.Fatal(err)
			}
			if _, err := server.playerStore.SetPetActive(t.Context(), session.UIN, pet.PetID, true); err != nil {
				t.Fatal(err)
			}
			session.Profile, err = server.playerStore.Load(t.Context(), session.UIN)
			if err != nil {
				t.Fatal(err)
			}
			session.Profile.PlayerID = 1
			session.SelectedRoleID = 7
			equipment := game.NewPermanentItemInfo(3939, 1)
			equipment.ItemStatus, equipment.ItemRoleID = game.ItemStatusActive, 7
			session.Profile.Inventory = append(session.Profile.Inventory, equipment)
			if err := server.playerStore.Save(t.Context(), session.UIN, session.Profile); err != nil {
				t.Fatal(err)
			}
			server.applyAdventurePetCourageBonus(&data, sessions)
			wantAward := test.wantBonus * ordinaryAdventureCalendarBonus()
			if got := data.Results[0].TotalFieldScore(); got != wantAward {
				t.Fatalf("equipment/pet/calendar result = %d, want %d", got, wantAward)
			}
			if test.outcome == game.GameResultWin && data.Results[0].TotalFieldScore() <= match.MaxAdventureBaseScore {
				t.Fatal("base score cap was incorrectly applied to the final reward")
			}
			if got, err := adventureBaseRankingCourage(battle, 1, test.outcome); err != nil || got != test.wantRanking {
				t.Fatalf("unboosted ranking courage = %d, %v, want %d", got, err, test.wantRanking)
			}

			settlement, err := adventureSettlementForPlayer(data, 1)
			if err != nil {
				t.Fatal(err)
			}
			prepared, err := server.prepareAdventureRoomSettlement(session, settlement)
			if err != nil {
				t.Fatal(err)
			}
			if base := prepared.settlement.Reward.RankingBaseCourage; base == nil || *base != test.wantRanking {
				t.Fatalf("prepared ranking base = %v, want %d", base, test.wantRanking)
			}
			// Keep the ordinary time tier so this test isolates the score cap.
			prepared.settlement.Reward.WholeElapsedMS = 90_000
			prepared.settlement.Reward.ShortestStageMS = 11_000
			before := session.Profile.GameInfo
			if err := server.persistAdventureRoomSettlements([]preparedAdventureRoomSettlement{prepared}); err != nil {
				t.Fatal(err)
			}
			stored, err := server.playerStore.Load(t.Context(), session.UIN)
			if err != nil {
				t.Fatal(err)
			}
			if stored.GameInfo.ExtPoint != before.ExtPoint+int64(adventureItemUseSnapshotFor(battle).apply(wantAward*2)) || stored.GameInfo.Point != before.Point {
				t.Fatalf("stored balances = %+v, want %d added courage and unchanged competitive points", stored.GameInfo, wantAward)
			}
			rankings, err := server.playerStore.PlayerRankings(t.Context(), time.Now().Add(time.Second), 100)
			if err != nil {
				t.Fatal(err)
			}
			var ranked int64
			for _, hour := range rankings.Hourly {
				for _, entry := range hour.Courage {
					if entry.UIN == session.UIN {
						ranked += entry.Change
					}
				}
			}
			if ranked != int64(test.wantRanking) {
				t.Fatalf("hourly ranking = %d, want %d without positive reward bonuses", ranked, test.wantRanking)
			}
		})
	}
}
