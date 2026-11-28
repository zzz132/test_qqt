package match

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"qqtang/internal/clientdata/sceneelement"
	"qqtang/internal/protocol/game"
)

func TestJiePrincePlacementAcceptsPartialFromCurrentOwner(t *testing.T) {
	battle, err := NewCompetitiveBattleWithRuleConfig(1, 217, 1, []CompetitiveParticipant{
		{PlayerID: 1, RoleID: 1, TeamID: 1}, {PlayerID: 2, RoleID: 1, TeamID: 1},
	}, CompetitiveRuleConfig{
		ConclusionPolicy: CompetitiveConclusionClientRule, Objective: CompetitiveObjectiveBoss,
		TeamTopology: CompetitiveTeamsCooperative, BossID: jiePrinceID, BossEntityIDs: []uint16{30001},
	})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	battle.StartJiePrinceClock(start, 2000)
	now := start.Add(15 * time.Second)
	pool := []game.NPCSkillItem{{SceneID: 43, Row: 1, Col: 2}, {SceneID: 43, Row: 3, Col: 4}}
	battle.RegisterJiePrincePlacement(0, 17000, pool, now)
	if battle.ResolveJiePrincePlacement(2, 0, 17000, pool, now) ||
		battle.ResolveJiePrincePlacement(1, 0, 17001, pool, now) ||
		battle.ResolveJiePrincePlacement(1, 0, 17000, []game.NPCSkillItem{pool[0], pool[0]}, now) {
		t.Fatal("accepted a non-owner, unregistered cast or duplicate tile")
	}
	if !battle.ResolveJiePrincePlacement(1, 0, 17000, pool[:1], now) ||
		!battle.ResolveJiePrincePlacement(1, 0, 17000, pool[:1], now) ||
		battle.ResolveJiePrincePlacement(1, 0, 17000, pool[1:], now) {
		t.Fatal("partial selection was not accepted and replayed with the same items")
	}
}

func TestJiePrinceEarlyForksOnlyOnFirstSlowLock(t *testing.T) {
	battle, err := NewCompetitiveBattleWithRuleConfig(1, 217, 1, []CompetitiveParticipant{
		{PlayerID: 1, RoleID: 1, TeamID: 1},
	}, CompetitiveRuleConfig{
		ConclusionPolicy: CompetitiveConclusionClientRule, Objective: CompetitiveObjectiveBoss,
		TeamTopology: CompetitiveTeamsCooperative, BossID: jiePrinceID, BossEntityIDs: []uint16{30001},
	})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	battle.StartJiePrinceClock(start, 2000)
	for i, hp := range []uint8{4, 3, 2} {
		elapsed := time.Duration(5*i+1) * time.Second
		if !battle.RecordJiePrinceHit(1, 30001, hp, 2000+uint32(elapsed/time.Millisecond), start.Add(elapsed)) {
			t.Fatalf("hit to %d HP rejected", hp)
		}
	}
	for _, step := range []struct {
		seconds int
		forks   bool
	}{{14, true}, {34, false}} {
		casts, _ := battle.PollJiePrinceCasts(start.Add(time.Duration(step.seconds) * time.Second))
		if !slices.ContainsFunc(casts, func(cast JiePrinceCast) bool {
			return cast.Skill == JiePrinceGlueLock && cast.TargetID == 1 && cast.EarlyForks == step.forks
		}) {
			t.Fatalf("slow lock at %ds: %+v", step.seconds, casts)
		}
	}
}

