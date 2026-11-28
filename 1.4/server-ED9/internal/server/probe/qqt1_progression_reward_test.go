package probe

import (
	"bytes"
	"fmt"
	"testing"

	"qqtang/internal/protocol/game"
)

func TestProgressionBonusAdventurePreviewWireAndSQLite(t *testing.T) {
	for _, balance := range []int64{-100, 999_999_999, 1_000_000_000, 1_000_000_001} {
		t.Run(fmt.Sprint(balance), func(t *testing.T) {
			server, sessions, _, _ := adventurePenaltyParty(t, 1)
			actor := sessions[0]
			stored := actor.Profile
			stored.GameInfo.ExtPoint = balance
			if err := server.playerStore.Save(t.Context(), actor.UIN, stored); err != nil {
				t.Fatal(err)
			}
			// Deliberately keep the session below the threshold: the database,
			// not this stale cached balance, decides display and actual credit.
			data := game.GameOverData{GameMode: game.SettlementGameModeAdventure, Results: []game.GameResultData{{
				PlayerID: actor.Profile.PlayerID, Result: game.GameResultWin,
				Fields: (game.AdventureResultStatistics{KillCount: 1, KillScore: 100}).GameResultFields(),
			}}}
			server.applyAdventurePetCourageBonus(&data, sessions)
			before, err := data.MarshalNetworkBinary()
			if err != nil {
				t.Fatal(err)
			}
			plain := data
			plain.AdventureBalanceBefore = nil
			same, err := plain.MarshalNetworkBinary()
			if err != nil || !bytes.Equal(before, same) {
				t.Fatal("server-only metadata changed protocol", err)
			}
			decoded, err := game.ParseGameOverData(before)
			if err != nil || decoded.AdventureBalanceBefore != nil {
				t.Fatal("wire supplied trusted threshold", err)
			}
			want := uint32(100) * ordinaryAdventureCalendarBonus()
			if balance < 1_000_000_000 {
				want *= 2
			}
			// The fixture journey consumed no prepared prop: display and durable
			// credit both carry the whole-party 130% snapshot.
			itemUse := server.adventureItemUseSnapshotForGame(88)
			want = itemUse.apply(want)
			display := adventureRewardDisplayWithPolicy(data, adventureDisplayAward{
				multiplier: 1, elapsedMS: 90_000, shortestStageMS: 11_000, penaltiesEnabled: true, itemUse: itemUse,
			})
			if display.Results[0].TotalFieldScore() != want || data.AdventureBalanceBefore[actor.Profile.PlayerID] != balance {
				t.Fatal("preview threshold/award", display, want)
			}
			commit, err := adventureSettlementForPlayer(data, actor.Profile.PlayerID)
			if err != nil {
				t.Fatal(err)
			}
			item, err := server.prepareAdventureRoomSettlement(actor, commit)
			if err != nil {
				t.Fatal(err)
			}
			item.settlement.Reward.WholeElapsedMS, item.settlement.Reward.ShortestStageMS = 90_000, 11_000
			if err := server.persistAdventureRoomSettlements([]preparedAdventureRoomSettlement{item}); err != nil {
				t.Fatal(err)
			}
			got, err := server.playerStore.Load(t.Context(), actor.UIN)
			if err != nil || got.GameInfo.ExtPoint != balance+int64(want) || got.GameInfo.Point != stored.GameInfo.Point {
				t.Fatal("display and durable balance differ", got.GameInfo, want, err)
			}
		})
	}
}

func TestProgressionBonusWorkbookSceneAndSolo(t *testing.T) {
	for _, tc := range []struct {
		humans int
		want   uint32
	}{{0, 0}, {1, 20}, {2, 20}, {8, 20}} {
		effects := competitivePointEffects{ScenePoints: 99, WorkbookReward: &workbookExperienceReward{scene: 20}}
		effects.WorkbookReward.policy.Humans = uint32(tc.humans)
		if got := progressionScenePoints(effects); got != tc.want {
			t.Fatal(tc, got)
		}
	}
	if got := progressionScenePoints(competitivePointEffects{ScenePoints: 7}); got != 7 {
		t.Fatal(got)
	}
}

func TestProgressionBonusCompetitivePreviewFreshThresholdAndCommit(t *testing.T) {
	for _, balance := range []uint32{999_999, 1_000_000, 1_000_001} {
		t.Run(fmt.Sprint(balance), func(t *testing.T) {
			server, actor := qqt1ExperienceFixture(t)
			stored := actor.Profile
			stored.GameInfo.Point = balance
			stored.GameInfo, _ = game.ApplyCompetitiveExperience(stored.GameInfo, 0)
			if err := server.playerStore.Save(t.Context(), actor.UIN, stored); err != nil {
				t.Fatal(err)
			}
			battle := qqt1ExperienceStart(t, server, actor, 1600, 3, workbookTestTime(8), false)
			data := game.GameOverData{GameMode: game.SettlementGameModeCompetitive, Results: []game.GameResultData{{
				PlayerID: actor.Profile.PlayerID, Result: game.GameResultWin, Point: 100,
				Fields: []game.GameResultField{{}, {}, {Score: 100}},
			}}}
			want := uint32(220) // Thursday ordinary x2, three humans x1.1.
			if balance < 1_000_000 {
				want = 440
			}
			display := server.competitiveDisplay(data, battle, actor.RoomID)
			if display.Results[0].Point != want || display.Results[0].TotalFieldScore() != want {
				t.Fatal("stale session changed preview eligibility", display, want)
			}
			batch := qqt1ExperienceCommit(t, server, actor, battle, 100)
			if err := server.persistCompetitiveRoomSettlements(batch); err != nil {
				t.Fatal(err)
			}
			if batch[0].progression.AppliedPoints != want || batch[0].profile.GameInfo.Point != balance+want {
				t.Fatal("durable bonus differs from display", batch[0].progression, want)
			}
			if err := server.persistCompetitiveRoomSettlements(batch); err != nil || batch[0].progression.AppliedPoints != 0 {
				t.Fatal("replay credited twice", batch, err)
			}
		})
	}
}
