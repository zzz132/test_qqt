package match

import (
	"qqtang/internal/protocol/game"
	"slices"
	"testing"
	"time"
)

func goldenFixture(t *testing.T) (*CompetitiveBattle, time.Time) {
	t.Helper()
	b, err := NewCompetitiveBattleWithRuleConfig(77, 218, 1, []CompetitiveParticipant{
		{PlayerID: 1, RoleID: 1, TeamID: 1}, {PlayerID: 2, RoleID: 1, TeamID: 1}, {PlayerID: 3, RoleID: 1, TeamID: 1}, {PlayerID: 4, RoleID: 1, TeamID: 1},
	}, CompetitiveRuleConfig{ConclusionPolicy: CompetitiveConclusionClientRule, Objective: CompetitiveObjectiveBoss, TeamTopology: CompetitiveTeamsCooperative, BossID: GoldenPrinceID, BossEntityIDs: []uint16{30001}})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if !b.StartGoldenPrinceClock(start, 2000) {
		t.Fatal("clock start failed")
	}
	return b, start
}
func goldenTick(seconds int) uint32 { return 2000 + uint32(seconds)*1000 }

func TestGoldenPrinceLostConfirmationReplayKeepsOriginalGuardAndInventory(t *testing.T) {
	b, start := goldenFixture(t)
	if ok, _ := b.RecordGoldenPrinceHit(1, 30001, 9, 8000, start.Add(6*time.Second)); !ok {
		t.Fatal("first hit rejected")
	}
	guard := b.goldenPrince.hitUntil
	for _, tick := range []uint32{9000, 14000, 19000} {
		confirmation, ok := b.ConfirmGoldenPrinceHit(1, 30001, 9, tick, start.Add(time.Duration(tick-2000)*time.Millisecond))
		if !ok || confirmation.HP != 9 || confirmation.Tick != 8000 || !slices.Equal(confirmation.Loot, []uint32{88, 82}) {
			t.Fatalf("missing original state/drop replay: %t %+v", ok, confirmation)
		}
		// Callers cannot change the cached confirmation's item identities.
		confirmation.Loot[0] = 991
		if hp, state := b.GoldenPrinceConfirmedState(); hp != 9 || state != 8000 {
			t.Fatalf("replay changed state: %d %d", hp, state)
		}
		if !b.goldenPrince.hitUntil.Equal(guard) || b.droppedSceneItems[88] != 1 || b.droppedSceneItems[82] != 1 || b.bossSceneItemCapacity[88] != 1 || b.bossSceneItemCapacity[82] != 1 {
			t.Fatal("replay extended guard or minted rewards")
		}
	}
	if ok, _ := b.RecordGoldenPrinceHit(1, 30001, 8, 20000, start.Add(18*time.Second)); !ok {
		t.Fatal("recovery did not allow the next hit")
	}
}
func TestGoldenPrinceFirstCastsUnderContinuousPressure(t *testing.T) {
	b, start := goldenFixture(t)
	if b.StartGoldenPrinceClock(start.Add(time.Second), 3000) {
		t.Fatal("duplicate start reset the clock")
	}
	at := func(s int) time.Time { return start.Add(time.Duration(s) * time.Second) }
	got := map[GoldenPrinceSkill]uint32{}
	for second := 0; second <= 52; second++ {
		switch second {
		case 1, 6, 11, 16, 24, 29, 34, 39, 44:
			hp := b.goldenPrince.hp - 1
			if ok, _ := b.RecordGoldenPrinceHit(1, 30001, hp, goldenTick(second), at(second)); !ok {
				t.Fatalf("hit to %d rejected at %ds", hp, second)
			}
		}
		casts, _ := b.PollGoldenPrinceCasts(at(second))
		for _, cast := range casts {
			if cast.Skill == GoldenGlue {
				continue
			}
			if !cast.First || got[cast.Skill] != 0 {
				t.Fatalf("unexpected cast %+v", cast)
			}
			got[cast.Skill] = cast.Tick
		}
	}
	want := map[GoldenPrinceSkill]uint32{
		GoldenBlood: goldenTick(9), GoldenDart: goldenTick(19),
		GoldenInvisible: goldenTick(27), GoldenNet: goldenTick(37),
	}
	if len(got) != len(want) {
		t.Fatalf("first casts = %v, want %v", got, want)
	}
	for skill, tick := range want {
		if got[skill] != tick {
			t.Fatalf("skill %d cast at %d, want %d", skill, got[skill], tick)
		}
	}
}
func TestGoldenPrinceBloodAuthorityExpiryAndNoRepeatRewards(t *testing.T) {
	b, start := goldenFixture(t)
	at := func(s int) time.Time { return start.Add(time.Duration(s) * time.Second) }
	if ok, _ := b.RecordGoldenPrinceHit(2, 30001, 9, goldenTick(6), at(6)); ok {
		t.Fatal("peer changed boss HP")
	}
	if ok, loot := b.RecordGoldenPrinceHit(1, 30001, 9, goldenTick(6), at(6)); !ok || !slices.Equal(loot, []uint32{88, 82}) {
		t.Fatal("first hit missing 100-point drops")
	}
	if ok, _ := b.RecordGoldenPrinceHit(1, 30001, 8, goldenTick(10), at(10)); ok {
		t.Fatal("ignored hit protection")
	}
	if ok, _ := b.RecordGoldenPrinceHit(1, 30001, 8, goldenTick(12), at(12)); !ok {
		t.Fatal("second hit rejected")
	}
	casts, _ := b.PollGoldenPrinceCasts(at(15))
	if len(casts) != 2 || casts[0].Skill != GoldenGlue || casts[1].Skill != GoldenBlood {
		t.Fatal("eight HP did not replace question with blood", casts)
	}
	cast := goldenTick(15)
	bags := []game.NPCSkillItem{{SceneID: 0x4b80, Row: 2, Col: 3}, {SceneID: 0x4b80, Row: 3, Col: 3}, {SceneID: 0x4b80, Row: 4, Col: 3}, {SceneID: 0x4b80, Row: 5, Col: 3}, {SceneID: 0x4b80, Row: 6, Col: 3}}
	batch := GoldenPrinceCast{Skill: GoldenBlood, Tick: cast, First: true}
	b.RegisterGoldenPrincePlacement(batch, bags)
	if tick, ok := b.ResolveGoldenPrincePlacement(1, batch, bags[:3], at(23)); !ok || tick != goldenTick(23) {
		t.Fatal("blood batch placement rejected")
	}
	if tick, ok := b.ResolveGoldenPrincePlacement(1, batch, bags[:3], at(24)); !ok || tick != goldenTick(23) {
		t.Fatal("replay extended the blood bag expiry")
	}
	if _, ok := b.ConsumeGoldenPrinceBlood(2, goldenTick(33), cast, 2, 3, true, at(33)); ok {
		t.Fatal("peer consumed bag")
	}
	if hp, ok := b.ConsumeGoldenPrinceBlood(1, goldenTick(33), cast, 2, 3, true, at(33)); !ok || hp != 9 {
		t.Fatal("valid heal rejected")
	}
	if _, ok := b.ConsumeGoldenPrinceBlood(1, goldenTick(34), cast, 2, 3, true, at(34)); ok {
		t.Fatal("replayed bag healed twice")
	}
	if hp, ok := b.ConsumeGoldenPrinceBlood(1, goldenTick(34), cast, 3, 3, false, at(34)); !ok || hp != 9 {
		t.Fatal("player clear changed health")
	}
	if _, ok := b.ConsumeGoldenPrinceBlood(1, goldenTick(38), cast, 4, 3, true, at(38)); ok {
		t.Fatal("expired bag healed boss")
	}
	if ok, loot := b.RecordGoldenPrinceHit(1, 30001, 8, goldenTick(48), at(48)); !ok || len(loot) != 0 {
		t.Fatal("healed HP dropped a repeated reward")
	}
	if got := b.droppedSceneItems[88]; got != 2 {
		t.Fatalf("duplicate XP inventory: %d", got)
	}
	if !b.goldenPrince.next[GoldenBlood].Equal(at(68)) {
		t.Fatal("re-entering eight HP did not reset the phase timer")
	}
}
func TestGoldenPrinceVictoryUsesOpeningRosterAndFreePickups(t *testing.T) {
	b, start := goldenFixture(t)
	for hp := uint8(9); hp >= 1; hp-- {
		s := int(10-hp) * 6
		if ok, _ := b.RecordGoldenPrinceHit(1, 30001, hp, goldenTick(s), start.Add(time.Duration(s)*time.Second)); !ok {
			t.Fatal("hit rejected", hp)
		}
	}
	const petCard = 28086
	b.goldenPrincePetCard = petCard
	if _, err := b.RecordDeparture(1); err != nil {
		t.Fatal(err)
	}
	if _, err := b.RecordDeath(4); err != nil {
		t.Fatal(err)
	}
	cells := make([]game.GameItem, 32)
	for i := range cells {
		cells[i] = game.GameItem{Row: byte(i / 8), Col: byte(i % 8)}
	}
	if ok, err := b.RecordNativeSceneReward(2, goldenTick(55), 88, 20, 20); err != nil || !ok {
		t.Fatalf("pre-victory XP pickup refused: %v", err)
	}
	if _, _, err := b.RecordGoldenPrinceVictory(2, 30001, goldenTick(58), cells); err == nil {
		t.Fatal("lethal hit during five-second protection accepted")
	}
	result, drops, err := b.RecordGoldenPrinceVictory(2, 30001, goldenTick(60), cells)
	if err != nil || !result.NewlyConcluded || len(drops) != 18 {
		t.Fatalf("opening four-player pool changed after departure: %d %v", len(drops), err)
	}
	drop := drops[len(drops)-1]
	if drop.ItemID != petCard {
		t.Fatalf("victory pet drop = %v", drop)
	}
	x, y := uint16(drop.Col)*40+20, uint16(drop.Row)*40+20
	for i := 0; i < 2; i++ {
		fresh, err := b.RecordBossPermanentItemPickup(2, goldenTick(60)+1, petCard, x, y)
		if err != nil || fresh != (i == 0) {
			t.Fatalf("pet pickup %d: fresh=%t error=%v", i, fresh, err)
		}
	}
	if n := b.CollectedBossItemsForSettlement()[2][petCard]; n != 1 {
		t.Fatalf("settled %d copies of the native pet card", n)
	}
	if casts, warnings := b.PollGoldenPrinceCasts(start.Add(time.Hour)); len(casts)+len(warnings) != 0 {
		t.Fatal("skills continued after death")
	}
	// Eight death drops plus eight remaining hit drops can all go to one
	// player; the hit drop already collected before death is not reissued.
	for i := uint32(0); i < 16; i++ {
		ok, err := b.RecordNativeSceneReward(2, goldenTick(60)+i+1, 88, uint16(i*40), 20)
		if err != nil || !ok {
			t.Fatalf("free pickup %d refused: %v", i, err)
		}
	}
	if ok, _ := b.RecordNativeSceneReward(3, goldenTick(61), 88, 360, 20); ok {
		t.Fatal("accepted excess victory XP")
	}
	for i := uint32(0); i < 17; i++ {
		if ok, err := b.RecordNativeSceneReward(2, goldenTick(62)+i, 82, uint16(i*40), 20); err != nil || !ok {
			t.Fatalf("retained coin pickup %d refused: %v", i, err)
		}
	}
	if ok, _ := b.RecordNativeSceneReward(3, goldenTick(63), 82, 20, 60); ok {
		t.Fatal("accepted excess victory coins")
	}
	if rewards := b.SceneRewards()[2]; rewards.Experience != 1700 || rewards.Money != 1700 {
		t.Fatalf("hit/death reward conservation failed: %+v", rewards)
	}
	if again, items, err := b.RecordGoldenPrinceVictory(2, 30001, goldenTick(61), cells); err != nil || again.NewlyConcluded || len(items) != 0 {
		t.Fatal("duplicate victory created loot")
	}
}
func TestGoldenPrinceDartWarningAndOverlappingProtection(t *testing.T) {
	b, start := goldenFixture(t)
	at := func(s int) time.Time { return start.Add(time.Duration(s) * time.Second) }
	for hp := uint8(9); hp >= 6; hp-- {
		s := int(10-hp) * 6
		b.RecordGoldenPrinceHit(1, 30001, hp, goldenTick(s), at(s))
		if hp == 8 {
			b.PollGoldenPrinceCasts(at(s + 3))
		}
	}
	_, warnings := b.PollGoldenPrinceCasts(at(24))
	if len(warnings) != 1 || warnings[0].SkillID != game.PrinceSkillWarnBase+game.GoldenPrinceWarningOffset+uint16(GoldenDart) ||
		warnings[0].Time != goldenTick(27) || !b.goldenPrince.cycleUntil.IsZero() {
		t.Fatalf("incorrect dart warning or early guard: %+v", warnings)
	}
	b.PollGoldenPrinceCasts(at(27))
	if !b.goldenPrince.cycleUntil.Equal(at(32)) || !b.goldenPrince.hitUntil.Equal(at(29)) {
		t.Fatal("overlapping guards were added together")
	}
	if ok, _ := b.RecordGoldenPrinceHit(1, 30001, 5, goldenTick(31), at(31)); ok {
		t.Fatal("periodic guard expired too early")
	}
	if ok, _ := b.RecordGoldenPrinceHit(1, 30001, 5, goldenTick(32), at(32)); !ok {
		t.Fatal("periodic guard outlived its end")
	}
}