func TestJiePrinceClockAndVictoryLoot(t *testing.T) {
	const boss = 30001
	battle, err := NewCompetitiveBattleWithRuleConfig(1, 217, 1, []CompetitiveParticipant{
		{PlayerID: 1, RoleID: 1, TeamID: 1},
		{PlayerID: 2, RoleID: 1, TeamID: 1},
		{PlayerID: 3, RoleID: 1, TeamID: 1},
		{PlayerID: 4, RoleID: 1, TeamID: 1},
	}, CompetitiveRuleConfig{
		ConclusionPolicy: CompetitiveConclusionClientRule,
		Objective:        CompetitiveObjectiveBoss, TeamTopology: CompetitiveTeamsCooperative,
		BossID: jiePrinceID, BossEntityIDs: []uint16{boss},
	})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now().Add(-time.Minute)
	at := func(seconds int) time.Time { return start.Add(time.Duration(seconds) * time.Second) }
	if !battle.StartJiePrinceClock(start, 2000) || battle.StartJiePrinceClock(at(1), 3000) {
		t.Fatal("clock must start once")
	}
	hit := func(reporter uint16, hp uint8, seconds int) bool {
		return battle.RecordJiePrinceHit(reporter, boss, hp, uint32(2000+seconds*1000), at(seconds))
	}
	if hit(2, 4, 10) || hit(1, 3, 10) || !hit(1, 4, 10) || hit(1, 3, 14) {
		t.Fatal("hit confirmation failed to enforce authority, HP sequence or protection")
	}
	hitItems := []game.NPCSkillItem{
		{SceneID: uint32(sceneelement.Experience50), Row: 2, Col: 4},
		{SceneID: uint32(sceneelement.SugarCoin100), Row: 2, Col: 5},
	}
	battle.OfferJiePrinceRewards(4, 12000, hitItems)
	hitItems[0].Col = 3
	if battle.ConfirmJiePrinceRewards(2, 4, 12000, hitItems) != nil ||
		battle.ConfirmJiePrinceRewards(1, 4, 12001, hitItems) != nil ||
		battle.ConfirmJiePrinceRewards(1, 4, 12000, hitItems[:1]) != nil {
		t.Fatal("accepted a non-owner, unmatched hit or incomplete reward batch")
	}
	if placed := battle.ConfirmJiePrinceRewards(1, 4, 12000, hitItems); !slices.Equal(placed, hitItems) ||
		battle.ConfirmJiePrinceRewards(1, 4, 12000, hitItems) != nil {
		t.Fatal("hit rewards did not confirm the replacement cells exactly once")
	}
	if _, err := battle.RecordDeparture(1); err != nil {
		t.Fatal(err)
	}
	assertCasts := func(seconds int, want ...JiePrinceSkill) {
		t.Helper()
		casts, _ := battle.PollJiePrinceCasts(at(seconds))
		got := make([]JiePrinceSkill, 0, len(casts))
		for _, cast := range casts {
			got = append(got, cast.Skill)
			if (cast.Skill == JiePrinceGlueLock || cast.Skill == JiePrinceBubbleLock) &&
				cast.TargetID != 3 {
				t.Fatalf("cast at %d did not select the only untrapped survivor: %+v", seconds, cast)
			}
		}
		if !slices.Equal(got, want) {
			t.Fatalf("casts at %d = %v, want %v", seconds, got, want)
		}
	}
	assertCasts(12)
	assertCasts(13, JiePrinceReverse)
	assertCasts(15, JiePrinceGlueVolley)
	if hit(1, 3, 16) || !hit(2, 3, 16) || !hit(2, 2, 22) || !hit(2, 1, 27) {
		t.Fatal("hit confirmation did not follow the arbitrator handoff")
	}
	if _, err := battle.RecordDeath(4); err != nil {
		t.Fatal(err)
	}
	battle.RecordJiePrinceTrapState(2, 30000, true)
	_, warnings := battle.PollJiePrinceCasts(at(27))
	if !slices.ContainsFunc(warnings, func(w game.NPCUseSkillEvent) bool {
		return w.SkillID == game.PrinceSkillWarnBase+uint16(JiePrinceDartVolley) && w.Time == 32000
	}) {
		t.Fatalf("periodic dart warning = %+v", warnings)
	}
	assertCasts(30, JiePrinceGlueVolley, JiePrinceDartVolley, JiePrinceBubbleLock)
	assertCasts(30)
	if got := battle.jiePrince.guardUntil(); !got.Equal(at(35)) {
		t.Fatalf("overlapping protection ends at %v, want %v", got, at(35))
	}
	assertCasts(40)
	assertCasts(42)
	assertCasts(45, JiePrinceGlueVolley)
	assertCasts(46)
	assertCasts(49)
	assertCasts(50, JiePrinceBubbleLock)

	xp, coin, order := uint32(sceneelement.Experience50), uint32(sceneelement.SugarCoin100), uint32(game.GeneralOrderItemID)
	for range 4 {
		if err := battle.RecordBossSceneDrops(boss, []uint32{xp, coin}); err != nil {
			t.Fatal(err)
		}
	}
	if err := battle.RecordBossSceneDrops(boss, []uint32{xp, coin}); err == nil {
		t.Fatal("allowed a fifth hit drop")
	}
	if _, err := battle.RecordCompetitiveBossDeathEvent(boss, 100, []uint32{xp, coin, order}); err == nil {
		t.Fatal("accepted an incomplete victory pool")
	}
	// The dead player is still in the match and contributes to the pool;
	// the original arbitrator who left does not.
	var cells []game.GameItem
	for i := byte(0); i < 25; i++ {
		cells = append(cells, game.GameItem{Row: 3 + i/15, Col: i % 15})
	}
	if _, _, err := battle.RecordJiePrinceVictory(2, boss, 31000, cells); err == nil {
		t.Fatal("accepted a lethal hit during the last hit protection")
	}
	const victoryTick = 52000
	result, drops, err := battle.RecordJiePrinceVictory(2, boss, victoryTick, cells)
	if err != nil || !result.NewlyConcluded || len(drops) != 16 {
		t.Fatalf("valid victory pool did not conclude: %+v, %v", result, err)
	}
	victoryItems := make([]game.NPCSkillItem, 0, len(drops))
	for _, item := range drops {
		victoryItems = append(victoryItems, game.NPCSkillItem{SceneID: item.ItemID, Row: item.Row, Col: item.Col})
	}
	rewards := slices.Clone(battle.OfferJiePrinceRewards(0, victoryTick, victoryItems))
	if len(rewards) != 15 {
		t.Fatalf("offered %d rewards for placement, want 15", len(rewards))
	}
	rewards[0].SceneID = order
	if battle.ConfirmJiePrinceRewards(2, 0, victoryTick, rewards) != nil {
		t.Fatal("allowed the owner to exchange experience for a general order")
	}
	rewards[0].SceneID = xp
	rewards[0].Row, rewards[14].Row = 6, 7
	want := append(rewards, victoryItems[15:]...)
	if placed := battle.ConfirmJiePrinceRewards(2, 0, victoryTick, rewards); !slices.Equal(placed, want) {
		t.Fatalf("victory cells or equipment changed unexpectedly: %v", placed)
	}
	assertCasts(90)
	if got := battle.droppedSceneItems[xp]; got != 6 {
		t.Fatalf("old experience remained after victory cleanup: %d on ground", got)
	}
	if ok, err := battle.RecordNativeSceneReward(2, victoryTick-1, xp, 20, 20); err != nil || ok {
		t.Fatalf("pre-clear pickup was accepted: %v, %v", ok, err)
	}
	for i, player := range []uint16{2, 2, 3} {
		ok, err := battle.RecordBossPermanentItemPickup(player, victoryTick+1+uint32(i), order, 20, uint16(20+i*40))
		if err != nil || ok != (i != 1) {
			t.Fatalf("order pickup %d: accepted=%v, err=%v", i, ok, err)
		}
	}
}

