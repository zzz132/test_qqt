package probe

import (
	"fmt"
	"testing"

	"qqtang/internal/protocol/game"
)

// The literal outcomes exercise the actual start snapshot, display/wire and
// durable SQLite settlement; they do not just repeat the multiplier formula.
func TestCompetitivePopulationNoExtraXPAboveTwoDisplayAndCommit(t *testing.T) {
	for _, tc := range []struct{ humans, want uint32 }{{2, 200}, {3, 200}, {4, 200}, {5, 200}, {6, 200}, {7, 200}, {8, 200}} {
		t.Run(fmt.Sprint(tc.humans), func(t *testing.T) {
			server, actor := qqt1ExperienceFixture(t)
			profile := actor.Profile
			profile.GameInfo.Point = 2_000_000 // Outside the independent low-total bonus.
			profile.GameInfo, _ = game.ApplyCompetitiveExperience(profile.GameInfo, 0)
			actor.replaceProfile(profile)
			if err := server.playerStore.Save(t.Context(), actor.UIN, profile); err != nil {
				t.Fatal(err)
			}
			battle := qqt1ExperienceStart(t, server, actor, 27000+tc.humans, tc.humans, workbookTestTime(8), false)
			policy, ok := battle.ExperiencePolicy()
			if !ok || policy.InitialHumans != tc.humans {
				t.Fatal("initial human roster was not frozen", policy)
			}
			data := game.GameOverData{GameMode: game.SettlementGameModeCompetitive, Results: []game.GameResultData{{
				PlayerID: actor.Profile.PlayerID, Result: game.GameResultWin, Point: 100,
				Fields: []game.GameResultField{{}, {}, {Score: 100}},
			}}}
			display := server.competitiveDisplay(data, battle, actor.RoomID)
			if display.Results[0].Point != tc.want || display.Results[0].TotalFieldScore() != tc.want {
				t.Fatalf("display XP = %+v, want %d", display, tc.want)
			}
			wire, err := display.MarshalNetworkBinary()
			if err != nil {
				t.Fatal(err)
			}
			decoded, err := game.ParseGameOverData(wire)
			if err != nil || decoded.Results[0].Point != tc.want {
				t.Fatal("wire/display mismatch", decoded, err)
			}
			settlement, err := competitiveSettlementForPlayer(data, actor.Profile.PlayerID)
			if err != nil {
				t.Fatal(err)
			}
			server.applyCompetitiveEconomyRules(&settlement, battle)
			settlement.MoneyReward = 0
			prepared, err := server.prepareCompetitiveRoomSettlement(actor, settlement, 60000)
			if err != nil {
				t.Fatal(err)
			}
			batch := []preparedCompetitiveRoomSettlement{prepared}
			if err = server.persistCompetitiveRoomSettlements(batch); err != nil {
				t.Fatal(err)
			}
			stored, err := server.playerStore.Load(t.Context(), actor.UIN)
			if err != nil || batch[0].progression.AppliedPoints != tc.want || stored.GameInfo.Point != profile.GameInfo.Point+tc.want {
				t.Fatal("durable/display mismatch", stored.GameInfo, batch[0].progression, err)
			}
			if err = server.persistCompetitiveRoomSettlements(batch); err != nil {
				t.Fatal(err)
			}
			stored, err = server.playerStore.Load(t.Context(), actor.UIN)
			if err != nil || batch[0].progression.AppliedPoints != 0 || stored.GameInfo.Point != profile.GameInfo.Point+tc.want {
				t.Fatal("replayed XP changed balance", err)
			}
		})
	}
}
