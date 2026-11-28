package probe

import (
	"testing"

	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
)

// Use the production display/prepare/SQLite path: one authenticated player,
// optionally against virtual AI, must receive the same 80% XP shown on screen.
func TestSoloCompetitiveExperiencePreviewAndDurableRewards(t *testing.T) {
	for _, boss := range []bool{false, true} {
		name := "one_human_with_AI"
		if boss {
			name = "solo_boss"
		}
		t.Run(name, func(t *testing.T) {
			server, actor := qqt1ExperienceFixture(t)
			profile := actor.Profile
			profile.GameInfo.Point = 2_000_000 // Outside the independent low-balance double.
			profile.GameInfo.Money = 100
			profile.GameInfo, _ = game.ApplyCompetitiveExperience(profile.GameInfo, 0)
			actor.replaceProfile(profile)
			if err := server.playerStore.Save(t.Context(), actor.UIN, profile); err != nil {
				t.Fatal(err)
			}
			humans := uint32(2) // The ordinary constructor requires two actors.
			if boss {
				humans = 1
			}
			battle := qqt1ExperienceStart(t, server, actor, 26020, humans, workbookTestTime(8), boss)
			if !boss {
				// AI is an opponent, not a second authenticated human or recipient.
				participants := []match.CompetitiveParticipant{battle.Participants()[0], {
					PlayerID: competitiveAIFirstPlayerID, RoleID: 1, TeamID: 2,
					Source: match.CompetitiveParticipantVirtualAI,
				}}
				var err error
				battle, err = match.NewCompetitiveBattle(26020, battle.MapID(), 1, participants)
				if err != nil {
					t.Fatal(err)
				}
				// Replacing the fixture battle must retain its full-round clock.
				setCompetitiveElapsedForTest(t, battle, 60_000)
				battle.PinExperiencePolicy(workbookTestTime(8), server.buildWorkbookExperiencePolicy)
				server.competitiveBattles[actor.CurrentGameID] = battle
			}
			policy, _ := battle.ExperiencePolicy()
			if policy.InitialHumans != 1 {
				t.Fatalf("AI changed authenticated human count: %+v", policy)
			}
			data := game.GameOverData{GameMode: game.SettlementGameModeCompetitive, Results: []game.GameResultData{{
				PlayerID: actor.Profile.PlayerID, Result: game.GameResultWin, Point: 100,
				Fields: []game.GameResultField{{}, {}, {Score: 100}},
			}}}
			wantXP := uint32(160) // Ordinary weekday: base 100 * 2 * 80%.
			if boss {
				wantXP = 80 // Boss keeps its independently configured base x1.
			}
			display := server.competitiveDisplay(data, battle, actor.RoomID)
			if display.Results[0].Point != wantXP || display.Results[0].TotalFieldScore() != wantXP {
				t.Fatalf("want 80%% XP=%d: display %+v", wantXP, display)
			}
			wire, err := display.MarshalNetworkBinary()
			if err != nil {
				t.Fatal(err)
			}
			decoded, err := game.ParseGameOverData(wire)
			if err != nil || decoded.Results[0].Point != wantXP {
				t.Fatalf("wire preview: %+v %v", decoded, err)
			}
			settlement, err := competitiveSettlementForPlayer(data, actor.Profile.PlayerID)
			if err != nil {
				t.Fatal(err)
			}
			// Simulate already-authorized pickups; the existing item validation
			// and drop authority tests remain responsible for their source.
			settlement.MoneyReward = 8
			settlement.CollectedItems = map[uint32]uint32{22: 2}
			server.applyCompetitiveEconomyRules(&settlement, battle)
			item, err := server.prepareCompetitiveRoomSettlement(actor, settlement, 0)
			if err != nil {
				t.Fatal(err)
			}
			batch := []preparedCompetitiveRoomSettlement{item}
			if err := server.persistCompetitiveRoomSettlements(batch); err != nil {
				t.Fatal(err)
			}
			got, err := server.playerStore.Load(t.Context(), actor.UIN)
			wantMoney := uint32(158) // 8 scene sugar + 50 normal win reward.
			if boss {
				wantMoney = 108 // Boss retains its scene-only currency policy.
			}
			if err != nil || got.GameInfo.Point != 2_000_000+wantXP || batch[0].progression.AppliedPoints != wantXP || got.GameInfo.Money != wantMoney {
				t.Fatalf("durable XP/money: %+v progression %+v err %v", got.GameInfo, batch[0].progression, err)
			}
			if len(got.Inventory) != 1 || got.Inventory[0].ItemID != 22 || got.Inventory[0].NumOfItem != 2 {
				t.Fatalf("solo pickup was not credited: %+v", got.Inventory)
			}
			if err := server.persistCompetitiveRoomSettlements(batch); err != nil {
				t.Fatal(err)
			}
			again, err := server.playerStore.Load(t.Context(), actor.UIN)
			if err != nil || again.GameInfo.Point != got.GameInfo.Point || again.GameInfo.Money != got.GameInfo.Money || again.Inventory[0].NumOfItem != 2 || batch[0].progression.AppliedPoints != 0 {
				t.Fatalf("duplicate settlement awarded twice: %+v %v", again.GameInfo, err)
			}
		})
	}
}