func TestGoldenPrincePlacementRequiresScheduledOwnerAndUniqueFreeCandidates(t *testing.T) {
	b, start := goldenFixture(t)
	cast := GoldenPrinceCast{Skill: GoldenQuestion, Tick: goldenTick(20)}
	items := []game.NPCSkillItem{{SceneID: 0x4b81, Row: 1, Col: 1}, {SceneID: 0x4b81, Row: 1, Col: 2}, {SceneID: 0x4b81, Row: 1, Col: 3}, {SceneID: 0x4b81, Row: 1, Col: 4}, {SceneID: 0x4b81, Row: 1, Col: 5}}
	now := start.Add(21 * time.Second)
	resolve := func(reporter uint16, items []game.NPCSkillItem, now time.Time) bool {
		_, ok := b.ResolveGoldenPrincePlacement(reporter, cast, items, now)
		return ok
	}
	if resolve(1, items, now) {
		t.Fatal("unscheduled cast accepted")
	}
	b.RegisterGoldenPrincePlacement(cast, items)
	if resolve(2, items, now) {
		t.Fatal("peer resolved owner geometry")
	}
	bad := slices.Clone(items)
	bad[4] = bad[0]
	if resolve(1, bad, now) {
		t.Fatal("duplicate cells accepted")
	}
	bad = slices.Clone(items)
	bad[4].SceneID = 0x4b80
	if resolve(1, bad, now) {
		t.Fatal("question placement injected a healing item")
	}
	if !resolve(1, items, now) || !resolve(1, items, now) || resolve(1, bad, now) {
		t.Fatal("placement did not replay only its original confirmation")
	}
	b.RegisterGoldenPrincePlacement(cast, items)
	b.RecordGoldenPrinceHit(1, 30001, 9, goldenTick(22), start.Add(22*time.Second))
	if resolve(1, items, start.Add(23*time.Second)) {
		t.Fatal("left ten-HP phase still placed a new question batch")
	}
}

