package probe

import (
	"testing"
	"time"

	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
)

func TestAdventureClearGuardDoesNotTreatFailureOrExitAsCompletion(t *testing.T) {
	for _, finish := range []string{"in_progress", "all_dead", "all_left"} {
		t.Run(finish, func(t *testing.T) {
			server, session, battle := guardTestServer(t)
			if err := battle.FreezeAdventureGuard(77, []game.AdventureCombatSelection{{UIN: 1, PlayerID: 1, SelectedHP: 700}, {UIN: 2, PlayerID: 2, SelectedHP: 300}}, false); err != nil {
				t.Fatal(err)
			}
			for _, id := range []uint16{1, 2} {
				if finish == "all_dead" {
					if _, err := battle.RecordDeath(id); err != nil {
						t.Fatal(err)
					}
				}
				if finish == "all_left" {
					if _, err := battle.RemoveParticipant(id, match.AdventureDepartureLeftMatch); err != nil {
						t.Fatal(err)
					}
				}
			}
			if err := server.enforceAdventureGuardTimeAt(session, battle, time.Now()); err != nil {
				t.Fatalf("non-completion triggered time punishment: %v", err)
			}
			if battle.ClearTimeViolated() {
				t.Fatal("non-completion marked as a fast clear")
			}
			for _, uin := range []uint32{1, 2} {
				profile, err := server.playerStore.Load(t.Context(), uin)
				if err != nil || profile.BanActive(time.Now()) {
					t.Fatalf("non-completion banned %d: %v", uin, err)
				}
			}
		})
	}
}

func TestAdventureClearPenaltyDisplayDoesNotAddUnsignedRewardToWinnerOrHideLoss(t *testing.T) {
	data := game.GameOverData{GameMode: game.SettlementGameModeAdventure, Results: []game.GameResultData{
		{PlayerID: 1, Result: game.GameResultWin, Fields: []game.GameResultField{{Count: 1, Score: 100}}},
		{PlayerID: 2, Result: game.GameResultLoss, Fields: []game.GameResultField{{Count: 1, Score: 100}}},
	}}
	// This successful stage is above the old eleven-second tier but below a
	// map-specific minimum. Both wire display and durable reward must use it.
	display := adventureRewardDisplayWithClock(data, 3, 90000, 20000, true)
	if display.Results[0].TotalFieldScore() != 0 || display.Results[1].TotalFieldScore() != 300 || data.Results[0].TotalFieldScore() != 100 {
		t.Fatal("penalty leaked as unsigned award or changed loss/base", display, data)
	}
	display = adventureRewardDisplayWithClock(data, 3, 1000, 1, true)
	if display.Results[0].TotalFieldScore() != 0 || display.Results[1].TotalFieldScore() != 90 {
		t.Fatal(display)
	}
}

func TestAdventureClearPenaltyFlowsFromCompletedBattleToDurableReward(t *testing.T) {
	server, sessions, battle, _ := adventurePenaltyParty(t, 1)
	server.config.EnableAdventureClearGuard = true
	actor := sessions[0]
	if err := battle.FreezeAdventureGuard(88, []game.AdventureCombatSelection{{UIN: actor.UIN, PlayerID: actor.Profile.PlayerID, SelectedHP: 2100}}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := battle.RecordNPCDeath(100); err != nil {
		t.Fatal(err)
	}
	if err := server.enforceAdventureGuardTime(actor, battle); err != nil {
		t.Fatal(err)
	}
	if _, err := battle.BeginFinalStageVictory(); err != nil {
		t.Fatal(err)
	}
	resolution, err := battle.FinalizePendingVictory()
	if err != nil {
		t.Fatal(err)
	}
	data, err := adventureFinalGameOverData(battle, resolution, 0xffffffff)
	if err != nil {
		t.Fatal(err)
	}
	server.applyAdventurePetCourageBonus(&data, sessions, battle)
	settlement, err := adventureSettlementForPlayer(data, actor.Profile.PlayerID)
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := server.prepareAdventureRoomSettlement(actor, settlement)
	if err != nil {
		t.Fatal(err)
	}
	if prepared.settlement.Reward == nil || !prepared.settlement.Reward.ClearTimeViolated {
		t.Fatal("battle evidence did not reach settlement")
	}
	display := adventureRewardDisplay(data, battle)
	if display.Results[0].TotalFieldScore() != 0 {
		t.Fatal("client could add a positive reward")
	}
	if err := server.persistAdventureRoomSettlements([]preparedAdventureRoomSettlement{prepared}); err != nil {
		t.Fatal(err)
	}
	profile, err := server.playerStore.Load(t.Context(), actor.UIN)
	// 100 kill courage -> 150 victory courage, existing calendar bonus,
	// then ordinary short-run 30%; replace that final award by -10 times.
	want := int64(100000 - 450*ordinaryAdventureCalendarBonus())
	if err != nil || profile.GameInfo.ExtPoint != want || profile.GameInfo.Point != 100000 || profile.BanActive(time.Now()) {
		t.Fatal("wrong final balance/ban", profile.GameInfo, want, err)
	}
	if err := server.persistAdventureRoomSettlements([]preparedAdventureRoomSettlement{prepared}); err != nil {
		t.Fatal(err)
	}
	profile, err = server.playerStore.Load(t.Context(), actor.UIN)
	if err != nil || profile.GameInfo.ExtPoint != want {
		t.Fatal("duplicate final settlement charged again", err)
	}
}
