package match

import "testing"

func newAdventureScoreTestBattle(t *testing.T, gameID, expectedNPCDeaths uint32) *AdventureBattle {
	t.Helper()
	battle, err := NewAdventureBattleWithStage(gameID, 1601, 7, expectedNPCDeaths, 1, []AdventureParticipant{
		{PlayerID: 1, TeamID: 1}, {PlayerID: 2, TeamID: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	return battle
}

func adventureScoreTestStatistics(t *testing.T, battle *AdventureBattle, playerID uint16) AdventurePlayerStatistics {
	t.Helper()
	statistics, err := battle.PlayerStatistics(playerID)
	if err != nil {
		t.Fatal(err)
	}
	return statistics
}

func TestAdventureBaseScoreCapBoundaries(t *testing.T) {
	for _, source := range []struct {
		name   string
		record func(*AdventureBattle, uint32, uint32) error
		score  func(AdventurePlayerStatistics) uint32
		count  func(AdventurePlayerStatistics) uint32
	}{
		{"npc", func(b *AdventureBattle, score, sequence uint32) error {
			_, err := b.RecordNPCDeath(score)
			return err
		}, func(s AdventurePlayerStatistics) uint32 { return s.KillScore }, func(s AdventurePlayerStatistics) uint32 { return s.KillCount }},
		{"rescue", func(b *AdventureBattle, score, sequence uint32) error {
			return b.RecordPlayerRescue(1, score)
		}, func(s AdventurePlayerStatistics) uint32 { return s.RescueScore }, func(s AdventurePlayerStatistics) uint32 { return s.RescueCount }},
		{"saved", func(b *AdventureBattle, score, sequence uint32) error {
			_, err := b.RecordPlayerSaved(1, 2, score)
			return err
		}, func(s AdventurePlayerStatistics) uint32 { return s.RescueScore }, func(s AdventurePlayerStatistics) uint32 { return s.RescueCount }},
		{"pickup", func(b *AdventureBattle, score, sequence uint32) error {
			_, err := b.RecordPlayerItemPickup(AdventureItemPickup{PlayerID: 1, ItemID: 24001, ClientTime: sequence}, score)
			return err
		}, func(s AdventurePlayerStatistics) uint32 { return s.RewardScore }, func(s AdventurePlayerStatistics) uint32 { return s.RewardCount }},
	} {
		t.Run(source.name, func(t *testing.T) {
			for _, tc := range []struct {
				name        string
				award, want uint32
			}{
				{"above_old_cap", 200001, 200001},
				{"below", 399999, 399999}, {"exact", 400000, 400000},
				{"above", 400001, 400000}, {"uint32_max", ^uint32(0), 400000},
			} {
				t.Run(tc.name, func(t *testing.T) {
					battle := newAdventureScoreTestBattle(t, 1, 0)
					if err := source.record(battle, tc.award, 1); err != nil {
						t.Fatal(err)
					}
					statistics := adventureScoreTestStatistics(t, battle, 1)
					if source.score(statistics) != tc.want || source.count(statistics) != 1 {
						t.Fatalf("first award %d: statistics = %+v, want score %d and count 1", tc.award, statistics, tc.want)
					}
					if err := source.record(battle, 20, 2); err != nil {
						t.Fatal(err)
					}
					statistics = adventureScoreTestStatistics(t, battle, 1)
					wantSecond := min(MaxAdventureBaseScore, tc.want+20)
					if source.score(statistics) != wantSecond || source.count(statistics) != 2 {
						t.Fatalf("second award: statistics = %+v, want score %d and count 2", statistics, wantSecond)
					}
				})
			}
		})
	}
}

func TestAdventureBaseScoreCapSharesSourcesAcrossStagesPerPlayer(t *testing.T) {
	battle := newAdventureScoreTestBattle(t, 2, 1)
	if _, err := battle.RecordNPCDeath(160000); err != nil {
		t.Fatal(err)
	}
	if err := battle.RecordPlayerRescue(1, 80000); err != nil {
		t.Fatal(err)
	}
	if _, err := battle.RecordPlayerSaved(1, 2, 80000); err != nil {
		t.Fatal(err)
	}
	pickup := AdventureItemPickup{PlayerID: 1, ItemID: 24001, ClientTime: 1}
	if recorded, err := battle.RecordPlayerItemPickup(pickup, 120000); err != nil || !recorded {
		t.Fatalf("first pickup = %t/%v", recorded, err)
	}
	first := adventureScoreTestStatistics(t, battle, 1)
	if first != (AdventurePlayerStatistics{KillCount: 1, KillScore: 160000, RescueCount: 2, RescueScore: 160000, RewardCount: 1, RewardScore: 80000}) {
		t.Fatalf("combined first-stage scores = %+v", first)
	}
	second := adventureScoreTestStatistics(t, battle, 2)
	if second != (AdventurePlayerStatistics{KillCount: 1, KillScore: 160000}) {
		t.Fatalf("first player's personal rewards consumed second player's allowance: %+v", second)
	}
	transition, err := battle.PrepareNextStage(1)
	if err != nil {
		t.Fatal(err)
	}
	if err := battle.AdvanceStageWithRule(1602, 8, 1, transition.ArbitratorPlayerID, transition.Survivors); err != nil {
		t.Fatal(err)
	}
	if err := battle.RecordPlayerRescue(1, ^uint32(0)); err != nil {
		t.Fatal(err)
	}
	if _, err := battle.RecordPlayerSaved(1, 2, ^uint32(0)); err != nil {
		t.Fatal(err)
	}
	// The same pickup identity in a different map remains a distinct item.
	if recorded, err := battle.RecordPlayerItemPickup(pickup, ^uint32(0)); err != nil || !recorded {
		t.Fatalf("next-map pickup = %t/%v", recorded, err)
	}
	if _, err := battle.RecordNPCDeath(^uint32(0)); err != nil {
		t.Fatal(err)
	}
	first = adventureScoreTestStatistics(t, battle, 1)
	if first != (AdventurePlayerStatistics{KillCount: 2, KillScore: 160000, RescueCount: 4, RescueScore: 160000, RewardCount: 2, RewardScore: 80000}) {
		t.Fatalf("next stage replenished capped allowance or lost counts: %+v", first)
	}
	second = adventureScoreTestStatistics(t, battle, 2)
	if second != (AdventurePlayerStatistics{KillCount: 2, KillScore: 400000}) {
		t.Fatalf("second player's independent remaining allowance = %+v", second)
	}
	items, err := battle.CollectedItems(1)
	if err != nil || items[24001] != 2 {
		t.Fatalf("cross-map items = %v/%v", items, err)
	}

	// Starting another match for the same players must restore their allowance.
	fresh := newAdventureScoreTestBattle(t, 3, 1)
	if _, err := fresh.RecordNPCDeath(400001); err != nil {
		t.Fatal(err)
	}
	if got := adventureScoreTestStatistics(t, fresh, 1); got != (AdventurePlayerStatistics{KillCount: 1, KillScore: 400000}) {
		t.Fatalf("new battle did not reset allowance: %+v", got)
	}
}

func TestAdventureBaseScoreCapPreservesRescueLootAndStageCompletion(t *testing.T) {
	battle := newAdventureScoreTestBattle(t, 4, 1)
	if err := battle.RecordPlayerRescue(1, 400000); err != nil {
		t.Fatal(err)
	}
	if _, err := battle.RecordDeath(2); err != nil {
		t.Fatal(err)
	}
	if revived, err := battle.RecordPlayerSaved(1, 2, 400000); err != nil || !revived {
		t.Fatalf("rescue at cap = %t/%v", revived, err)
	}
	pickup := AdventureItemPickup{PlayerID: 1, ItemID: 24001, ClientTime: 1}
	if recorded, err := battle.RecordPlayerItemPickup(pickup, 400000); err != nil || !recorded {
		t.Fatalf("pickup at cap = %t/%v", recorded, err)
	}
	if recorded, err := battle.RecordPlayerItemPickup(pickup, 400000); err != nil || recorded {
		t.Fatalf("duplicate pickup at cap = %t/%v", recorded, err)
	}
	items, err := battle.CollectedItems(1)
	if err != nil || items[24001] != 1 {
		t.Fatalf("deduplicated items = %v/%v", items, err)
	}
	progress, err := battle.RecordNPCDeath(400000)
	if err != nil || !progress.Recorded || !progress.NewlyCompleted || !battle.CanAdvanceStage() {
		t.Fatalf("NPC objective at cap = %+v/%v", progress, err)
	}
	if repeated, err := battle.RecordNPCDeath(400000); err != nil || repeated.Recorded {
		t.Fatalf("completed objective recorded twice = %+v/%v", repeated, err)
	}
	transition, err := battle.PrepareNextStage(2)
	if err != nil || len(transition.Survivors) != 2 || len(transition.SettledOut) != 0 {
		t.Fatalf("capped rescuer did not restore teammate to next stage: %+v/%v", transition, err)
	}
	if got := adventureScoreTestStatistics(t, battle, 1); got != (AdventurePlayerStatistics{KillCount: 1, RescueCount: 2, RescueScore: 400000, RewardCount: 1}) {
		t.Fatalf("capped statistics = %+v", got)
	}
	if _, err := battle.RemoveParticipant(1, AdventureDepartureDisconnected); err != nil {
		t.Fatal(err)
	}
	if got := adventureScoreTestStatistics(t, battle, 1); got.RescueScore != 400000 {
		t.Fatalf("disconnect lost capped settlement statistics: %+v", got)
	}
}