func TestGoldenPrinceNetWavesWaitAndFinishAfterPhaseChange(t *testing.T) {
	b, start := goldenFixture(t)
	at := func(s int) time.Time { return start.Add(time.Duration(s) * time.Second) }
	for hp := uint8(9); hp >= 3; hp-- {
		s := int(10-hp) * 6
		if ok, _ := b.RecordGoldenPrinceHit(1, 30001, hp, goldenTick(s), at(s)); !ok {
			t.Fatalf("could not reach phase %d", hp)
		}
	}
	b.PollGoldenPrinceCasts(at(58))
	items := [5]game.NPCSkillItem{{SceneID: goldenTick(58)}, {SceneID: 41, Col: 2}, {SceneID: 41, Col: 3}, {SceneID: 41, Col: 4}, {SceneID: 41, Col: 5}}
	if b.ConfirmGoldenPrinceNetWave(2, 0, goldenTick(58), items, at(58)) ||
		b.ConfirmGoldenPrinceNetWave(1, 1, goldenTick(58), items, at(58)) ||
		b.ConfirmGoldenPrinceNetWave(1, 0, goldenTick(57)+999, items, at(58)) {
		t.Fatal("invalid wave accepted")
	}
	// The next periodic tick cannot replace a stalled cast.
	casts, warnings := b.PollGoldenPrinceCasts(at(73))
	for _, warning := range warnings {
		if warning.SkillID == game.PrinceSkillWarnBase+game.GoldenPrinceWarningOffset+uint16(GoldenNet) {
			t.Fatal("warned for an unfinished net cast")
		}
	}
	for _, cast := range casts {
		if cast.Skill == GoldenNet {
			t.Fatal("replaced an unfinished cast")
		}
	}
	if ok, _ := b.RecordGoldenPrinceHit(1, 30001, 2, goldenTick(74), at(74)); !ok {
		t.Fatal("could not leave three HP")
	}
	for wave := range game.GoldenPrinceNetWaveCount {
		tick := goldenTick(75) + uint32(wave)*250
		if !b.ConfirmGoldenPrinceNetWave(1, wave, tick, items, at(78)) ||
			!b.ConfirmGoldenPrinceNetWave(1, wave, tick, items, at(78)) ||
			b.ConfirmGoldenPrinceNetWave(1, wave, tick+1, items, at(78)) {
			t.Fatalf("wave %d confirmation changed on replay", wave)
		}
	}
}

