package probe

import (
	"bytes"
	"reflect"
	"testing"

	"qqtang/internal/game/adventurereward"
	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
)

func TestAdventureRewardDisplayTimeMatchesDurableSettlement(t *testing.T) {
	for _, tc := range []struct {
		name              string
		elapsed, shortest uint32
		outcome           game.GameResultCode
		want              uint32
		penalty           bool
	}{
		{"loss_before_40s", 39999, 0, game.GameResultLoss, 14394, false},
		{"loss_at_40s", 40000, 0, game.GameResultLoss, 47980, false},
		{"win_before_40s", 39999, 11000, game.GameResultWin, 30844, false},
		{"win_at_40s", 40000, 11000, game.GameResultWin, 102816, false},
		// This fixture is mechanical route3: >5min doubles once. The old
		// 10/25/50/80 thresholds never add another tier on top of that.
		{"loss_before_10min", 599999, 0, game.GameResultLoss, 68544, false},
		{"loss_at_10min", 600000, 0, game.GameResultLoss, 68544, false},
		{"loss_after_10min", 600001, 0, game.GameResultLoss, 68544, false},
		{"win_at_10min", 600000, 11000, game.GameResultWin, 146880, false},
		{"win_after_10min", 600001, 11000, game.GameResultWin, 146880, false},
		{"win_before_25min", 1499999, 11000, game.GameResultWin, 146880, false},
		{"win_at_25min", 1500000, 11000, game.GameResultWin, 146880, false},
		{"win_before_50min", 2999999, 11000, game.GameResultWin, 146880, false},
		{"win_at_50min", 3000000, 11000, game.GameResultWin, 146880, false},
		{"loss_at_50min", 3000000, 0, game.GameResultLoss, 68544, false},
		{"win_before_80min", 4799999, 11000, game.GameResultWin, 146880, false},
		{"win_at_80min", 4800000, 11000, game.GameResultWin, 146880, false},
		{"loss_at_80min", 4800000, 0, game.GameResultLoss, 68544, false},
		{"win_after_80min", 4800001, 11000, game.GameResultWin, 146880, false},
		{"win_below_35s_penalty", 34999, 11000, game.GameResultWin, 0, true},
		{"loss_below_35s_no_whole_penalty", 34999, 0, game.GameResultLoss, 14394, false},
		{"loss_stage_at_5s_no_penalty", 40000, 5000, game.GameResultLoss, 47980, false},
		{"win_stage_at_5s_penalty", 40000, 5000, game.GameResultWin, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server, sessions, _, _ := adventurePenaltyParty(t, 1)
			actor := sessions[0]
			battle, err := match.NewAdventureBattle(88, 1612, actor.Profile.PlayerID, []match.AdventureParticipant{{PlayerID: actor.Profile.PlayerID, TeamID: 1}})
			if err != nil {
				t.Fatal(err)
			}
			server.battles[88] = battle
			if err := battle.SetCourageRewardPolicy(adventurereward.ForMap(1612, 3, "2026-10-05")); err != nil {
				t.Fatal(err)
			}
			data := game.GameOverData{Time: 123, GameMode: game.SettlementGameModeAdventure, Results: []game.GameResultData{{
				PlayerID: actor.Profile.PlayerID, Result: tc.outcome, Point: 123,
				Fields: (game.AdventureResultStatistics{KillCount: 8, KillScore: 5320, RewardCount: 2, RewardScore: 2840}).GameResultFields(),
			}}}
			applyAdventureOutcomeCourageMultiplier(&data)
			original, err := data.MarshalNetworkBinary()
			if err != nil {
				t.Fatal(err)
			}
			data.AdventureBalanceBefore = map[uint16]int64{actor.Profile.PlayerID: actor.Profile.GameInfo.ExtPoint}
			tc.want *= 2 // This fixture starts below one billion courage.
			// This battle used no active prop, so the whole-party rule adds its
			// 130% after the ordinary low-balance doubling.
			tc.want = uint32(uint64(tc.want) * uint64(adventurereward.ItemUseExperiencePercent(0)) / 100)
			policy := battle.CourageRewardPolicy()
			display := adventureRewardDisplayWithPolicy(data, adventureDisplayAward{
				multiplier: policy.Multiplier(), elapsedMS: tc.elapsed, shortestStageMS: tc.shortest,
				penaltiesEnabled: true, routeID: policy.RouteID, itemUse: adventureItemUseSnapshotFor(battle),
			})
			if got := display.Results[0].TotalFieldScore(); got != tc.want {
				t.Fatalf("display total=%d want=%d", got, tc.want)
			}
			if display.Results[0].Point != 0 {
				t.Fatal("wire points can credit competitive XP")
			}
			for i, field := range display.Results[0].Fields {
				if field.Count != data.Results[0].Fields[i].Count {
					t.Fatal("display changed action count")
				}
			}
			encoded, err := display.MarshalNetworkBinary()
			if err != nil {
				t.Fatal(err)
			}
			decoded, err := game.ParseGameOverData(encoded)
			if err != nil || decoded.Results[0].TotalFieldScore() != tc.want {
				t.Fatalf("wire total differs: %+v %v", decoded, err)
			}
			after, err := data.MarshalNetworkBinary()
			if err != nil || !bytes.Equal(original, after) {
				t.Fatal("display changed original settlement bytes", err)
			}

			settlement, err := adventureSettlementForPlayer(data, actor.Profile.PlayerID)
			if err != nil {
				t.Fatal(err)
			}
			prepared, err := server.prepareAdventureRoomSettlement(actor, settlement)
			if err != nil {
				t.Fatal(err)
			}
			prepared.settlement.Reward.WholeElapsedMS = tc.elapsed
			prepared.settlement.Reward.ShortestStageMS = tc.shortest
			before := actor.Profile.GameInfo
			if err := server.persistAdventureRoomSettlements([]preparedAdventureRoomSettlement{prepared}); err != nil {
				t.Fatal(err)
			}
			profile, err := server.playerStore.Load(t.Context(), actor.UIN)
			if err != nil {
				t.Fatal(err)
			}
			if tc.penalty {
				if profile.GameInfo.ExtPoint >= before.ExtPoint {
					t.Fatal("penalty did not deduct actual balance")
				}
			} else if profile.GameInfo.ExtPoint-before.ExtPoint != int64(tc.want) {
				t.Fatalf("actual award=%d display=%d", profile.GameInfo.ExtPoint-before.ExtPoint, tc.want)
			}
			if profile.GameInfo.Point != before.Point || profile.GameInfo.Degree != before.Degree {
				t.Fatal("adventure changed competitive progression")
			}
		})
	}
}

