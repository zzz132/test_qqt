package match

import (
	"sync"
	"testing"
	"time"
)

func petrifyFixture(t *testing.T, boss string) *CompetitiveBattle {
	t.Helper()
	b, err := NewCompetitiveBattleWithRuleConfig(77, 511, 1, []CompetitiveParticipant{{PlayerID: 1, RoleID: 1, TeamID: 1}, {PlayerID: 2, RoleID: 2, TeamID: 1}}, CompetitiveRuleConfig{
		ConclusionPolicy: CompetitiveConclusionClientRule, PlayerLifecycle: CompetitivePlayerPermanentElimination, Objective: CompetitiveObjectiveBoss,
		TeamTopology: CompetitiveTeamsCooperative, BossEntityIDs: []uint16{30001}, BossID: boss, BossSkills: map[uint16][]uint16{30001: {1, 2}},
	})
	if err != nil {
		t.Fatal(err)
	}
	b.ConfigurePetrification(map[uint16][2]uint16{1: {60, 100}, 2: {100, 100}})
	return b
}
func TestPetrificationTimelineAndInflightActions(t *testing.T) {
	for _, boss := range []string{"ghost_griffin", "great_nian"} {
		t.Run(boss, func(t *testing.T) {
			b := petrifyFixture(t, boss)
			now := time.Now()
			p, ok := b.BeginPetrification(1, 30001, 2, 1000, now)
			if !ok {
				t.Fatal("valid cast rejected")
			}
			if p.StartAt-p.WarnAt != 3000 || p.EndAt-p.StartAt != PetrifyDurationMS {
				t.Fatalf("wrong timing %+v", p)
			}
			if b.PetrificationBlocks(2, 4000, now.Add(2999*time.Millisecond)) {
				t.Fatal("warning froze target")
			}
			if !b.PetrificationBlocks(2, 4000, now.Add(3*time.Second)) {
				t.Fatal("first stone tick did not block")
			}
			if b.PetrificationBlocks(2, 3999, now.Add(3*time.Second)) {
				t.Fatal("pre-stone in-flight action rejected")
			}
			if b.PetrificationBlocks(1, 4500, now.Add(4*time.Second)) {
				t.Fatal("teammate blocked")
			}
			if !b.PetrificationBlocks(2, 8999, now.Add(22999*time.Millisecond)) {
				t.Fatal("early recovery")
			}
			if b.PetrificationBlocks(2, 9000, now.Add(23*time.Second)) {
				t.Fatal("did not recover")
			}
		})
	}
}
func TestPetrificationAuthorityDedupAndPosition(t *testing.T) {
	b := petrifyFixture(t, "ghost_griffin")
	now := time.Now()
	for _, v := range [][3]uint16{{2, 30001, 1}, {1, 30002, 2}, {1, 30001, 9}} {
		if _, ok := b.BeginPetrification(v[0], v[1], v[2], 1000, now); ok {
			t.Fatalf("forgery accepted %v", v)
		}
	}
	p, ok := b.BeginPetrification(1, 0, 2, 1000, now)
	if !ok {
		t.Fatal("targeted reliable form rejected")
	}
	for _, tick := range []uint32{1000, 999, 1001} {
		if _, ok := b.BeginPetrification(1, 30001, 2, tick, now.Add(time.Second)); ok {
			t.Fatal("replay/overlap extended cast")
		}
	}
	b.ObservePetrificationPosition(2, 2000, 140, 100, now.Add(time.Second))
	b.ObservePetrificationPosition(2, 1500, 500, 500, now.Add(2*time.Second))
	_, casts := b.Petrifications(now.Add(2500 * time.Millisecond))
	if len(casts) != 1 || casts[0].Sequence != p.Sequence || casts[0].X != 140 || casts[0].EndAt != p.EndAt {
		t.Fatal(casts)
	}
	b.ObservePetrificationPosition(2, 5000, 200, 200, now.Add(4*time.Second))
	_, casts = b.Petrifications(now.Add(4 * time.Second))
	if casts[0].X != 140 {
		t.Fatal("stone position moved", casts)
	}
}
func TestPetrificationTerminalCancellationAndHostMigration(t *testing.T) {
	for _, kind := range []string{"boss-dead", "player-dead", "trapped", "departed", "finished"} {
		t.Run(kind, func(t *testing.T) {
			b := petrifyFixture(t, "great_nian")
			now := time.Now()
			b.BeginPetrification(1, 0, 2, 1000, now)
			switch kind {
			case "boss-dead":
				b.bossAlive[30001] = false
			case "player-dead":
				b.alive[2] = false
			case "trapped":
				b.trapped[2] = true
			case "departed":
				b.departed[2] = true
			case "finished":
				b.concluded = true
			}
			_, active := b.Petrifications(now.Add(time.Second))
			if len(active) != 0 {
				t.Fatal("terminal cast survived", active)
			}
		})
	}
	b := petrifyFixture(t, "great_nian")
	now := time.Now()
	p, _ := b.BeginPetrification(1, 0, 2, 1000, now)
	b.arbitratorID = 2
	_, active := b.Petrifications(now.Add(4 * time.Second))
	if len(active) != 1 || active[0].EndAt != p.EndAt {
		t.Fatal("host change restarted/dropped cast")
	}
	if _, ok := b.BeginPetrification(1, 0, 1, 2000, now.Add(9*time.Second)); ok {
		t.Fatal("old host accepted")
	}
}
func TestPetrificationDoesNotExpandBossCoverage(t *testing.T) {
	for _, id := range []string{"sailor", "little_nian", "thief_griffin", "christmas_griffin"} {
		b := petrifyFixture(t, id)
		if _, _, nonce := b.PetrificationIdentity(); nonce != "" {
			t.Fatal("non-petrifying boss armed", id)
		}
		if _, ok := b.BeginPetrification(1, 0, 2, 1000, time.Now()); ok {
			t.Fatal("non-petrifying boss cast", id)
		}
	}
}