func TestGoldenPrinceCancelsQuestionWarningOnHit(t *testing.T) {
	b, start := goldenFixture(t)
	at := func(s int) time.Time { return start.Add(time.Duration(s) * time.Second) }
	_, notices := b.PollGoldenPrinceCasts(at(15))
	index := game.GoldenPrinceWarningOffset + uint16(GoldenQuestion)
	if len(notices) != 1 || notices[0].SkillID != game.PrinceSkillWarnBase+index || notices[0].Time != 20000 {
		t.Fatalf("question warning = %+v", notices)
	}
	if _, duplicate := b.PollGoldenPrinceCasts(at(15)); len(duplicate) != 0 {
		t.Fatalf("question warning repeated: %+v", duplicate)
	}
	if ok, _ := b.RecordGoldenPrinceHit(1, 30001, 9, goldenTick(16), at(16)); !ok {
		t.Fatal("could not leave ten HP")
	}
	_, notices = b.PollGoldenPrinceCasts(at(16))
	if len(notices) != 1 || notices[0].SkillID != game.PrinceSkillCancelBase+index || notices[0].Time != 20000 {
		t.Fatalf("question cancellation = %+v", notices)
	}
	casts, _ := b.PollGoldenPrinceCasts(at(20))
	for _, cast := range casts {
		if cast.Skill == GoldenQuestion {
			t.Fatal("question cast survived the phase change")
		}
	}
}

