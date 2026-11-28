package match

import (
	"fmt"
	"reflect"
	"testing"

	"qqtang/internal/clientdata/sceneelement"
)

func directCoinPlayers() []CompetitiveParticipant {
	return []CompetitiveParticipant{
		{UIN: 104, PlayerID: 4, RoleID: 1, TeamID: 2},
		{UIN: 102, PlayerID: 2, RoleID: 1, TeamID: 1},
		{UIN: 101, PlayerID: 1, RoleID: 1, TeamID: 1},
		{UIN: 103, PlayerID: 3, RoleID: 1, TeamID: 2},
	}
}

func directCoinBattle(t *testing.T, pool uint32) *CompetitiveBattle {
	t.Helper()
	b, err := NewCompetitiveBattleWithRuleConfig(1, 11, 1, directCoinPlayers(), CompetitiveRuleConfig{TeamCoinsDirect: true, TeamCoinPool: pool})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestCompetitiveDirectCoinsEqualAcrossWinningLosingAndDeadMembers(t *testing.T) {
	b := directCoinBattle(t, 300)
	if !b.TeamCoinsDirect() || b.DirectCoinShare(1, 101) != 0 {
		t.Fatal("paid before conclusion")
	}
	if _, err := b.RecordDeath(4); err != nil {
		t.Fatal(err)
	}
	resolution, err := b.RecordDeath(3)
	if err != nil || !resolution.NewlyConcluded {
		t.Fatal(resolution, err)
	}
	for _, p := range directCoinPlayers() {
		if got := b.DirectCoinShare(p.PlayerID, p.UIN); got != 150 {
			t.Fatalf("player %d share=%d", p.PlayerID, got)
		}
		if b.DirectCoinShare(p.PlayerID, p.UIN+1) != 0 {
			t.Fatal("slot reused by another account")
		}
	}
	if b.SceneRewards()[1].Money != 0 {
		t.Fatal("share mixed into bonus-bearing scene rewards")
	}
	// After the authoritative conclusion, leave/retry/host change cannot
	// redistribute a previously captured player's fraction to remaining peers.
	b.RecordDeparture(1)
	b.ConcludeTimeout()
	if !reflect.DeepEqual(b.DirectCoinShares(), map[uint16]uint32{1: 150, 2: 150, 3: 150, 4: 150}) {
		t.Fatal(b.DirectCoinShares())
	}
	copy := b.DirectCoinShares()
	copy[1] = 999
	if b.DirectCoinShare(1, 101) != 150 {
		t.Fatal("mutable frozen share")
	}
}

func TestCompetitiveDirectCoinsDepartureRemaindersAndUniqueHumans(t *testing.T) {
	b := directCoinBattle(t, 302)
	if _, err := b.RecordDeparture(3); err != nil {
		t.Fatal(err)
	}
	if _, err := b.ConcludeDraw(); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(b.DirectCoinShares(), map[uint16]uint32{1: 202, 2: 201, 4: 201}) {
		t.Fatal(b.DirectCoinShares())
	}
	players := directCoinPlayers()
	players = append(players,
		CompetitiveParticipant{UIN: 101, PlayerID: 5, RoleID: 1, TeamID: 1},
		CompetitiveParticipant{UIN: 0, PlayerID: 6, RoleID: 1, TeamID: 2},
		CompetitiveParticipant{UIN: 200, PlayerID: 20001, RoleID: 1, TeamID: 2, Source: CompetitiveParticipantVirtualAI})
	b, err := NewCompetitiveBattleWithRuleConfig(2, 11, 1, players, CompetitiveRuleConfig{TeamCoinsDirect: true, TeamCoinPool: 302})
	if err != nil {
		t.Fatal(err)
	}
	b.ConcludeDraw()
	if !reflect.DeepEqual(b.DirectCoinShares(), map[uint16]uint32{1: 151, 2: 151, 3: 151, 4: 151}) {
		t.Fatal(b.DirectCoinShares())
	}
}

func TestCompetitiveDirectCoinsIgnoreOldPickupMoneyRetainExperience(t *testing.T) {
	b, err := NewCompetitiveBattleWithRuleConfig(1, 11, 1, directCoinPlayers(), CompetitiveRuleConfig{
		TeamCoinsDirect: true, TeamCoinPool: 300,
		InitialSceneItems: map[uint32]uint32{uint32(sceneelement.SugarCoin100): 1, uint32(sceneelement.Experience20): 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if accepted, e := b.RecordNativeSceneReward(1, 1, uint32(sceneelement.SugarCoin100), 20, 40); e != nil || accepted {
			t.Fatal(accepted, e)
		}
	}
	if accepted, e := b.RecordNativeSceneReward(1, 2, uint32(sceneelement.Experience20), 20, 40); e != nil || !accepted {
		t.Fatal(accepted, e)
	}
	// Even a stale internal projection cannot leak old money into direct mode.
	x := b.sceneRewards[1]
	x.Money = 999
	b.sceneRewards[1] = x
	b.ConcludeDraw()
	if r := b.SceneRewards()[1]; r.Money != 0 || r.Experience != 20 || b.DirectCoinShare(1, 101) != 150 {
		t.Fatal(r, b.DirectCoinShares())
	}
}

func TestCompetitiveDirectCoinsBossActualDeathsAndFrozenConfig(t *testing.T) {
	players := directCoinPlayers()[:2]
	for i := range players {
		players[i].TeamID = 1
	}
	pools := map[uint16]uint32{30001: 300, 30002: 700}
	b, err := NewCompetitiveBattleWithRuleConfig(1, 11, 2, players, CompetitiveRuleConfig{
		ConclusionPolicy: CompetitiveConclusionClientRule, Objective: CompetitiveObjectiveBoss, TeamTopology: CompetitiveTeamsCooperative,
		BossID: "sailor", BossEntityIDs: []uint16{30001, 30002}, TeamCoinsDirect: true, BossCoinPools: pools,
	})
	if err != nil {
		t.Fatal(err)
	}
	pools[30001] = 100000
	if _, err = b.RecordBossDeath(39999); err == nil {
		t.Fatal("unregistered Boss minted pool")
	}
	if _, err = b.RecordBossDeath(30001); err != nil {
		t.Fatal(err)
	}
	if _, err = b.RecordBossDeath(30001); err != nil {
		t.Fatal(err)
	}
	if len(b.DirectCoinShares()) != 0 {
		t.Fatal("partial clear paid before conclusion")
	}
	b.ConcludeTimeout()
	if !reflect.DeepEqual(b.DirectCoinShares(), map[uint16]uint32{2: 300, 4: 300}) {
		t.Fatal("un-killed or replayed Boss counted", b.DirectCoinShares())
	}
	// An un-killed boss reported after the frozen deadline cannot add a pool.
	b.RecordBossDeath(30002)
	if b.DirectCoinShare(2, 102) != 300 {
		t.Fatal("late death mutated frozen pool")
	}
}

func TestCompetitiveDirectCoinsSpecialEventDedupAndOverflow(t *testing.T) {
	b := directCoinBossBattle(t, 300)
	if ok, err := b.RecordBossCoinEvent(30001, "verified-hit:1", 10); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if ok, err := b.RecordBossCoinEvent(30001, "verified-hit:1", 10); err != nil || ok {
		t.Fatal(ok, err)
	}
	if _, err := b.RecordBossCoinEvent(30001, "verified-hit:1", 20); err == nil {
		t.Fatal("conflicting event accepted")
	}
	if _, err := b.RecordBossCoinEvent(30001, "overflow", ^uint32(0)); err == nil {
		t.Fatal("overflow accepted")
	}
	b.RecordBossDeath(30001)
	if !reflect.DeepEqual(b.DirectCoinShares(), map[uint16]uint32{1: 155, 2: 155, 3: 155, 4: 155}) {
		t.Fatal(b.DirectCoinShares())
	}
	if _, err := b.RecordBossCoinEvent(30001, "late", 100); err == nil {
		t.Fatal("late event accepted")
	}
	if _, err := NewCompetitiveBattleWithRuleConfig(1, 11, 1, directCoinPlayers(), CompetitiveRuleConfig{TeamCoinsDirect: true, BossCoinPools: map[uint16]uint32{30001: 100}}); err == nil {
		t.Fatal("unregistered configured pool accepted")
	}
}

func directCoinBossBattle(t *testing.T, base uint32) *CompetitiveBattle {
	t.Helper()
	players := directCoinPlayers()
	for i := range players {
		players[i].TeamID = 1
	}
	b, err := NewCompetitiveBattleWithRuleConfig(1, 11, 1, players, CompetitiveRuleConfig{
		ConclusionPolicy: CompetitiveConclusionClientRule, Objective: CompetitiveObjectiveBoss, TeamTopology: CompetitiveTeamsCooperative,
		BossID: "sailor", BossEntityIDs: []uint16{30001}, TeamCoinsDirect: true, TeamCoinPool: base,
	})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestCompetitiveDirectCoinsBossEscrowRequiresThatEntityDeath(t *testing.T) {
	for _, timeout := range []bool{false, true} {
		b := directCoinBossBattle(t, 300)
		if _, err := b.RecordBossCoinEvent(30002, "unknown", 100); err == nil {
			t.Fatal("unknown Boss credited")
		}
		if _, err := b.RecordBossCoinEvent(30001, "hit", 800); err != nil {
			t.Fatal(err)
		}
		if timeout {
			b.ConcludeTimeout()
		} else {
			for _, p := range directCoinPlayers() {
				b.RecordDeath(p.PlayerID)
			}
		}
		// Ordinary map money is independent. The failed Boss's pending 800
		// must never turn this original 300 into a 1100 payout.
		for _, p := range directCoinPlayers() {
			if b.DirectCoinShare(p.PlayerID, p.UIN) != 150 {
				t.Fatal("failed Boss escrow paid", timeout, b.DirectCoinShares())
			}
		}
	}
	b := directCoinBossBattle(t, 0)
	b.teamBossCoinPools[30001] = 300
	b.teamCoinPotential = 300
	b.RecordBossCoinEvent(30001, "hit", 100)
	if _, err := b.RecordBossDeath(30001); err != nil {
		t.Fatal(err)
	}
	b.RecordBossDeath(30001)
	if ok, err := b.RecordBossCoinEvent(30001, "hit", 100); err != nil || ok {
		t.Fatal("replay receipt", ok, err)
	}
	for _, p := range directCoinPlayers() {
		if b.DirectCoinShare(p.PlayerID, p.UIN) != 200 {
			t.Fatal("death did not redeem exactly once", b.DirectCoinShares())
		}
	}
}

func TestCompetitiveDirectCoinsBossEscrowReceiptBound(t *testing.T) {
	b := directCoinBossBattle(t, 0)
	for i := 0; i < 4096; i++ {
		if _, err := b.RecordBossCoinEvent(30001, fmt.Sprint(i), 1); err != nil {
			t.Fatal(i, err)
		}
	}
	if _, err := b.RecordBossCoinEvent(30001, "extra", 1); err == nil {
		t.Fatal("unbounded event receipts")
	}
}
