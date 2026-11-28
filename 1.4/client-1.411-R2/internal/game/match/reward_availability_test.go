package match

import (
	"sync"
	"testing"
	"time"

	"qqtang/internal/clientdata/sceneelement"
)

func TestRewardAvailabilityRecoveryDoesNotBackfill(t *testing.T) {
	a := &RewardAvailability{}
	t0 := time.Unix(1000, 0)
	if a.Allows(t0) {
		t.Fatal("unverified participant earned rewards")
	}
	a.Refresh(t0, t0.Add(3*time.Second))
	a.Refresh(t0.Add(time.Second), t0.Add(4*time.Second))
	a.Refresh(t0.Add(10*time.Second), t0.Add(13*time.Second))
	if a.Allows(t0.Add(4*time.Second)) || a.Allows(t0.Add(9*time.Second)) {
		t.Fatal("heartbeat gap credited")
	}
	if got := a.Duration(t0, t0.Add(11*time.Second)); got != 5*time.Second {
		t.Fatalf("eligible duration=%s", got)
	}
	a.Suspend(t0.Add(11 * time.Second))
	if a.Allows(t0.Add(11*time.Second)) || !a.Allows(t0.Add(time.Second)) {
		t.Fatal("suspend lost history or retained future entitlement")
	}
	a.Refresh(t0.Add(12*time.Second), t0.Add(15*time.Second))
	if a.Allows(t0.Add(11500 * time.Millisecond)) {
		t.Fatal("recovery refilled a suspended interval")
	}
}

func TestRewardAvailabilityStageNeedsNewProof(t *testing.T) {
	a := &RewardAvailability{}
	t0 := time.Unix(1000, 0)
	a.Refresh(t0, t0.Add(3*time.Second))
	a.BeginStage(t0.Add(time.Second))
	a.RefreshProof(t0.Add(2*time.Second), t0.Add(5*time.Second), t0)
	if a.Allows(t0.Add(2 * time.Second)) {
		t.Fatal("old-stage proof restored entitlement")
	}
	a.RefreshProof(t0.Add(3*time.Second), t0.Add(6*time.Second), t0.Add(3*time.Second))
	if !a.Allows(t0.Add(4*time.Second)) || a.Duration(t0, t0.Add(4*time.Second)) != 2*time.Second {
		t.Fatal("new-stage proof/history incorrect")
	}
}

func TestRewardAvailabilityBoundedConcurrentHistory(t *testing.T) {
	a := &RewardAvailability{}
	t0 := time.Unix(1000, 0)
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 1000; j++ {
				a.Refresh(t0, t0.Add(time.Second))
				a.Allows(t0)
				a.Duration(t0, t0.Add(2*time.Second))
			}
		}()
	}
	wg.Wait()
	for i := 1; i <= maxRewardAvailabilitySpans; i++ {
		start := t0.Add(time.Duration(2*i) * time.Second)
		a.Refresh(start, start.Add(time.Second))
	}
	if len(a.spans) != maxRewardAvailabilitySpans {
		t.Fatal("unbounded history")
	}
	if a.Allows(t0.Add(2 * maxRewardAvailabilitySpans * time.Second)) {
		t.Fatal("overflow must fail closed")
	}
}

func TestRewardAvailabilityAdventureEventsAndRecovery(t *testing.T) {
	b, err := NewAdventureBattle(7, 1601, 1, []AdventureParticipant{{PlayerID: 1, TeamID: 1}, {PlayerID: 2, TeamID: 1}})
	if err != nil {
		t.Fatal(err)
	}
	b.EnableRewardAvailability()
	healthy, recovering := b.RewardAvailability(1), b.RewardAvailability(2)
	now := time.Now()
	healthy.Refresh(now.Add(-time.Second), now.Add(time.Minute))
	if _, err = b.RecordNPCDeath(100); err != nil {
		t.Fatal(err)
	}
	if err = b.RecordPlayerRescue(2, 50); err != nil {
		t.Fatal(err)
	}
	pickup := AdventureItemPickup{PlayerID: 2, ItemID: 20052, ClientTime: 1, PosX: 10, PosY: 10}
	if recorded, err := b.RecordPlayerItemPickup(pickup, 20); err != nil || !recorded {
		t.Fatal(recorded, err)
	}
	s1, _ := b.PlayerStatistics(1)
	s2, _ := b.PlayerStatistics(2)
	items, _ := b.CollectedItems(2)
	if s1.KillScore != 100 || s2.KillScore != 0 || s2.RescueScore != 0 || len(items) != 0 {
		t.Fatalf("unobservable rewards: %+v %+v %v", s1, s2, items)
	}
	now = time.Now()
	recovering.Refresh(now, now.Add(time.Minute))
	if recorded, err := b.RecordPlayerItemPickup(pickup, 20); err != nil || recorded {
		t.Fatal("blocked event replayed", recorded, err)
	}
	pickup.ClientTime = 2
	if _, err = b.RecordPlayerItemPickup(pickup, 20); err != nil {
		t.Fatal(err)
	}
	if _, err = b.RecordNPCDeath(100); err != nil {
		t.Fatal(err)
	}
	if err = b.RecordPlayerRescue(2, 50); err != nil {
		t.Fatal(err)
	}
	s1, _ = b.PlayerStatistics(1)
	s2, _ = b.PlayerStatistics(2)
	items, _ = b.CollectedItems(2)
	if s1.KillScore != 200 || s2.KillScore != 100 || s2.RescueScore != 50 || s2.RewardScore != 20 || items[20052] != 1 {
		t.Fatalf("recovery backfilled: %+v %+v %v", s1, s2, items)
	}
	recovering.Suspend(time.Now())
	if _, err = b.RecordNPCDeath(100); err != nil {
		t.Fatal(err)
	}
	s2, _ = b.PlayerStatistics(2)
	if s2.KillScore != 100 {
		t.Fatal("suspension changed previously earned courage")
	}
}