func TestPetrificationConcurrentInputAndSnapshot(t *testing.T) {
	b := petrifyFixture(t, "ghost_griffin")
	now := time.Now()
	b.BeginPetrification(1, 0, 2, 1000, now)
	var work sync.WaitGroup
	for worker := 0; worker < 4; worker++ {
		work.Add(1)
		go func() {
			defer work.Done()
			for i := 0; i < 100; i++ {
				b.ObservePetrificationPosition(2, uint32(1000+i), 140, 100, now.Add(time.Second))
				b.Petrifications(now.Add(4 * time.Second))
				b.PetrificationBlocks(2, 5000, now.Add(4*time.Second))
			}
		}()
	}
	work.Wait()
	_, active := b.Petrifications(now.Add(4 * time.Second))
	if len(active) != 1 || active[0].EndAt-active[0].StartAt != PetrifyDurationMS {
		t.Fatal(active)
	}
}

func TestPetrificationFreezeConfirmationReplacesOnlyUnconfirmedTrajectory(t *testing.T) {
	b := petrifyFixture(t, "great_nian")
	now := time.Now()
	p, _ := b.BeginPetrification(1, 30001, 2, 1000, now)
	b.ObservePetrificationPosition(2, 3990, 140, 100, now.Add(2990*time.Millisecond))
	_, cached := b.Petrifications(now.Add(3 * time.Second))
	if cached[0].PositionConfirmed {
		t.Fatal("trajectory origin became an authoritative freeze point")
	}
	if b.ConfirmPetrificationPosition(2, p.Sequence, 340, 300, now) ||
		b.ConfirmPetrificationPosition(1, p.Sequence, 340, 300, now.Add(3*time.Second)) ||
		b.ConfirmPetrificationPosition(2, p.Sequence+1, 340, 300, now.Add(3*time.Second)) ||
		b.ConfirmPetrificationPosition(2, p.Sequence, 1600, 300, now.Add(3*time.Second)) {
		t.Fatal("invalid/early/other-player freeze accepted")
	}
	if !b.ConfirmPetrificationPosition(2, p.Sequence, 340, 300, now.Add(3100*time.Millisecond)) {
		t.Fatal("own freeze sample rejected")
	}
	if b.ConfirmPetrificationPosition(2, p.Sequence, 500, 500, now.Add(3200*time.Millisecond)) {
		t.Fatal("duplicate report moved statue")
	}
	if !b.ConfirmPetrificationPosition(2, p.Sequence, 340, 300, now.Add(3200*time.Millisecond)) {
		t.Fatal("identical retry rejected")
	}
	b.ObservePetrificationPosition(2, 4001, 500, 500, now.Add(3200*time.Millisecond))
	_, frozen := b.Petrifications(now.Add(4 * time.Second))
	if len(frozen) != 1 || !frozen[0].PositionConfirmed || frozen[0].X != 340 || frozen[0].Y != 300 || frozen[0].EndAt != p.EndAt {
		t.Fatal(frozen)
	}
	if b.ConfirmPetrificationPosition(2, p.Sequence, 340, 300, now.Add(4600*time.Millisecond)) {
		t.Fatal("late report accepted")
	}
}