func TestJiePrinceLocksResumeAfterSelfRescue(t *testing.T) {
	for _, skill := range []JiePrinceSkill{JiePrinceGlueLock, JiePrinceBubbleLock} {
		t.Run(fmt.Sprint(skill), func(t *testing.T) {
			battle, err := NewCompetitiveBattleWithRuleConfig(1, 217, 1, []CompetitiveParticipant{
				{PlayerID: 1, RoleID: 1, TeamID: 1},
			}, CompetitiveRuleConfig{
				ConclusionPolicy: CompetitiveConclusionClientRule, Objective: CompetitiveObjectiveBoss,
				TeamTopology: CompetitiveTeamsCooperative, BossID: jiePrinceID, BossEntityIDs: []uint16{30001},
			})
			if err != nil {
				t.Fatal(err)
			}
			now := time.Now()
			battle.StartJiePrinceClock(now, 2000)
			battle.jiePrince.hp = uint8(4 - (skill - JiePrinceReverse))
			battle.jiePrince.nextCast[skill] = now
			if err := battle.RecordNativeTrapped(1, 2000); err != nil {
				t.Fatal(err)
			}
			assertLocks := func(at time.Time, target uint16, earlyForks bool) {
				t.Helper()
				var locks []JiePrinceCast
				casts, _ := battle.PollJiePrinceCasts(at)
				for _, cast := range casts {
					if cast.Skill == JiePrinceGlueLock || cast.Skill == JiePrinceBubbleLock {
						locks = append(locks, cast)
					}
				}
				want := []JiePrinceCast{{Skill: skill, TargetID: target, EarlyForks: earlyForks}}
				if !slices.Equal(locks, want) {
					t.Fatalf("locks = %+v, want %+v", locks, want)
				}
			}
			assertLocks(now, 0, skill == JiePrinceGlueLock)
			battle.RecordJiePrinceTrapState(1, 2100, true)
			battle.RecordJiePrinceTrapState(1, 3000, false)
			if err := battle.RecordNativeTrapped(1, 2000); err != nil {
				t.Fatal(err)
			}
			assertLocks(now.Add(20*time.Second), 1, false)
		})
	}
}

