package probe

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/application"
	"qqtang/internal/server/persistence"
)

func TestAdventureExperiencePenaltyOptInActualGameBeginRoster(t *testing.T) {
	server, sessions, battle, _ := adventurePenaltyParty(t, 2)
	server.config.EnableGameplayCompatibilityMode = true
	server.config.EnableAdventureExperiencePenalties = true
	server.config.EnableAdventureClearGuard = true
	actor := sessions[0]
	data, err := server.newAdventureGameData(actor, 88, mapdata.AdventureMap{ID: 1649}, actor.Profile.PlayerID, battle.Participants())
	if err != nil {
		t.Fatal(err)
	}
	if len(data.ServerAdventureCombat) != 2 {
		t.Fatal("real GAME_BEGIN omitted the time guard roster", data.ServerAdventureCombat)
	}
	for _, row := range data.ServerAdventureCombat {
		if row.UIN == 0 || row.SelectedHP == 0 {
			t.Fatal("time guard did not use the authenticated server roster", row)
		}
	}
	if err = server.freezeAdventureGuard(actor, battle, data); err != nil {
		t.Fatal(err)
	}
	if snapshot, ok := battle.AdventureGuardSnapshot(time.Now()); !ok || len(snapshot.Roster) != 2 {
		t.Fatal("generated roster did not reach the frozen battle", snapshot, ok)
	}
}

func TestAdventureExperiencePenaltyOptInConfig(t *testing.T) {
	for _, tc := range []struct {
		json string
		want bool
	}{
		{`{}`, true},
		{`{"enable_gameplay_compatibility_mode":true}`, false},
		{`{"enable_gameplay_compatibility_mode":true,"enable_adventure_experience_penalties":true}`, true},
		{`{"enable_adventure_experience_penalties":true}`, true},
	} {
		var config Config
		if err := json.Unmarshal([]byte(tc.json), &config); err != nil {
			t.Fatal(err)
		}
		if config.adventureExperiencePenaltiesEnabled() != tc.want {
			t.Fatalf("%s: deductions=%t want=%t", tc.json, config.adventureExperiencePenaltiesEnabled(), tc.want)
		}
		if config.adventureClearTimeGuardEnabled() {
			t.Fatal("time guard still requires its existing explicit switch")
		}
	}
}

func TestAdventureExperiencePenaltyOptInDurableAndDeferred(t *testing.T) {
	for _, eager := range []bool{false, true} {
		for _, enabled := range []bool{false, true} {
			for _, deferred := range []bool{false, true} {
				t.Run(fmt.Sprintf("eager_%t/enabled_%t/deferred_%t", eager, enabled, deferred), func(t *testing.T) {
					config := Config{DatabasePath: filepath.Join(t.TempDir(), "synthetic.sqlite"), EnableGameplayCompatibilityMode: true, EnableAdventureExperiencePenalties: enabled}
					server := &Server{config: config}
					if eager {
						runtime, err := loadServerPlayerRuntime(config, serverStaticResources{})
						if err != nil {
							t.Fatal(err)
						}
						server.playerStore, server.playerService = runtime.store, runtime.service
					} else {
						var err error
						server.playerStore, err = persistence.OpenPlayerStore(config.DatabasePath)
						if err != nil {
							t.Fatal(err)
						}
					}
					t.Cleanup(func() { server.playerStore.Close() })
					profile := game.DefaultPlayerProfile()
					profile.GameInfo.ExtPoint, profile.GameInfo.Point = 100000, 100000
					if err := server.playerStore.Save(t.Context(), 1, profile); err != nil {
						t.Fatal(err)
					}
					players, err := server.players()
					if err != nil {
						t.Fatal(err)
					}
					if err = players.RegisterAdventureParticipants(t.Context(), []persistence.AdventureReward{{UIN: 1, GameID: 77}}); err != nil {
						t.Fatal(err)
					}
					request := application.AdventureSettlementRequest{UIN: 1, Settlement: application.AdventureSettlement{
						Result: game.GameResultWin, AdventurePoints: 100,
						PetRound: application.PetRoundSettlement{GameID: 77},
						Reward:   &persistence.AdventureReward{UIN: 1, GameID: 77, Final: !deferred, WholeElapsedMS: 1000, ShortestStageMS: 1, ClearTimeViolated: true},
					}}
					if _, err = players.ApplyAdventureSettlements(t.Context(), []application.AdventureSettlementRequest{request}); err != nil {
						t.Fatal(err)
					}
					if deferred {
						pending, loadErr := server.playerStore.Load(t.Context(), 1)
						if loadErr != nil || pending.GameInfo.ExtPoint != 100000 {
							t.Fatal("departure settled before final result", loadErr)
						}
						if _, err = players.FinalizeDeferredAdventureRewards(t.Context(), 77, 1000, 1, true); err != nil {
							t.Fatal(err)
						}
					}
					want := int64(100060)
					if enabled {
						want = 99700 // 100 courage x30% x-10, applied once.
					}
					for range 2 {
						if deferred {
							_, err = players.FinalizeDeferredAdventureRewards(t.Context(), 77, 1000, 1, true)
						} else {
							_, err = players.ApplyAdventureSettlements(t.Context(), []application.AdventureSettlementRequest{request})
						}
						if err != nil {
							t.Fatal(err)
						}
						got, loadErr := server.playerStore.Load(t.Context(), 1)
						if loadErr != nil || got.GameInfo.ExtPoint != want || got.GameInfo.Point != 100000 || got.BanActive(time.Now()) {
							t.Fatalf("reward/replay/ban: got=%+v want=%d err=%v", got.GameInfo, want, loadErr)
						}
					}
					if !server.config.EnableGameplayCompatibilityMode {
						t.Fatal("reward opt-in switched off gameplay compatibility")
					}
				})
			}
		}
	}
}