func TestAdventureRewardDisplayTimeRemainderAndSaturation(t *testing.T) {
	for _, tc := range []struct {
		name          string
		kill, reward  uint32
		multiplier    float64
		elapsed, want uint32
	}{
		{"forest_fractional_map_rows_round_once", 1, 1, 1.5, 40000, 3},
		{"forest_fractional_map_short_time_round_once", 101, 0, 1.5, 39999, 45},
		{"forest_fractional_map_full_route", 143877, 0, 1.5, 40000, 215815},
		{"reported_values_conditional_short_run", 532, 284, 6, 39999, 1468},
		{"fractional_rows_one_total_rounding", 1, 1, 6, 39999, 3},
		{"no_map_bonus", 532, 284, 1, 39999, 244},
		{"no_10min_time_bonus", 1, 0, 1, 600000, 1},
		{"no_10min_time_bonus_with_fractional_map", 1, 1, 1.5, 600000, 3},
		{"no_50min_time_bonus_with_fractional_map", 1, 0, 1.5, 3000000, 1},
		{"map_before_time_without_early_saturation", 2000000000, 0, 6, 39999, 3600000000},
		{"saturate_final_total", 2000000000, 0, 6, 600001, ^uint32(0)},
		{"zero", 0, 0, 6, 39999, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := game.GameOverData{GameMode: game.SettlementGameModeAdventure, Results: []game.GameResultData{{
				PlayerID: 1, Result: game.GameResultLoss,
				Fields: (game.AdventureResultStatistics{KillScore: tc.kill, RewardScore: tc.reward}).GameResultFields(),
			}}}
			display := adventureRewardDisplayWithClock(data, tc.multiplier, tc.elapsed, 0)
			if got := display.Results[0].TotalFieldScore(); got != tc.want {
				t.Fatalf("total=%d want=%d", got, tc.want)
			}
			display.Results[0].Fields[0].Score++
			if data.Results[0].Fields[0].Score != tc.kill {
				t.Fatal("display aliases original scores")
			}
		})
	}
}

func TestAdventureRewardDisplayLeavesCompetitiveWireUnchanged(t *testing.T) {
	_, _, battle, _ := adventurePenaltyParty(t, 1)
	data := game.GameOverData{Time: 123, GameMode: game.SettlementGameModeCompetitive, Results: []game.GameResultData{{
		PlayerID: 1, Result: game.GameResultWin, Point: 987,
		Fields: (game.AdventureResultStatistics{KillCount: 8, KillScore: 532, RewardScore: 284}).GameResultFields(),
	}}}
	before, err := data.MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	for _, display := range []game.GameOverData{
		adventureRewardDisplay(data, battle),
		adventureRewardDisplay(data, nil),
		adventureRewardDisplayWithClock(data, 6, 39999, 5000),
	} {
		after, err := display.MarshalNetworkBinary()
		if err != nil || !bytes.Equal(before, after) || !reflect.DeepEqual(data, display) {
			t.Fatal("adventure-only projection changed competitive packet", err)
		}
	}
}

func TestAdventureRewardDisplayReadsActualBattleClockAndMapPolicy(t *testing.T) {
	battle, err := match.NewAdventureBattle(88, 1612, 1, []match.AdventureParticipant{{PlayerID: 1, TeamID: 1}})
	if err != nil {
		t.Fatal(err)
	}
	if err := battle.SetCourageRewardPolicy(adventurereward.ForMap(1612, 3, "2026-10-05")); err != nil {
		t.Fatal(err)
	}
	if _, err := battle.RecordDeath(1); err != nil {
		t.Fatal(err)
	}
	if battle.ElapsedMilliseconds() >= 40000 || battle.ShortestCompletedStageMilliseconds() != 0 {
		t.Fatal("fixture must fail without completing a stage in under 40 seconds")
	}
	data := game.GameOverData{GameMode: game.SettlementGameModeAdventure, Results: []game.GameResultData{{
		PlayerID: 1, Result: game.GameResultLoss,
		Fields: (game.AdventureResultStatistics{KillCount: 8, KillScore: 532, RewardScore: 284}).GameResultFields(),
	}}}
	display := adventureRewardDisplay(data, battle)
	// (532+284) x the frozen route-3/daily x6 policy x the 30% short tier is
	// 1468; the battle consumed no prepared prop, so the whole-party snapshot
	// adds its 130% exactly as the durable settlement does.
	want := adventureItemUseSnapshotFor(battle).apply(2056)
	if got := display.Results[0].TotalFieldScore(); got != want {
		t.Fatalf("real battle projection=%d want=%d", got, want)
	}
}