func TestJiePrinceStagesReplaceSkillsAndCastAfterThreeSeconds(t *testing.T) {
	battle, err := NewCompetitiveBattleWithRuleConfig(1, 217, 1, []CompetitiveParticipant{
		{PlayerID: 1, RoleID: 1, TeamID: 1},
	}, CompetitiveRuleConfig{
		ConclusionPolicy: CompetitiveConclusionClientRule, Objective: CompetitiveObjectiveBoss,
		TeamTopology: CompetitiveTeamsCooperative, BossID: jiePrinceID, BossEntityIDs: []uint16{30001},
	})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	battle.StartJiePrinceClock(start, 2000)
	assertPhase := func(at time.Time, want ...JiePrinceSkill) {
		t.Helper()
		var got []JiePrinceSkill
		casts, _ := battle.PollJiePrinceCasts(at)
		for _, cast := range casts {
			if cast.Skill >= JiePrinceReverse {
				got = append(got, cast.Skill)
			}
		}
		if !slices.Equal(got, want) {
			t.Fatalf("phase casts at %v = %v, want %v", at.Sub(start), got, want)
		}
	}
	assertPhase(start.Add(30 * time.Second))
	now := start.Add(36 * time.Second)
	for hp := uint8(4); hp > 0; hp-- {
		received := now.Add(4 * time.Second)
		if !battle.RecordJiePrinceHit(1, 30001, hp, 2000+uint32(now.Sub(start)/time.Millisecond), received) {
			t.Fatalf("could not enter %d HP stage", hp)
		}
		skill := JiePrinceReverse + JiePrinceSkill(4-hp)
		first := received.Add(3 * time.Second)
		_, warnings := battle.PollJiePrinceCasts(received)
		if !slices.ContainsFunc(warnings, func(w game.NPCUseSkillEvent) bool {
			return w.SkillID == game.PrinceSkillWarnBase+uint16(skill) &&
				w.Time == 2000+uint32(first.Sub(start)/time.Millisecond)
		}) {
			t.Fatalf("HP %d warning = %+v", hp, warnings)
		}
		assertPhase(first.Add(-time.Millisecond))
		assertPhase(first, skill)
		now = first.Add(20 * time.Second)
		assertPhase(now, skill)
		now = now.Add(time.Second)
	}
}