func TestAdventureExperiencePenaltyOptInCompletedEvidenceAndDisplay(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		for _, finish := range []string{"in_progress", "completed", "all_dead", "all_left", "contest"} {
			t.Run(fmt.Sprintf("enabled_%t/%s", enabled, finish), func(t *testing.T) {
				server, session, battle := guardTestServer(t)
				server.config.EnableGameplayCompatibilityMode = true
				server.config.EnableAdventureExperiencePenalties = enabled
				roster := []game.AdventureCombatSelection{{UIN: 1, PlayerID: 1, SelectedHP: 1}, {UIN: 2, PlayerID: 2, SelectedHP: 1}}
				if finish == "contest" {
					server.contestRooms = map[uint16]*contestPlan{7: {UIN: 1}}
				}
				if err := server.enforceAdventureGuardHP(session, 77, 1601, roster); err != nil {
					t.Fatal("experience-only switch restored HP admission bans", err)
				}
				if err := server.freezeAdventureGuard(session, battle, game.GameBeginData{GameID: 77, MapID: 1601, ServerAdventureCombat: roster}); err != nil {
					t.Fatal(err)
				}
				switch finish {
				case "completed", "contest":
					if _, err := battle.PrepareNextStage(1); err != nil {
						t.Fatal(err)
					}
					battle.FreezeCompletedStageClock()
				case "all_dead", "all_left":
					for _, id := range []uint16{1, 2} {
						var err error
						if finish == "all_dead" {
							_, err = battle.RecordDeath(id)
						} else {
							_, err = battle.RemoveParticipant(id, match.AdventureDepartureLeftMatch)
						}
						if err != nil {
							t.Fatal(err)
						}
					}
				}
				if err := server.enforceAdventureGuardTime(session, battle); err != nil {
					t.Fatal(err)
				}
				want := enabled && finish == "completed"
				if battle.ClearTimeViolated() != want {
					t.Fatalf("clear evidence=%t want=%t", battle.ClearTimeViolated(), want)
				}
				if finish == "completed" {
					data := game.GameOverData{GameMode: game.SettlementGameModeAdventure, Results: []game.GameResultData{{PlayerID: 1, Result: game.GameResultWin, Fields: (game.AdventureResultStatistics{KillScore: 100}).GameResultFields()}}}
					got := server.adventureRewardDisplay(data, battle)
					// Compatibility mode keeps the ordinary 30% short tier instead of
					// the penalty. The whole-party active-item rule is not a penalty
					// and still scales this ordinary credit by 130%.
					wantDisplay := adventureItemUseSnapshotFor(battle).apply(30)
					if enabled {
						wantDisplay = 0
					}
					if got.Results[0].TotalFieldScore() != wantDisplay {
						t.Fatalf("display=%d want=%d", got.Results[0].TotalFieldScore(), wantDisplay)
					}
				}
				for _, uin := range []uint32{1, 2} {
					profile, err := server.playerStore.Load(t.Context(), uin)
					if err != nil || profile.BanActive(time.Now()) {
						t.Fatal("experience-only rule banned a participant", uin, err)
					}
				}
			})
		}
	}
}