func TestGoldenPrinceQuestionUsesRemainingCells(t *testing.T) {
	b, start := goldenFixture(t)
	cast := GoldenPrinceCast{Skill: GoldenQuestion, Tick: goldenTick(20)}
	now := start.Add(20 * time.Second)
	cells := []game.NPCSkillItem{{SceneID: 0x4b81, Row: 1, Col: 2}, {SceneID: 0x4b81, Row: 3, Col: 4}}
	b.RegisterGoldenPrincePlacement(cast, cells)
	resolve := func(items []game.NPCSkillItem) bool {
		_, ok := b.ResolveGoldenPrincePlacement(1, cast, items, now)
		return ok
	}
	if resolve(nil) || resolve([]game.NPCSkillItem{cells[0], cells[0]}) {
		t.Fatal("invalid partial question batch accepted")
	}
	if !resolve(cells) || !resolve(cells) || resolve(cells[:1]) {
		t.Fatal("the partial batch must commit once with its original targets")
	}
}

func TestGoldenPrinceFirstBloodPlacementAndDartSurvivePhaseChange(t *testing.T) {
	b, start := goldenFixture(t)
	at := func(s int) time.Time { return start.Add(time.Duration(s) * time.Second) }
	for hp := uint8(9); hp >= 7; hp-- {
		second := int(10-hp) * 5
		if ok, _ := b.RecordGoldenPrinceHit(1, 30001, hp, goldenTick(second), at(second)); !ok {
			t.Fatalf("hit to %d rejected", hp)
		}
		if hp == 8 {
			casts, _ := b.PollGoldenPrinceCasts(at(13))
			if len(casts) != 1 || !casts[0].First || casts[0].Skill != GoldenBlood {
				t.Fatalf("missing first blood: %v", casts)
			}
			b.RegisterGoldenPrincePlacement(casts[0], []game.NPCSkillItem{{SceneID: 0x4b80, Row: 1, Col: 2}})
		}
	}
	bag := []game.NPCSkillItem{{SceneID: 0x4b80, Row: 1, Col: 2}}
	if _, ok := b.ResolveGoldenPrincePlacement(1, GoldenPrinceCast{Skill: GoldenBlood, Tick: goldenTick(13)}, bag, at(20)); !ok {
		t.Fatal("eight-HP first blood was lost after reaching seven HP")
	}
	if ok, _ := b.RecordGoldenPrinceHit(1, 30001, 6, goldenTick(20), at(20)); !ok {
		t.Fatal("six-HP hit rejected")
	}
	_, warnings := b.PollGoldenPrinceCasts(at(20))
	if len(warnings) != 1 || warnings[0].Time != goldenTick(23) {
		t.Fatalf("missing first dart warning: %v", warnings)
	}
	if hp, ok := b.ConsumeGoldenPrinceBlood(1, goldenTick(21), goldenTick(13), 1, 2, true, at(21)); !ok || hp != 7 {
		t.Fatal("bag did not heal during windup")
	}
	casts, warnings := b.PollGoldenPrinceCasts(at(23))
	if len(warnings) != 0 || len(casts) != 1 || casts[0].Skill != GoldenDart || !casts[0].First {
		t.Fatalf("heal cancelled the first dart: casts %v, warnings %v", casts, warnings)
	}
	if ok, loot := b.RecordGoldenPrinceHit(1, 30001, 6, goldenTick(28), at(28)); !ok || len(loot) != 0 {
		t.Fatal("return to six HP granted repeat loot")
	}
	casts, _ = b.PollGoldenPrinceCasts(at(31))
	if len(casts) != 0 || !b.goldenPrince.next[GoldenDart].Equal(at(48)) {
		t.Fatalf("return to six HP repeated the first cast: %v", casts)
	}
}