func TestRewardAvailabilityCompetitivePickupsAndTime(t *testing.T) {
	b, err := NewCompetitiveBattleWithRuleConfig(1, 11, 1, []CompetitiveParticipant{{PlayerID: 1, RoleID: 1, TeamID: 1}, {PlayerID: 2, RoleID: 2, TeamID: 2}}, CompetitiveRuleConfig{InitialSceneItems: map[uint32]uint32{uint32(sceneelement.Experience20): 3}})
	if err != nil {
		t.Fatal(err)
	}
	b.EnableRewardAvailability()
	for _, tick := range []uint32{1, 1} {
		if _, err = b.RecordNativeSceneReward(1, tick, uint32(sceneelement.Experience20), 10, 20); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	b.RewardAvailability(1).Refresh(now, now.Add(time.Minute))
	if recorded, err := b.RecordNativeSceneReward(1, 1, uint32(sceneelement.Experience20), 10, 20); err != nil || recorded {
		t.Fatal("old pickup backfilled")
	}
	if _, err = b.RecordNativeSceneReward(1, 2, uint32(sceneelement.Experience20), 10, 20); err != nil {
		t.Fatal(err)
	}
	if _, err = b.RecordNativeSceneReward(2, 3, uint32(sceneelement.Experience20), 10, 20); err != nil {
		t.Fatal(err)
	}
	if rewards := b.SceneRewards(); rewards[1].Experience != 20 || rewards[2].Experience != 0 {
		t.Fatal(rewards)
	}
	// Five seconds observable, five hidden. Only one of the two kills earned EXP.
	t0 := time.Unix(2000, 0)
	window := &RewardAvailability{}
	window.Refresh(t0, t0.Add(5*time.Second))
	b.rewardAvailability[1] = window
	b.startedAt = t0
	b.concludedAt = t0.Add(10 * time.Second)
	b.kills[1] = 2
	b.rewardKills[1] = 1
	if points := b.ObservableRewardPoints(1, 70, 10, 5, 10); points != 35 {
		t.Fatalf("want 25 participation + 10 eligible kill, got %d", points)
	}
	if points := b.ObservableRewardPoints(1, 5, 10, 5, 10); points > 5 {
		t.Fatal("eligibility increased original award", points)
	}
	if ms := b.ObservableRewardElapsedMS(1); ms == nil || *ms != 5000 {
		t.Fatal(ms)
	}
	// Proof arriving after conclusion cannot rewrite an already ended award.
	window.Refresh(t0.Add(11*time.Second), t0.Add(14*time.Second))
	if points := b.ObservableRewardPoints(1, 70, 10, 5, 10); points != 35 {
		t.Fatal("late proof changed settlement", points)
	}
}

func TestRewardAvailabilityCompetitivePermanentItems(t *testing.T) {
	b, err := NewCompetitiveBattleWithRuleConfig(2, 11, 1, []CompetitiveParticipant{{PlayerID: 1, RoleID: 1, TeamID: 1}}, CompetitiveRuleConfig{ConclusionPolicy: CompetitiveConclusionClientRule, Objective: CompetitiveObjectiveBoss, TeamTopology: CompetitiveTeamsCooperative, BossEntityIDs: []uint16{30001}, BossID: "sailor", BossSceneItems: map[uint16]map[uint32]uint32{30001: {451: 3}}})
	if err != nil {
		t.Fatal(err)
	}
	b.EnableRewardAvailability()
	if _, err = b.RecordBossPermanentItemPickup(1, 1, 451, 10, 20); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	b.RewardAvailability(1).Refresh(now, now.Add(time.Minute))
	if recorded, err := b.RecordBossPermanentItemPickup(1, 1, 451, 10, 20); err != nil || recorded {
		t.Fatal("blocked equipment replayed")
	}
	if _, err = b.RecordBossPermanentItemPickup(1, 2, 451, 10, 20); err != nil {
		t.Fatal(err)
	}
	if b.CollectedBossItems()[1][451] != 1 {
		t.Fatal("wrong persistent equipment count")
	}
	// Exercise the legacy unreported-loot projection without replaying combat.
	b.concluded = true
	b.winnerTeamID = 1
	b.droppedSceneItems[451] = 1
	b.rewardFallbackSince = map[uint32]time.Time{451: now}
	if b.CollectedBossItemsForSettlement()[1][451] != 2 {
		t.Fatal("continuous observable legacy loot lost")
	}
	b.rewardFallbackSince[451] = now.Add(-time.Second)
	if b.CollectedBossItemsForSettlement()[1][451] != 1 {
		t.Fatal("unknown acquisition interval backfilled")
	}
}
